package processwatch

import (
	"bytes"
	"encoding/json"
	"ur-backupos/internal/backuptags"
	"ur-backupos/internal/strictjson"
)

const MaxReceiptBytes = 1024

// Receipt comes only from the pinned, owner-started local supervisor through an
// exclusive pipe never inherited by the engine. It is NOT an agent wire report
// or a backend commit. Unknown/missing receipts cannot prove quiescence.
type Receipt struct {
	Format      int    `json:"format"`
	ExecutionID string `json:"execution_id"`
	Started     bool   `json:"started"`
	Quiescent   bool   `json:"quiescent"`
	Exit        int    `json:"exit"`
}

func DecodeReceipt(data []byte, execution string, exit int) (Receipt, error) {
	var r Receipt
	if !backuptags.ValidRandom(execution) || len(data) < 1 || len(data) > MaxReceiptBytes || strictjson.Decode(data, &r) != nil || r.Format != 1 || r.Exit != exit || r.Exit < 0 || r.Exit > 255 || (!r.Started && !r.Quiescent) || (r.ExecutionID != execution && !(r.ExecutionID == "" && !r.Started)) {
		return Receipt{}, ErrProtocol
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || len(fields) != 5 {
		return Receipt{}, ErrProtocol
	}
	for _, v := range fields {
		if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return Receipt{}, ErrProtocol
		}
	}
	return r, nil
}
