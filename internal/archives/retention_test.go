package archives

import (
	"errors"
	"testing"
	"time"
)

func at(offsetHours int) time.Time {
	return time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC).Add(time.Duration(offsetHours) * time.Hour)
}

func TestRetentionKeepsPinsBasesWindowAndNewest(t *testing.T) {
	points := []Point{
		{ID: "base", Committed: true},
		{ID: "mid", Committed: true, DependsOn: []string{"base"}},
		{ID: "pinned", Committed: true, DependsOn: []string{"mid"}},
		{ID: "recent", Committed: true},
		{ID: "old", Committed: true},
		{ID: "older", Committed: true},
	}
	stamps := map[string]time.Time{
		"base": at(-100), "mid": at(-90), "pinned": at(-80),
		"recent": at(-2), "old": at(-50), "older": at(-70),
	}
	verdicts, err := Retention(points, stamps, []string{"pinned"}, RetentionPolicy{Window: 24 * time.Hour, KeepLast: 1}, at(0))
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Verdict{}
	for _, v := range verdicts {
		if _, dup := byID[v.ID]; dup {
			t.Fatal("duplicate verdict")
		}
		byID[v.ID] = v
	}
	if len(byID) != len(points) {
		t.Fatal("verdict missing")
	}
	if v := byID["pinned"]; !v.Kept || v.Reason != "pinned" || !v.DeleteAt.IsZero() {
		t.Fatalf("pin verdict wrong: %+v", v)
	}
	if v := byID["mid"]; !v.Kept || v.Reason != "base" {
		t.Fatalf("base of pin must be kept: %+v", v)
	}
	if v := byID["base"]; !v.Kept || v.Reason != "base" {
		t.Fatalf("transitive base must be kept: %+v", v)
	}
	if v := byID["recent"]; !v.Kept || v.Reason != "window" {
		t.Fatalf("recent point must be kept by window: %+v", v)
	}
	if byID["recent"].DeleteAt.IsZero() {
		t.Fatal("window verdict must carry the earliest deletion time")
	}
	if byID["recent"].DeleteAt.Equal(at(-2).Add(24*time.Hour)) == false {
		t.Fatalf("earliest deletion time wrong: %+v", byID["recent"])
	}
	if v := byID["old"]; !v.Kept || v.Reason != "newest" {
		t.Fatalf("newest-N point must be kept: %+v", v)
	}
	if v := byID["older"]; v.Kept {
		t.Fatalf("unprotected point must be deletable: %+v", v)
	}
	if byID["older"].DeleteAt.Equal(at(-70).Add(24*time.Hour)) == false {
		t.Fatalf("deletable verdict must carry the earliest deletion time: %+v", byID["older"])
	}
}

func TestRetentionProtectsBasesOfWindowPoints(t *testing.T) {
	points := []Point{
		{ID: "old-base", Committed: true},
		{ID: "recent", Committed: true, DependsOn: []string{"old-base"}},
	}
	stamps := map[string]time.Time{"old-base": at(-200), "recent": at(-1)}
	verdicts, err := Retention(points, stamps, nil, RetentionPolicy{Window: 24 * time.Hour}, at(0))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range verdicts {
		if !v.Kept {
			t.Fatalf("base of a window point must be kept: %+v", v)
		}
	}
}

func TestRetentionRejectsUnsafeInput(t *testing.T) {
	stamps := map[string]time.Time{"a": at(0)}
	if _, err := Retention([]Point{{ID: "a", Committed: true}, {ID: "a", Committed: true}}, stamps, nil, RetentionPolicy{Window: time.Hour}, at(0)); !errors.Is(err, ErrInvalidCatalog) {
		t.Fatal("duplicate identity accepted")
	}
	if _, err := Retention([]Point{{ID: "a", Committed: false}}, stamps, nil, RetentionPolicy{Window: time.Hour}, at(0)); err == nil {
		t.Fatal("uncommitted point classified")
	}
	if _, err := Retention([]Point{{ID: "a", Committed: true}}, map[string]time.Time{}, nil, RetentionPolicy{Window: time.Hour}, at(0)); err == nil {
		t.Fatal("missing timestamp accepted")
	}
	if _, err := Retention(nil, stamps, nil, RetentionPolicy{Window: 0}, at(0)); err == nil {
		t.Fatal("zero window accepted")
	}
}

func TestRetentionNewestOrderAndDeterminism(t *testing.T) {
	points := []Point{
		{ID: "b", Committed: true}, {ID: "a", Committed: true}, {ID: "c", Committed: true},
	}
	stamps := map[string]time.Time{"a": at(-3), "b": at(-1), "c": at(-2)}
	first, err := Retention(points, stamps, nil, RetentionPolicy{Window: time.Minute, KeepLast: 2}, at(0))
	if err != nil {
		t.Fatal(err)
	}
	kept := []string{}
	for _, v := range first {
		if v.Kept {
			kept = append(kept, v.ID)
		}
	}
	if len(kept) != 2 || kept[0] != "b" || kept[1] != "c" {
		t.Fatalf("newest two wrong: %v", kept)
	}
	second, err := Retention(points, stamps, nil, RetentionPolicy{Window: time.Minute, KeepLast: 2}, at(0))
	if err != nil {
		t.Fatal(err)
	}
	for i := range first {
		if first[i] != second[i] {
			t.Fatal("verdict order not deterministic")
		}
	}
}
