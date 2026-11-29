//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// markerControls proves the detector recognizes this run\'s synthetic password
// in every relevant encoding before any absence claim is made.
func markerControls(t *testing.T, password []byte) {
	t.Helper()
	marker := bytes.TrimSpace(password)
	if len(marker) != 64 {
		t.Fatal("missing random fixture marker")
	}
	if !containsJournalMarker([]byte("prefix "+string(marker)+" suffix"), password) {
		t.Fatal("contaminated plaintext control was accepted")
	}
	if !containsJournalMarker([]byte("x "+hex.EncodeToString(marker)+" y"), password) {
		t.Fatal("contaminated hex control was accepted")
	}
	if !containsJournalMarker([]byte("x "+base64.StdEncoding.EncodeToString(marker)+" y"), password) {
		t.Fatal("contaminated base64 control was accepted")
	}
}

// scanTreeForMarker walks every regular file under root with bounded sizes
// and fails on the first plaintext marker byte occurrence. It returns the
// scanned file and byte counts so callers can require non-trivial evidence.
func scanTreeForMarker(t *testing.T, root string, password []byte, minFiles int) (int64, int64) {
	t.Helper()
	marker := bytes.TrimSpace(password)
	var files, total int64
	e := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, e := d.Info()
		if e != nil || !info.Mode().IsRegular() {
			return nil
		}
		if info.Size() > 48<<20 {
			return fmt.Errorf("state file %s exceeded its size budget", d.Name())
		}
		raw, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		if bytes.Contains(raw, marker) {
			return fmt.Errorf("plaintext marker in private state file %s", d.Name())
		}
		files++
		total += int64(len(raw))
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	if files < int64(minFiles) {
		t.Fatalf("state scan too small: %d files under %s", files, root)
	}
	return files, total
}

// scanHostJournalWindow reads the whole host journal for the given window
// (every unit and user the executing account may see) and proves the marker
// stayed absent from every record. It is opt-in: it only runs where the
// caller explicitly requested the general host journal evidence and only
// counts when both the window is non-empty and the run\'s own transient unit
// is present among the records.
func scanHostJournalWindow(t *testing.T, start, end time.Time, password []byte, unit string) {
	t.Helper()
	if os.Getenv("URBACKUPOS_NATIVE_HOST_JOURNAL") != "1" {
		return
	}
	if end.Before(start) {
		t.Fatal("host journal window is empty")
	}
	// Journal ingestion is asynchronous: a record submitted right before a
	// query may not be readable yet. A random sentinel on the standard output
	// stream (forwarded to the journal by the executing unit) is polled until
	// it becomes readable, so records submitted before it - including any
	// leak - are guaranteed to be inside the final window.
	sentinel := "UBOS_LAB_HOST_WINDOW " + t.Name() + " " + rand.Text()
	fmt.Println(sentinel)
	var raw []byte
	ready := false
	for within := 0; within < 80 && !ready; within++ {
		var e error
		raw, e = queryHostJournal(t, start, sentinel)
		if e != nil {
			t.Fatal(e)
		}
		if ready = bytes.Contains(raw, []byte(sentinel)); !ready {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if !ready {
		t.Fatal("host journal sentinel stayed unreadable")
	}
	if containsJournalMarker(raw, password) {
		t.Fatal("synthetic marker in host journal window")
	}
	rows := bytes.Split(bytes.TrimSpace(raw), []byte{'\n'})
	if len(rows) > 8192 {
		t.Fatalf("host journal window exceeded its record budget: %d records", len(rows))
	}
	var unitRecords int
	for _, line := range rows {
		var record struct {
			Unit    string `json:"_SYSTEMD_USER_UNIT"`
			Message string `json:"MESSAGE"`
		}
		if json.Unmarshal(line, &record) != nil {
			t.Fatal("unexpected host journal record")
		}
		if containsJournalMarker([]byte(record.Message), password) {
			t.Fatal("synthetic marker in host journal message")
		}
		if unit != "" && record.Unit == unit {
			unitRecords++
		}
	}
	if len(rows) == 0 {
		t.Fatal("host journal window returned no records")
	}
	if unit != "" && unitRecords == 0 {
		t.Fatal("host journal window does not cover the executing unit")
	}
	t.Logf("host journal window clean: %d records, %d from the executing unit", len(rows), unitRecords)
}

// queryHostJournal runs one bounded whole-journal query for the window and
// returns the raw JSON records.
func queryHostJournal(t *testing.T, start time.Time, sentinel string) ([]byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/journalctl", "--no-pager", "--output=json", "--all",
		"--since", start.Format(time.RFC3339), "--until", "now")
	out, e := cmd.StdoutPipe()
	if e != nil {
		return nil, errors.New("host journal pipe unavailable")
	}
	if e = cmd.Start(); e != nil {
		return nil, errors.New("host journal query could not start")
	}
	const limit = 16 << 20
	raw, readErr := io.ReadAll(io.LimitReader(out, limit+1))
	_ = out.Close()
	if e = cmd.Wait(); e != nil || len(raw) > limit || readErr != nil {
		return nil, errors.New("host journal query failed or exceeded its byte budget")
	}
	return raw, nil
}

// markerPassword generates a fresh random 64-hex-character password with the
// established fixture newline; the plaintext exists only in memory.
func markerPassword(t *testing.T) []byte {
	t.Helper()
	seed := make([]byte, 32)
	if _, e := rand.Read(seed); e != nil {
		t.Fatal(e)
	}
	password := make([]byte, 65)
	hex.Encode(password, seed)
	clear(seed)
	password[64] = '\n'
	t.Cleanup(func() { clear(password) })
	return password
}
