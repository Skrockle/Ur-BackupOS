//go:build linux && amd64

package nativelab

import (
	"bufio"
	"errors"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestSourceTraceCountsReturnedBytesOnly(t *testing.T) {
	trace := strings.Join([]string{
		`read(3<pipe:[401]>, ""..., 512) = 64`,
		`read(5</lab/source-other/probe>, ""..., 20) = 20`,
		`read(5</lab/source/a>, ""..., 100) = 11`,
		`pread64(6</lab/source/sub/b>, ""..., 4096, 5) = 17`,
		`read(5</lab/source/a>, "", 100) = 0`,
		`read(5</lab/source/a>, 0x1, 100) = -1 EINTR (Interrupted system call)`,
		`+++ exited with 0 +++`,
	}, "\n")
	n, err := readSourceTrace(strings.NewReader(trace), "/lab/source")
	if err != nil || n != 28 {
		t.Fatalf("returned source bytes: %d, %v; want 28", n, err)
	}
}

func TestSourceTracePairsInterruptedDisplayWithinOneThread(t *testing.T) {
	trace := `read(5</lab/source/a>,  <unfinished ...>
<... read resumed>""..., 100) = 11
+++ exited with 0 +++`
	n, err := readSourceTrace(strings.NewReader(trace), "/lab/source")
	if err != nil || n != 11 {
		t.Fatalf("paired read bytes: %d, %v; want 11", n, err)
	}
}

func TestSourceTraceRejectsUnsupportedOrIncompleteEvidence(t *testing.T) {
	for _, trace := range []string{
		`read(5</lab/source/a>, ""..., 11) = 11`,
		`read(5</lab/source/a>, ""..., 11) = 12`,
		`read(5</lab/source/a>, 0x1, 11 <unfinished ...>`,
		`mmap(NULL, 11, PROT_READ, MAP_PRIVATE, 5</lab/source/a>, 0) = 0x123`,
		`io_uring_setup(8, 0x1) = -1 ENOSYS (Function not implemented)`,
	} {
		end := "\n+++ exited with 0 +++\n"
		if strings.HasSuffix(trace, "= 11") {
			end = "\n"
		}
		if _, err := readSourceTrace(strings.NewReader(trace+end), "/lab/source"); err == nil {
			t.Errorf("ambiguous input accepted: %q", trace)
		}
	}
}

// strace -ff -y -s 0: one file per thread, FD path annotations and no read
// payload. Only the pinned engine's read/pread64 contract is supported. The
// selected alternate syscalls are observed to reject, never estimated.
var tracedRead = regexp.MustCompile(`^(read|pread64)\([0-9]+<([^>]+)>, .*?, ([0-9]+)(?:, -?[0-9]+)?\) += ([0-9]+)$`)

func readSourceTrace(r io.Reader, source string) (uint64, error) {
	scanner := bufio.NewScanner(r)
	sourceFD := "<" + source + "/"
	ended := false
	var pending, pendingName string
	var count uint64
	for scanner.Scan() {
		line := scanner.Text()
		if ended || strings.HasPrefix(line, "+++ killed ") || strings.HasPrefix(line, "io_uring_") {
			return 0, errors.New("unexpected source trace lifecycle or asynchronous I/O")
		}
		if line == "+++ exited with 0 +++" {
			ended = true
			continue
		}
		if prefix, unfinished := strings.CutSuffix(line, "<unfinished ...>"); unfinished {
			name, _, ok := strings.Cut(prefix, "(")
			if !ok || name == "" || pending != "" {
				return 0, errors.New("overlapping syscall observation")
			}
			pending, pendingName = strings.TrimRight(prefix, " "), name
			continue
		}
		if resume, resumed := strings.CutPrefix(line, "<... "); resumed {
			name, tail, ok := strings.Cut(resume, " resumed>")
			if !ok || pending == "" || name != pendingName {
				return 0, errors.New("mismatched syscall observation")
			}
			if strings.HasSuffix(pending, ",") {
				pending += " "
			}
			line = pending + tail
			pending, pendingName = "", ""
		} else if pending != "" {
			return 0, errors.New("missing resumed syscall observation")
		}
		if !strings.Contains(line, sourceFD) {
			continue
		}
		match := tracedRead.FindStringSubmatch(line)
		if match == nil {
			if (strings.HasPrefix(line, "read(") || strings.HasPrefix(line, "pread64(")) &&
				(strings.Contains(line, ") = -1 EINTR ") || strings.Contains(line, ") = ? ERESTARTSYS ")) {
				continue
			}
			return 0, errors.New("unsupported source I/O observation")
		}
		requested, requestErr := strconv.ParseUint(match[3], 10, 64)
		actual, resultErr := strconv.ParseUint(match[4], 10, 64)
		if requestErr != nil || resultErr != nil || actual > requested || count > math.MaxUint64-actual {
			return 0, errors.New("invalid source I/O count")
		}
		count += actual
	}
	if !ended || pending != "" || scanner.Err() != nil {
		return 0, errors.New("source trace missing complete clean exit")
	}
	return count, nil
}
