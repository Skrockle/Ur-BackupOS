package agentwire

import (
	"encoding/json"
	"strings"
	"testing"
)

func validStatus() Status {
	return Status{ProtocolVersion: 1, JobID: "job", ExecutionID: strings.Repeat("a", 32), Sequence: 1, Phase: "uploading", FilesObserved: 3, BytesObserved: 700}
}
func TestStatusCannotAssertCommitOrCarrySecretsAndCommands(t *testing.T) {
	s := validStatus()
	data, _ := json.Marshal(s)
	got, e := DecodeStatus(data)
	if e != nil || got != s {
		t.Fatal("valid observation rejected")
	}
	for _, phase := range []string{"success", "succeeded", "committed", "healthy", ""} {
		bad := s
		bad.Phase = phase
		data, _ := json.Marshal(bad)
		if _, e := DecodeStatus(data); e == nil {
			t.Fatal("agent asserted completion", phase)
		}
	}
	for _, field := range []string{"password", "secret", "command", "arguments", "repository_url", "quiescent", "reference", "role", "scope"} {
		data, _ := json.Marshal(s)
		data = append(data[:len(data)-1], []byte(",\""+field+"\":\"untrusted\"}")...)
		if _, e := DecodeStatus(data); e == nil {
			t.Fatal("unknown sensitive field accepted", field)
		}
	}
}
func TestStatusRejectsAmbiguousUnboundedOrUnboundIdentity(t *testing.T) {
	s := validStatus()
	for _, change := range []func(*Status){func(s *Status) { s.ProtocolVersion = 2 }, func(s *Status) { s.JobID = "../job" }, func(s *Status) { s.ExecutionID = strings.Repeat("A", 32) }, func(s *Status) { s.Sequence = 0 }, func(s *Status) { s.Sequence = ^uint64(0) }, func(s *Status) { s.BytesObserved = ^uint64(0) }, func(s *Status) { s.ErrorCode = "raw native error" }} {
		bad := s
		change(&bad)
		data, _ := json.Marshal(bad)
		if _, e := DecodeStatus(data); e == nil {
			t.Fatal("malformed observation accepted")
		}
	}
	for _, data := range []string{"null", "{}", strings.Repeat("x", MaxStatusBytes+1), `{"protocol_version":1,"protocol_version":1}`, `{"ProtocolVersion":1}`} {
		if _, e := DecodeStatus([]byte(data)); e == nil {
			t.Fatal("ambiguous input accepted")
		}
	}
}
func TestFailureUsesClosedErrorCodes(t *testing.T) {
	s := validStatus()
	s.Phase = "failed"
	s.ErrorCode = "native_failure"
	data, _ := json.Marshal(s)
	if _, e := DecodeStatus(data); e != nil {
		t.Fatal(e)
	}
	s.ErrorCode = ""
	data, _ = json.Marshal(s)
	if _, e := DecodeStatus(data); e == nil {
		t.Fatal("unclassified failure accepted")
	}
}

func TestEndedCarriesNoErrorCode(t *testing.T) {
	s := validStatus()
	s.Phase = "ended"
	data, _ := json.Marshal(s)
	if _, e := DecodeStatus(data); e != nil {
		t.Fatal("terminal process-end observation rejected", e)
	}
	s.ErrorCode = "native_failure"
	data, _ = json.Marshal(s)
	if _, e := DecodeStatus(data); e == nil {
		t.Fatal("ended with an error code accepted")
	}
}
