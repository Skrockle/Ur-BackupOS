package sourceexec

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOwnedReceiptIsBoundedAndNeverImpliesBackendCommit(t *testing.T) {
	execution := strings.Repeat("a", 32)
	good := Receipt{Format: 1, ExecutionID: execution, Started: true, Quiescent: true, Exit: 3}
	raw, _ := json.Marshal(good)
	if _, err := DecodeReceipt(raw, execution, 3); err != nil {
		t.Fatal(err)
	}
	for _, edit := range []func(*Receipt){func(r *Receipt) { r.Format++ }, func(r *Receipt) { r.ExecutionID = "foreign" }, func(r *Receipt) { r.Exit = 0 }, func(r *Receipt) { r.Started = false; r.Quiescent = false }} {
		bad := good
		edit(&bad)
		raw, _ := json.Marshal(bad)
		if _, err := DecodeReceipt(raw, execution, 3); err == nil {
			t.Fatal("invalid process receipt accepted")
		}
	}
	for _, raw := range []string{"", strings.Repeat(" ", MaxReceiptBytes+1), `{"format":1,"format":1}`} {
		if _, err := DecodeReceipt([]byte(raw), execution, 0); err == nil {
			t.Fatal("malformed receipt")
		}
	}
}
