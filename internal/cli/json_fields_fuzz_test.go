package cli

import (
	"encoding/json"
	"testing"
)

// FuzzValidateFields exercises the untrusted JSON boundary. Accepted input must
// also be valid JSON to the standard decoder; all other input must fail safely.
func FuzzValidateFields(f *testing.F) {
	for _, seed := range []string{
		poolJSON, archiveJSON, clientJSON, `{"a":1,"a":2}`,
		`{"A":true}`, `{"a":[null,{"b":2}]}`, `{`, `{} {}`, "",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 8192 {
			t.Skip()
		}
		if err := validateFields(data); err == nil && !json.Valid(data) {
			t.Fatal("field validator accepted invalid JSON")
		}
	})
}
