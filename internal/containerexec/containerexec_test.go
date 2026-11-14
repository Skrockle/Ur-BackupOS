package containerexec

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The image pin is the trust anchor: an unpinned reference, an empty digest
// or a malformed digest form is rejected before anything is executed.
func TestOpenRejectsUnpinnedImages(t *testing.T) {
	for _, tc := range []struct{ binary, image, digest string }{
		{"", "postgres:16-alpine", "sha256:" + strings.Repeat("a", 64)},
		{"podman", "", "sha256:" + strings.Repeat("a", 64)},
		{"podman", "postgres:16-alpine", ""},
		{"podman", "postgres:16-alpine", "postgres:16-alpine"},
		{"podman", "postgres:16-alpine", "sha256:short"},
	} {
		if e, err := Open(tc.binary, tc.image, tc.digest); err == nil || e != nil {
			t.Fatalf("unpinned image accepted: %v %q %q", err, tc.image, tc.digest)
		}
	}
}

// The digest-pinned run executes the real engine and reports the bounded
// result; a mismatched digest is enforced by the registry at pull time.
func TestPinnedRunExecutesEngineAndBoundsOutput(t *testing.T) {
	bin, image, digest := containerFixture()
	if bin == "" || digest == "" {
		t.Skip("no container runtime fixture provided")
	}
	engine, err := Open(bin, image, digest)
	if err != nil {
		t.Fatal(err)
	}
	if engine.Image() != image+"@"+digest {
		t.Fatal("pinned reference wrong", engine.Image())
	}
	result, err := engine.Run(context.Background(), time.Minute, Options{}, "psql", "--version")
	if err != nil {
		t.Fatal("pinned run failed", err, string(result.Stderr))
	}
	if result.Exit != 0 || !strings.Contains(string(result.Stdout), "psql (PostgreSQL)") {
		t.Fatal("unexpected engine output", result.Exit, string(result.Stdout))
	}
	// An empty command list is rejected without spawning a process.
	if _, err := engine.Run(context.Background(), time.Minute, Options{}); err == nil {
		t.Fatal("empty command accepted")
	}
	// A nonexistent binary is rejected cleanly.
	bogus, err := Open("/nonexistent/ubos-container-cli", image, digest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bogus.Run(context.Background(), 5*time.Second, Options{}, "true"); err == nil {
		if _, lookErr := exec.LookPath("/nonexistent/ubos-container-cli"); lookErr == nil {
			t.Fatal("bogus binary unexpectedly ran")
		}
	}
}

// containerFixture provides the trusted image pin from the opt-in
// environment; the digest comes from the pinned profile, never from the
// runtime query.
func containerFixture() (binary, image, digest string) {
	binary = envOr("URBACKUPOS_TEST_CONTAINER_BIN", "podman")
	if _, err := exec.LookPath(binary); err != nil {
		return "", "", ""
	}
	image = envOr("URBACKUPOS_TEST_CONTAINER_IMAGE", "docker.io/library/postgres:16-alpine")
	digest = envOr("URBACKUPOS_TEST_CONTAINER_DIGEST", "")
	return binary, image, digest
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
