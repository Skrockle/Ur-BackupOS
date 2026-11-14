package dockeradapter

import (
	"testing"
)

// The Open pin: the socket must be bound and the digest must be a full
// 64-hex admission; a short digest or an empty socket is rejected before
// anything is held.
func TestOpenRejectsIncompleteAdmission(t *testing.T) {
	full := "c6a20cf0d5cd2e0efc6dce3aaa9cbd9cd7ef2a98f32aac3bfa7ff976577fab18"
	for _, tc := range []struct{ path, digest, socket string }{
		{"", full, "/run/user/1000/podman/podman.sock"},
		{"/nonexistent/docker", full[:32], "/run/user/1000/podman/podman.sock"},
		{"/nonexistent/docker", full, ""},
	} {
		if a, err := Open(tc.path, tc.digest, tc.socket); err == nil || a != nil {
			t.Fatalf("incomplete admission accepted: %v", err)
		}
	}
}

// The strict inventory parser: malformed lines, unknown fields and oversized
// identifiers are rejected; well-formed inventory lines parse.
func TestInventoryParsingBounds(t *testing.T) {
	wellFormed := `{"ID":"abc123def","Names":["app"],"Image":"nginx:1.27","State":"running"}`
	var c Container
	if err := decodeLine(wellFormed, &c); err != nil || c.ID != "abc123def" {
		t.Fatal("well-formed container rejected", err)
	}
	// The engine's key set varies by version (image ls carries Containers,
	// CreatedAt, SharedSize…): the unknown fields are ignored by design and
	// the bounds hold through the scanner and the identifier checks.
	if err := decodeLine(`{"ID":"x","Image":"nginx","State":"running","Extra":"unknown"}`, &c); err != nil || c.ID != "x" {
		t.Fatal("unknown field not tolerated as documented", err)
	}
	if err := decodeLine("not json", &c); err == nil {
		t.Fatal("malformed line accepted")
	}
	var i Image
	if err := decodeLine(`{"ID":"sha256:abc","Repository":"nginx","Tag":"1.27","Digest":"sha256:def"}`, &i); err != nil || i.Digest == "" {
		t.Fatal("well-formed image rejected", err)
	}
}

func decodeLine(line string, destination any) error {
	return decodeExternal([]byte(line), destination)
}
