package restic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCatalogDisplayRoundtripSharesSanitizedPages(t *testing.T) {
	ctx := context.Background()
	original := directoryCatalog(t)
	display, err := original.directoryDisplay(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := encodeDirectoryDisplay(ctx, display)
	if err != nil {
		t.Fatal(err)
	}
	for _, hidden := range []string{"PRIVATE", `"uid"`, `"gid"`, `"content"`, `"subtree"`, `"linktarget"`, `"extended_attributes"`} {
		if bytes.Contains(raw, []byte(hidden)) {
			t.Fatal("private metadata persisted", hidden)
		}
	}
	decoded, err := decodeDirectoryDisplay(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, directory := range []string{".", "directory", "empty"} {
		offset := 0
		for {
			before, err := original.directoryPage(ctx, directory, offset)
			if err != nil {
				t.Fatal(err)
			}
			after, err := decoded.page(ctx, directory, offset)
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("persisted page changed", directory, offset, err)
			}
			if after.NextOffset == -1 {
				break
			}
			offset = after.NextOffset
		}
	}
	entry := display.entries["file-00"]
	entry.Name = "changed"
	display.entries["file-00"] = entry
	if original.Entries["file-00"].Name != "file-00" || decoded.entries["file-00"].Name != "file-00" {
		t.Fatal("display aliases source or decoded data")
	}
	again, err := encodeDirectoryDisplay(ctx, decoded)
	if err != nil || !bytes.Equal(raw, again) {
		t.Fatal("canonical bytes changed", err)
	}
}

func TestCatalogDisplayRejectsForgedGraphMetadataAndWire(t *testing.T) {
	ctx := context.Background()
	display, err := directoryCatalog(t).directoryDisplay(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := encodeDirectoryDisplay(ctx, display)
	if err != nil {
		t.Fatal(err)
	}
	type envelope struct {
		Format  int                     `json:"format"`
		Entries []RestoreDirectoryEntry `json:"entries"`
	}
	var wire envelope
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*envelope){
		func(w *envelope) { w.Format = 2 },
		func(w *envelope) { w.Entries = append(w.Entries, w.Entries[0]) },
		func(w *envelope) { w.Entries[0], w.Entries[1] = w.Entries[1], w.Entries[0] },
		func(w *envelope) { w.Entries[0].Path = "../outside" },
		func(w *envelope) { w.Entries[0].Path = "/absolute" },
		func(w *envelope) { w.Entries[0].Name = "forged" },
		func(w *envelope) { w.Entries[0].Size = maxRestoreBytes + 1 },
		func(w *envelope) { w.Entries[0].Modified = time.Time{} },
		func(w *envelope) { w.Entries[0].Modified = w.Entries[0].Modified.In(time.FixedZone("foreign", 3600)) },
		func(w *envelope) { w.Entries[0].Selectable = !w.Entries[0].Selectable },
		func(w *envelope) { w.Entries[0].SelectionIssue = "forged-authority" },
		func(w *envelope) {
			for i := range w.Entries {
				if w.Entries[i].Path == "directory/nested" {
					w.Entries[i].Path = "link/nested"
				}
			}
			sort.Slice(w.Entries, func(i, j int) bool { return w.Entries[i].Path < w.Entries[j].Path })
		},
		func(w *envelope) {
			for i := range w.Entries {
				if w.Entries[i].Path == "directory/nested" {
					w.Entries[i].Path = "missing/nested"
				}
			}
			sort.Slice(w.Entries, func(i, j int) bool { return w.Entries[i].Path < w.Entries[j].Path })
		},
		func(w *envelope) {
			for i := range w.Entries {
				if w.Entries[i].Type == "symlink" {
					w.Entries[i].Size = 1
				}
			}
		},
		func(w *envelope) { w.Entries[0].Type = "socket" },
	} {
		copy := wire
		copy.Entries = append([]RestoreDirectoryEntry(nil), wire.Entries...)
		mutate(&copy)
		changed, err := json.Marshal(copy)
		if err != nil {
			t.Fatal(err)
		}
		if decoded, err := decodeDirectoryDisplay(ctx, changed); err == nil || decoded != nil {
			t.Fatal("forged catalog accepted")
		}
	}
	for _, changed := range [][]byte{
		nil, []byte(`{"format":1}`), []byte(`{"format":1,"entries":null}`),
		[]byte(`{"format":1,"entries":{}}`), []byte(`{"format":1,"entries":[],"native_root":"private"}`),
		[]byte(`{"format":1,"format":1,"entries":[]}`),
		append(append([]byte(nil), raw...), '\n'),
		append(append([]byte(nil), raw...), []byte(`{}`)...),
		bytes.Replace(raw, []byte(`"size":0,`), nil, 1),
		bytes.Replace(raw, []byte(`"format":1`), []byte(`"format":1.0`), 1),
	} {
		if decoded, err := decodeDirectoryDisplay(ctx, changed); err == nil || decoded != nil {
			t.Fatal("noncanonical wire accepted")
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if value, err := decodeDirectoryDisplay(canceled, raw); err == nil || value != nil {
		t.Fatal("cancelled decode")
	}
	if value, err := encodeDirectoryDisplay(canceled, display); err == nil || value != nil {
		t.Fatal("cancelled encode")
	}
	empty := &directoryDisplay{entries: map[string]RestoreDirectoryEntry{}}
	encoded, err := encodeDirectoryDisplay(ctx, empty)
	if err != nil || string(encoded) != `{"format":1,"entries":[]}` {
		t.Fatal("empty catalog ambiguous", err)
	}
	if decoded, err := decodeDirectoryDisplay(ctx, encoded); err != nil || decoded == nil || len(decoded.entries) != 0 {
		t.Fatal("empty catalog did not survive", err)
	}
}

func TestCatalogDisplayBoundsEncodedExpansion(t *testing.T) {
	if testing.Short() {
		t.Skip("64 MiB encoded-budget boundary")
	}
	display := &directoryDisplay{entries: map[string]RestoreDirectoryEntry{}}
	for i := range 3000 {
		name := strings.Repeat("\x01", 4000) + fmt.Sprintf("%04d", i)
		display.entries[name] = RestoreDirectoryEntry{Name: name, Path: name, Type: "file", Modified: time.Date(2026, 11, 2, 0, 0, 0, 1, time.UTC), SelectionIssue: "unsupported-literal-path"}
	}
	if err := display.validate(context.Background()); err != nil {
		t.Fatal("budget fixture invalid", err)
	}
	if raw, err := encodeDirectoryDisplay(context.Background(), display); err == nil || raw != nil {
		t.Fatal("escaped metadata exceeded byte budget")
	}
}

func TestCatalogDisplayConcurrentReadsKeepCanonicalBytes(t *testing.T) {
	ctx := context.Background()
	display, err := directoryCatalog(t).directoryDisplay(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := encodeDirectoryDisplay(ctx, display)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 3 {
				encoded, err := encodeDirectoryDisplay(ctx, display)
				if err != nil || !bytes.Equal(raw, encoded) {
					t.Error("concurrent bytes changed", err)
					return
				}
				decoded, err := decodeDirectoryDisplay(ctx, encoded)
				if err != nil {
					t.Error(err)
					return
				}
				if _, err := decoded.page(ctx, ".", 0); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func FuzzCatalogDisplay(f *testing.F) {
	f.Add([]byte(`{"format":1,"entries":[]}`))
	name := "literal[1].txt"
	entry := RestoreDirectoryEntry{Name: name, Path: name, Type: "file", Modified: time.Date(2026, 11, 2, 0, 0, 0, 1, time.UTC), Selectable: true}
	raw, _ := encodeDirectoryDisplay(context.Background(), &directoryDisplay{entries: map[string]RestoreDirectoryEntry{name: entry}})
	f.Add(raw)
	f.Add([]byte(`{"format":1,"entries":[{"path":"../escape"}]}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		ctx := context.Background()
		display, err := decodeDirectoryDisplay(ctx, raw)
		if err != nil {
			if display != nil {
				t.Fatal("partial decoded result")
			}
			return
		}
		encoded, err := encodeDirectoryDisplay(ctx, display)
		if err != nil || !bytes.Equal(raw, encoded) {
			t.Fatal("accepted noncanonical catalog", err)
		}
		page, err := display.page(ctx, ".", 0)
		if err != nil || len(page.Entries) > restoreDirectoryPageSize {
			t.Fatal("decoded root unusable", err)
		}
	})
}

func TestCatalogDisplayEnforcesAggregateAndPathDepth(t *testing.T) {
	ctx := context.Background()
	stamp := time.Date(2026, 11, 2, 0, 0, 0, 1, time.UTC)
	entry := func(name string, size uint64) RestoreDirectoryEntry {
		return RestoreDirectoryEntry{Name: name, Path: name, Type: "file", Size: size, Modified: stamp, Selectable: true}
	}
	display := &directoryDisplay{entries: map[string]RestoreDirectoryEntry{"a": entry("a", maxRestoreBytes), "b": entry("b", 1)}}
	if err := display.validate(ctx); err == nil {
		t.Fatal("aggregate logical size bypassed")
	}
	deep := strings.Repeat("a/", 65) + "leaf"
	e := entry(deep, 0)
	e.Name = "leaf"
	if validDisplayEntry(e) {
		t.Fatal("excessive path depth accepted")
	}
	display = &directoryDisplay{entries: map[string]RestoreDirectoryEntry{"link": {Name: "link", Path: "link", Type: "symlink", Modified: stamp, Selectable: true}, "link/child": entry("link/child", 0)}}
	child := display.entries["link/child"]
	child.Name = "child"
	display.entries["link/child"] = child
	if err := display.validate(ctx); err == nil {
		t.Fatal("symlink followed as directory")
	}
}
