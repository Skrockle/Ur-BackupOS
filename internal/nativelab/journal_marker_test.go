//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"time"

	"encoding/base64"
	"encoding/hex"
	"testing"
)

func TestNativeJournalMarkerDetection(t *testing.T) {
	marker := []byte("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	withLF := append(bytes.Clone(marker), '\n')
	for label, payload := range map[string]string{
		"raw":                 string(marker),
		"base64":              base64.StdEncoding.EncodeToString(marker),
		"hex":                 hex.EncodeToString(marker),
		"base64-unpadded":     base64.RawStdEncoding.EncodeToString(marker),
		"base64-with-newline": base64.StdEncoding.EncodeToString(withLF),
	} {
		t.Run(label, func(t *testing.T) {
			if !containsJournalMarker([]byte("prefix "+payload+" suffix"), withLF) {
				t.Fatal("contaminated capture was accepted")
			}
		})
	}
	if containsJournalMarker([]byte("unrelated journal record"), marker) {
		t.Fatal("unrelated capture matched")
	}
}

func TestNativeJournalControlsDifferBetweenRepeats(t *testing.T) {
	startA, endA := journalControls(t.Name())
	startB, endB := journalControls(t.Name())
	if startA == startB || endA == endB || startA == endA {
		t.Fatal("an earlier invocation in the same test process can satisfy the controls")
	}
}

func TestNativeJournalRejectsSeparateStreams(t *testing.T) {
	a, aw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	defer aw.Close()
	b, bw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	defer bw.Close()
	if !sameJournalStream(aw, aw) {
		t.Fatal("shared stream rejected")
	}
	if sameJournalStream(aw, bw) {
		t.Fatal("distinct streams could let the end control overtake output")
	}
}

func sameJournalStream(stdout, stderr *os.File) bool {
	a, errA := stdout.Stat()
	b, errB := stderr.Stat()
	return errA == nil && errB == nil && os.SameFile(a, b)
}

func journalControls(name string) (string, string) {
	suffix := name + " " + rand.Text()
	return "UBOS_LAB_CAPTURE_START " + suffix, "UBOS_LAB_CAPTURE_END " + suffix
}

func containsJournalMarker(data, password []byte) bool {
	marker := bytes.TrimSpace(password)
	if len(marker) == 0 {
		return false
	}
	if bytes.Contains(data, marker) {
		return true
	}
	for _, form := range [][]byte{marker, password} {
		// Raw encodings also match the significant prefix of padded Base64.
		for _, encoded := range []string{
			base64.RawStdEncoding.EncodeToString(form),
			base64.RawURLEncoding.EncodeToString(form),
			hex.EncodeToString(form),
		} {
			if bytes.Contains(data, []byte(encoded)) {
				return true
			}
		}
	}
	return false
}

// startJournalMarkerCheck is opt-in and only reads back the fixture's own
// transient unit. The randomly generated test password stays in memory.
func startJournalMarkerCheck(t *testing.T, password []byte) func() {
	t.Helper()
	unit := os.Getenv("URBACKUPOS_NATIVE_JOURNAL_UNIT")
	if unit == "" {
		return func() {}
	}
	invocation := os.Getenv("INVOCATION_ID")
	if !regexp.MustCompile(`^ubos-ap03-native-[a-z0-9]+\.service$`).MatchString(unit) ||
		!regexp.MustCompile(`^[a-f0-9]{32}$`).MatchString(invocation) || os.Getuid() == 0 {
		t.Fatal("journal check requires a private unprivileged lab unit and invocation")
	}
	if !sameJournalStream(os.Stdout, os.Stderr) {
		t.Fatal("journal capture requires stdout and stderr on the same stream")
	}
	marker := bytes.TrimSpace(password)
	if len(marker) != 64 {
		t.Fatal("missing random fixture marker")
	}
	start, end := journalControls(t.Name())
	fmt.Println(start)
	return func() {
		t.Helper()
		fmt.Println(end)
		within, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		for within.Err() == nil {
			count, ready, err := scanFixtureJournal(within, unit, invocation, start, end, password)
			if err != nil {
				t.Fatal(err)
			}
			if ready {
				t.Logf("isolated journal marker check passed (%d records through end control)", count)
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("isolated journal did not return both capture controls")
	}
}

func scanFixtureJournal(ctx context.Context, unit, invocation, start, end string, marker []byte) (int, bool, error) {
	uid := strconv.Itoa(os.Getuid())
	cmd := exec.CommandContext(ctx, "/usr/bin/journalctl", "--no-pager", "--output=json", "--all", "--lines=256", "_UID="+uid, "_SYSTEMD_USER_UNIT="+unit, "_SYSTEMD_INVOCATION_ID="+invocation)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return 0, false, fmt.Errorf("journal pipe unavailable")
	}
	if err := cmd.Start(); err != nil {
		return 0, false, fmt.Errorf("journal query could not start")
	}
	const limit = 1 << 20
	raw, readErr := io.ReadAll(io.LimitReader(out, limit+1))
	if len(raw) > limit || readErr != nil {
		_ = out.Close()
	}
	if err := cmd.Wait(); err != nil || len(raw) > limit || readErr != nil {
		return 0, false, fmt.Errorf("isolated journal query failed or exceeded its byte budget")
	}
	if containsJournalMarker(raw, marker) {
		return 0, false, fmt.Errorf("synthetic marker in isolated journal")
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return 0, false, nil
	}
	rows := bytes.Split(bytes.TrimSpace(raw), []byte{'\n'})
	if len(rows) >= 256 {
		return 0, false, fmt.Errorf("isolated journal reached its record budget")
	}
	started, ended := false, false
	for _, line := range rows {
		var record struct {
			UID        string `json:"_UID"`
			Unit       string `json:"_SYSTEMD_USER_UNIT"`
			Invocation string `json:"_SYSTEMD_INVOCATION_ID"`
			Message    string `json:"MESSAGE"`
		}
		if json.Unmarshal(line, &record) != nil || record.UID != uid || record.Unit != unit || record.Invocation != invocation {
			return 0, false, fmt.Errorf("unexpected isolated journal record")
		}
		if containsJournalMarker([]byte(record.Message), marker) {
			return 0, false, fmt.Errorf("synthetic marker in isolated journal message")
		}
		if record.Message == start {
			started = true
		}
		if started && record.Message == end {
			ended = true
		}
	}
	return len(rows), ended, nil
}
