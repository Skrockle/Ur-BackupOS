package restic

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestRestoreCompletionMeasuredFormatAndLegacyBytes(t *testing.T) {
	s, p, r, c, v, done := completionFixture()
	legacy, _ := json.Marshal(done)
	golden, err := os.ReadFile("testdata/restore-completion-v1.json")
	if err != nil || !bytes.Equal(legacy, bytes.TrimSpace(golden)) {
		t.Fatal("historical format-1 bytes/digests changed", err)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(legacy, &fields) != nil || len(fields) != 10 {
		t.Fatal("legacy shape changed")
	}
	for _, ms := range []int64{0, 1, 321, 7 * 24 * 60 * 60 * 1000} {
		fields["format"] = json.RawMessage("2")
		duration, _ := json.Marshal(ms)
		fields["restore_millis"] = duration
		raw, _ := json.Marshal(fields)
		got, err := decodeRestoreCompletion(raw, s, p, r, c, v)
		if err != nil || got.Format != 2 {
			t.Fatalf("measured format rejected: %d: %v", ms, err)
		}
		canonical, _ := json.Marshal(got)
		var typed map[string]json.RawMessage
		if json.Unmarshal(canonical, &typed) != nil {
			t.Fatal("invalid canonical result")
		}
		if ms == 0 {
			if _, present := typed["restore_millis"]; present {
				t.Fatal("zero timing should omit optional field")
			}
		}
	}
	// A new reader must retain exact historical object bytes/digest, not mint
	// a fabricated measured-zero receipt from the old format.
	old, err := decodeRestoreCompletion(legacy, s, p, r, c, v)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := json.Marshal(old)
	if string(again) != string(legacy) || objectDigest(old) != objectDigest(done) {
		t.Fatal("legacy receipt mutated")
	}
}
func TestRestoreCompletionTimingRejectsAmbiguityAndFalseTotals(t *testing.T) {
	s, p, r, c, v, done := completionFixture()
	v.VerificationMillis = 2
	done.VerificationDigest = objectDigest(v)
	raw, _ := json.Marshal(done)
	var base map[string]json.RawMessage
	json.Unmarshal(raw, &base)
	for _, mode := range []string{"legacy-extension", "negative", "too-short", "too-long", "null", "unknown", "duplicate", "measured-missing"} {
		t.Run(mode, func(t *testing.T) {
			fields := map[string]json.RawMessage{}
			for k, v := range base {
				fields[k] = v
			}
			fields["format"] = json.RawMessage("2")
			fields["restore_millis"] = json.RawMessage("3")
			switch mode {
			case "legacy-extension":
				fields["format"] = json.RawMessage("1")
				fields["restore_millis"] = json.RawMessage("0")
			case "negative":
				fields["restore_millis"] = json.RawMessage("-1")
			case "too-short":
				fields["restore_millis"] = json.RawMessage("1")
			case "too-long":
				fields["restore_millis"] = json.RawMessage("604800001")
			case "null":
				fields["restore_millis"] = json.RawMessage("null")
			case "unknown":
				fields["elapsed"] = json.RawMessage("3")
			case "measured-missing":
				delete(fields, "restore_millis")
			}
			encoded, _ := json.Marshal(fields)
			if mode == "duplicate" {
				encoded = append([]byte(`{"restore_millis":4,`), encoded[1:]...)
			}
			if _, err := decodeRestoreCompletion(encoded, s, p, r, c, v); err == nil {
				t.Fatal("invalid timing accepted")
			}
		})
	}
}
func TestRestoreTimingRequiresMonotonicSamples(t *testing.T) {
	began := time.Now()
	for _, tc := range []struct {
		name        string
		begin, end  time.Time
		want        int64
		known, fail bool
	}{
		{"live", began, began.Add(1234 * time.Millisecond), 1234, true, false},
		{"measured-zero", began, began, 0, true, false},
		{"lost-live-handle", time.Time{}, began, 0, false, false},
		{"utc-start", began.UTC(), began, 0, false, true},
		{"utc-end", began, began.UTC(), 0, false, true},
		{"negative", began, began.Add(-time.Millisecond), 0, false, true},
		{"too-long", began, began.Add(7*24*time.Hour + time.Millisecond), 0, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, known, err := restoreElapsedMillis(tc.begin, tc.end)
			if (err != nil) != tc.fail || known != tc.known || got != tc.want {
				t.Fatal("unexpected monotonic measurement", got, known, err)
			}
		})
	}
}

