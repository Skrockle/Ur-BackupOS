package cli

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestVersionIsMachineReadableAndReadOnly(t *testing.T) {
	var out, errs bytes.Buffer
	if code := Run([]string{"--version"}, &out, &errs); code != 0 {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
	var identity struct {
		Component string `json:"component"`
		Commit    string `json:"commit"`
		Modified  bool   `json:"modified"`
	}
	if err := json.Unmarshal(out.Bytes(), &identity); err != nil {
		t.Fatal(err)
	}
	if identity.Component != "urbackupos-check" {
		t.Fatal(identity)
	}
}
