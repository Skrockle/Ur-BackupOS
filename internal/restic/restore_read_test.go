package restic

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRestoreReceiptProjectionSeparatesUnknownAndMeasuredZero(t *testing.T) {
	_, _, _, c, v, done := completionFixture()
	proof := restoreEvidence{check: c, verification: v, completion: &done}
	old := projectRestoreReceipt(proof)
	if old == nil || old.RestoreMillis != nil || !old.SourceTime.Equal(done.SourceTime) || !old.CheckedAt.Equal(v.CheckedAt) {
		t.Fatal("legacy projected as measured")
	}
	done.Format = 2
	measured := projectRestoreReceipt(proof)
	if measured == nil || measured.RestoreMillis == nil || *measured.RestoreMillis != 0 {
		t.Fatal("measured zero lost")
	}
	raw, err := json.Marshal(RestoreView{ID: "restore", PointJobID: "point", DestinationID: "target", Status: "available", Receipt: measured})
	if err != nil || !strings.Contains(string(raw), `"restore_millis":0`) {
		t.Fatal("measured zero omitted")
	}
	for _, private := range []string{"digest", "snapshot_id", "root", "target_identity", "reference", "execution_id", "content"} {
		if strings.Contains(string(raw), private) {
			t.Fatal("private receipt field", private)
		}
	}
	proof.completion = nil
	if projectRestoreReceipt(proof) != nil {
		t.Fatal("receipt without completion")
	}
}
