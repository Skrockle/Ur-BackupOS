package agentwire

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestGrantRequestCarriesOnlyExecutionIdentity(t *testing.T) {
	execution := strings.Repeat("a", 32)
	valid := `{"protocol_version":1,"job_id":"job","execution_id":"` + execution + `"}`
	request, err := DecodeGrantRequest([]byte(valid))
	if err != nil || request.JobID != "job" || request.ExecutionID != execution {
		t.Fatal("valid grant request rejected", err)
	}
	for name, body := range map[string]string{
		"recipient field":   `{"protocol_version":1,"job_id":"job","execution_id":"` + execution + `","recipient":"age1x"}`,
		"secret reference":  `{"protocol_version":1,"job_id":"job","execution_id":"` + execution + `","secret_id":"other"}`,
		"duplicate key":     `{"protocol_version":1,"protocol_version":1,"job_id":"job","execution_id":"` + execution + `"}`,
		"old version":       `{"protocol_version":0,"job_id":"job","execution_id":"` + execution + `"}`,
		"short execution":   `{"protocol_version":1,"job_id":"job","execution_id":"abc"}`,
		"upper execution":   `{"protocol_version":1,"job_id":"job","execution_id":"` + strings.Repeat("A", 32) + `"}`,
		"invalid job":       `{"protocol_version":1,"job_id":"../job","execution_id":"` + execution + `"}`,
		"oversized padding": valid + strings.Repeat(" ", MaxGrantRequestBytes),
	} {
		if _, err := DecodeGrantRequest([]byte(body)); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}

func TestGrantResponseIsBounded(t *testing.T) {
	data, err := json.Marshal(GrantResponse{Format: 1, Envelope: []byte("sealed")})
	if err != nil {
		t.Fatal(err)
	}
	if envelope, err := DecodeGrantResponse(data); err != nil || string(envelope) != "sealed" {
		t.Fatal("valid grant response rejected", err)
	}
	oversized, err := json.Marshal(GrantResponse{Format: 1, Envelope: make([]byte, MaxGrantResponseBytes)})
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{
		"empty envelope": []byte(`{"format":1,"envelope":""}`),
		"other format":   []byte(`{"format":2,"envelope":"c2VhbGVk"}`),
		"extra field":    []byte(`{"format":1,"envelope":"c2VhbGVk","value":"plain"}`),
		"oversized":      oversized,
	} {
		if _, err := DecodeGrantResponse(body); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}
