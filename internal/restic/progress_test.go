package restic

import (
	"bytes"
	"testing"
)

func TestLongProgressStreamKeepsOnlyFinalSummary(t *testing.T) {
	progress := &progressOutput{}
	status := []byte("{\"message_type\":\"status\",\"bytes_done\":1}\n")
	// Exceeds the complete-output cap several times without growing retained data.
	for i := 0; i < 250000; i++ {
		if _, e := progress.Write(status); e != nil {
			t.Fatal(e)
		}
	}
	summary := []byte(summaryJSON() + "\n")
	if _, e := progress.Write(summary); e != nil {
		t.Fatal(e)
	}
	if e := progress.finish(); e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(progress.summary, summary) || len(progress.line) != 0 || cap(progress.line) > 64<<10 {
		t.Fatal("unbounded progress retention")
	}
	if _, e := parseSummary(progress.summary); e != nil {
		t.Fatal(e)
	}
}
func TestProgressRejectsAmbiguousFinalOutputAndCancels(t *testing.T) {
	for _, input := range [][]byte{bytes.Repeat([]byte("x"), 65<<10), []byte(summaryJSON() + "\n" + summaryJSON() + "\n"), []byte("{\"message_type\":\"status\",\"message_type\":\"summary\"}\n")} {
		cancelled := false
		p := &progressOutput{cancel: func() { cancelled = true }}
		_, e := p.Write(input)
		if e == nil {
			e = p.finish()
		}
		if e == nil || !cancelled {
			t.Fatal("invalid native progress accepted")
		}
	}
}
