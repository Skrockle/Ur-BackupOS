package archives

import (
	"errors"
	"reflect"
	"testing"
)

func TestClosureIncludesBaseAndEveryRequiredLogBeforeTarget(t *testing.T) {
	points := []Point{
		{ID: "target", Committed: true, DependsOn: []string{"wal-b"}},
		{ID: "wal-b", Committed: true, DependsOn: []string{"wal-a"}},
		{ID: "base", Committed: true},
		{ID: "wal-a", Committed: true, DependsOn: []string{"base"}},
	}
	got, err := Closure(points, []string{"target"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"base", "wal-a", "wal-b", "target"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("closure = %v, want %v", got, want)
	}
}

func TestClosureDeduplicatesSharedParentsAndSortsTraversal(t *testing.T) {
	points := []Point{
		{ID: "b", Committed: true, DependsOn: []string{"base", "base"}},
		{ID: "a", Committed: true, DependsOn: []string{"base"}},
		{ID: "base", Committed: true},
	}
	got, err := Closure(points, []string{"b", "a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"base", "a", "b"}) {
		t.Fatalf("wrong shared closure: %v", got)
	}
	if !reflect.DeepEqual(points[0].DependsOn, []string{"base", "base"}) {
		t.Fatal("catalogue mutated")
	}
}

func TestClosureRejectsIncompleteOrCyclicArchives(t *testing.T) {
	for _, tc := range []struct {
		name      string
		points    []Point
		requested []string
		want      error
	}{
		{"missing base", []Point{{ID: "delta", Committed: true, DependsOn: []string{"base"}}}, []string{"delta"}, ErrMissingPoint},
		{"missing requested", []Point{{ID: "base", Committed: true}}, []string{"unknown"}, ErrMissingPoint},
		{"uncommitted parent", []Point{{ID: "base"}, {ID: "delta", Committed: true, DependsOn: []string{"base"}}}, []string{"delta"}, ErrUncommitted},
		{"uncommitted requested", []Point{{ID: "base"}}, []string{"base"}, ErrUncommitted},
		{"self cycle", []Point{{ID: "a", Committed: true, DependsOn: []string{"a"}}}, []string{"a"}, ErrCycle},
		{"multiple node cycle", []Point{{ID: "a", Committed: true, DependsOn: []string{"b"}}, {ID: "b", Committed: true, DependsOn: []string{"a"}}}, []string{"b"}, ErrCycle},
		{"duplicate identity", []Point{{ID: "base", Committed: true}, {ID: "base", Committed: true}}, []string{"base"}, ErrInvalidCatalog},
		{"empty identity", []Point{{ID: "", Committed: true}}, []string{"base"}, ErrInvalidCatalog},
		{"empty selection", []Point{{ID: "base", Committed: true}}, nil, ErrEmptySelection},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Closure(tc.points, tc.requested)
			if !errors.Is(err, tc.want) {
				t.Fatalf("want %v, got ids=%v err=%v", tc.want, got, err)
			}
			if len(got) != 0 {
				t.Fatalf("failed archive returned partial success: %v", got)
			}
		})
	}
}

func TestClosureIgnoresUnrelatedFailedPoints(t *testing.T) {
	points := []Point{
		{ID: "base", Committed: true},
		{ID: "broken", DependsOn: []string{"lost"}},
	}
	got, err := Closure(points, []string{"base"})
	if err != nil || !reflect.DeepEqual(got, []string{"base"}) {
		t.Fatalf("unrelated failed job blocked archive: %v %v", got, err)
	}
}

func TestClosureDoesNotMutateDependencyOrder(t *testing.T) {
	points := []Point{
		{ID: "root", Committed: true, DependsOn: []string{"z", "a"}},
		{ID: "z", Committed: true}, {ID: "a", Committed: true},
	}
	got, err := Closure(points, []string{"root"})
	if err != nil || !reflect.DeepEqual(got, []string{"a", "z", "root"}) {
		t.Fatalf("wrong order: %v %v", got, err)
	}
	if !reflect.DeepEqual(points[0].DependsOn, []string{"z", "a"}) {
		t.Fatal("caller dependencies mutated")
	}
}
