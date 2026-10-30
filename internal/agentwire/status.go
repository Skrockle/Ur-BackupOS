// Package agentwire defines bounded untrusted agent messages. These messages
// never grant claims, release secrets, or establish a native backup completion.
package agentwire

import (
	"encoding/hex"
	"errors"
	"math"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/strictjson"
)

const Version = 1
const MaxStatusBytes = 4096

var ErrMessage = errors.New("agent status message rejected")

type Status struct {
	ProtocolVersion int    `json:"protocol_version"`
	JobID           string `json:"job_id"`
	ExecutionID     string `json:"execution_id"`
	Sequence        uint64 `json:"sequence"`
	Phase           string `json:"phase"`
	FilesObserved   uint64 `json:"files_observed"`
	BytesObserved   uint64 `json:"bytes_observed"`
	ErrorCode       string `json:"error_code"`
}

// DecodeStatus deliberately has no success/committed phase or raw error field.
// Binding and sequence ordering must additionally be checked by the durable
// authenticated job owner; syntactically valid agent data is not authorization.
func DecodeStatus(data []byte) (Status, error) {
	var s Status
	if len(data) < 2 || len(data) > MaxStatusBytes || strictjson.Decode(data, &s) != nil {
		return Status{}, ErrMessage
	}
	execution, e := hex.DecodeString(s.ExecutionID)
	if s.ProtocolVersion != Version || !identifiers.Valid(s.JobID) || e != nil || len(execution) != 16 || hex.EncodeToString(execution) != s.ExecutionID || s.Sequence == 0 || s.Sequence > math.MaxInt64 || s.FilesObserved > math.MaxInt64 || s.BytesObserved > math.MaxInt64 {
		return Status{}, ErrMessage
	}
	switch s.Phase {
	case "scanning", "uploading", "awaiting_reconciliation":
		if s.ErrorCode != "" {
			return Status{}, ErrMessage
		}
	case "failed":
		switch s.ErrorCode {
		case "source_unavailable", "permission_denied", "backend_unavailable", "cancelled", "native_failure":
		default:
			return Status{}, ErrMessage
		}
	default:
		return Status{}, ErrMessage
	}
	return s, nil
}
