package literalpaths

import (
	"reflect"
	"strings"
	"testing"
)

func TestSelectionIsLiteralMinimalAndDefensive(t *testing.T) {
	input := []string{"docs/one", "-Übersicht 空.txt", "docs", "docs/one", "file[1]*?.txt"}
	want := []string{"-Übersicht 空.txt", "docs", "file[1]*?.txt"}
	got, err := CanonicalPaths(input)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(got, err)
	}
	input[2] = "changed"
	if !reflect.DeepEqual(got, want) {
		t.Fatal("caller changed selection")
	}
	all, err := CanonicalPaths([]string{"docs", "."})
	if err != nil || !reflect.DeepEqual(all, []string{"."}) {
		t.Fatal(all, err)
	}
	all, err = CanonicalPaths([]string{"-Übersicht 空.txt", "!literal", "."})
	if err != nil || !reflect.DeepEqual(all, []string{"."}) {
		t.Fatal("whole-root union retained earlier-sorting names", all, err)
	}
	if LiteralPattern("file[1]*?.txt") != `file\[1\]\*\?.txt` {
		t.Fatal("literal metacharacters became glob selection")
	}
}
func TestSelectionRejectsTraversalAndUnboundedInput(t *testing.T) {
	for _, name := range []string{"", "/etc", "../outside", "a/../b", "a//b", "a/", "a\\..\\b", "line\nname", string([]byte{0xff}), strings.Repeat("x", 4097)} {
		if _, err := CanonicalPaths([]string{name}); err == nil {
			t.Fatalf("invalid selection accepted: %q", name)
		}
	}
	if _, err := CanonicalPaths(nil); err == nil {
		t.Fatal("empty selection")
	}
	if _, err := CanonicalPaths(make([]string, 33)); err == nil {
		t.Fatal("unbounded entries")
	}
	if _, err := CanonicalPaths([]string{strings.Repeat("a", 4096), strings.Repeat("b", 4096), strings.Repeat("c", 4096), strings.Repeat("d", 4096), "e"}); err == nil {
		t.Fatal("unbounded total bytes")
	}
}