func TestKnownRestoreCompletionCannotReplaceOwnMeasurement(t *testing.T) {
	_, _, _, _, _, done := completionFixture()
	done.Format = 2
	done.RestoreMillis = 123
	a := &Adapter{completedRestores: map[string]restoreEvidence{"execution": {completion: &done}}}
	if !a.knownRestoreCompletionUnchanged("execution", done) {
		t.Fatal("own timing rejected")
	}
	changed := done
	changed.RestoreMillis++
	if a.knownRestoreCompletionUnchanged("execution", changed) {
		t.Fatal("changed own timing accepted")
	}
	changed.Format = 1
	changed.RestoreMillis = 0
	if a.knownRestoreCompletionUnchanged("execution", changed) {
		t.Fatal("own timing downgraded to unknown")
	}
	if !a.knownRestoreCompletionUnchanged("not-cached", done) {
		t.Fatal("absence of cache is not independent proof of corruption")
	}
}

func FuzzRestoreCompletionTiming(f *testing.F) {
	s, p, r, c, v, done := completionFixture()
	for _, format := range []int{1, 2} {
		done.Format = format
		raw, _ := json.Marshal(done)
		f.Add(raw)
	}
	done.RestoreMillis = 1234
	raw, _ := json.Marshal(done)
	f.Add(raw)
	f.Add([]byte(`{"format":2,"restore_millis":null}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		got, err := decodeRestoreCompletion(raw, s, p, r, c, v)
		if err != nil {
			return
		}
		encoded, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		again, err := decodeRestoreCompletion(encoded, s, p, r, c, v)
		if err != nil || again != got || objectDigest(again) != objectDigest(got) {
			t.Fatal("accepted receipt does not round-trip", err)
		}
	})
}

// Structured mutations reach valid receipt envelopes and timing boundaries;
// the raw-byte target independently exercises the bounded JSON decoder.
func FuzzRestoreTimingFields(f *testing.F) {
	s, p, r, c, v, base := completionFixture()
	for _, seed := range []struct {
		format   int
		millis   int64
		mutation uint8
	}{{1, 0, 0}, {2, 0, 0}, {2, 1234, 0}, {2, -1, 0}, {2, 604800001, 0}, {2, 3, 2}, {2, 3, 4}} {
		f.Add(seed.format, seed.millis, seed.mutation)
	}
	f.Fuzz(func(t *testing.T, format int, millis int64, mutation uint8) {
		done := base
		done.Format = format
		done.RestoreMillis = millis
		raw, _ := json.Marshal(done)
		var fields map[string]json.RawMessage
		json.Unmarshal(raw, &fields)
		switch mutation % 8 {
		case 1:
			fields["unknown"] = json.RawMessage("0")
		case 2:
			fields["restore_millis"] = json.RawMessage("null")
		case 3:
			delete(fields, "format")
		case 5:
			delete(fields, "restore_millis")
		case 6:
			fields["restore_millis"] = json.RawMessage(`"123"`)
		case 7:
			fields["source_time"] = json.RawMessage(`"invalid"`)
		}
		raw, _ = json.Marshal(fields)
		if mutation%8 == 4 {
			raw = append([]byte(`{"restore_millis":0,`), raw[1:]...)
		}
		got, err := decodeRestoreCompletion(raw, s, p, r, c, v)
		if err != nil {
			return
		}
		encoded, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		again, err := decodeRestoreCompletion(encoded, s, p, r, c, v)
		if err != nil || again != got {
			t.Fatal("accepted mutated timing does not round-trip", err)
		}
	})
}
