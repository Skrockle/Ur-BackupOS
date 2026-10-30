package restic

import (
	"strings"
	"testing"
	"ur-backupos/internal/sourceexec"
)

func TestNoWorkerReceiptCannotBecomeNativeExitCode(t *testing.T) {
	req := requestRecord{Format: 1, Instance: strings.Repeat("a", 32), JobID: "job", PolicyID: "policy", ExecutionID: strings.Repeat("b", 32), Attempt: 1, BindingDigest: strings.Repeat("c", 64)}
	process := nativeReceiptResult(sourceexec.Receipt{Format: 1, Exit: 126, Started: false, Quiescent: true})
	record := resultRecord{Format: 1, RequestDigest: objectDigest(req), Status: "absent", Exit: process.Exit, Started: process.Started}
	if !validResult(req, record) {
		t.Fatal("supervisor-only rejection was misclassified as a native exit; absent journal rejected")
	}
}
