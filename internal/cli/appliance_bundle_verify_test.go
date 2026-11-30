package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// writeBundleFiles creates the exact file set for bundleInput and returns the
// JSON input pointing at it, with digests computed from the real content.
func writeBundleFiles(t *testing.T, root string, tamper func(name string, content []byte) []byte) string {
	t.Helper()
	files := map[string][]byte{
		"kernel-core-5.14.0-503.22.1.el10_0.x86_64.rpm": bytes.Repeat([]byte{0x4b}, 12445184%9973),
		"rocky-release-10.1.noarch.rpm":                 bytes.Repeat([]byte{0x52}, 32112%997),
		"urbackupos-agent-0.1.0":                        []byte("agent-binary-synthetic"),
		"urbackupos-server-0.1.0":                       []byte("server-binary-synthetic"),
	}
	for name, content := range files {
		if tamper != nil {
			content = tamper(name, content)
		}
		if err := os.WriteFile(filepath.Join(root, name), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	sum := func(name string, content []byte) string {
		digest := sha256.Sum256(content)
		return hex.EncodeToString(digest[:])
	}
	body := fmt.Sprintf(`{
  "format": 1,
  "profile": "usb",
  "rocky_release": "10.1",
  "schema_span": {"min": 1, "max": 17},
  "slot_payload_bytes": 5000000000,
  "packages": [
    {"name": "kernel-core", "version": "5.14.0-503.22.1.el10_0", "arch": "x86_64", "sha256": %q, "bytes": %d},
    {"name": "rocky-release", "version": "10.1", "arch": "noarch", "sha256": %q, "bytes": %d}
  ],
  "components": [
    {"name": "urbackupos-server", "version": "0.1.0", "sha256": %q, "bytes": %d},
    {"name": "urbackupos-agent", "version": "0.1.0", "sha256": %q, "bytes": %d}
  ],
  "files_root": %q
}`,
		sum("kernel-core", files["kernel-core-5.14.0-503.22.1.el10_0.x86_64.rpm"]), len(files["kernel-core-5.14.0-503.22.1.el10_0.x86_64.rpm"]),
		sum("rocky-release", files["rocky-release-10.1.noarch.rpm"]), len(files["rocky-release-10.1.noarch.rpm"]),
		sum("urbackupos-server", files["urbackupos-server-0.1.0"]), len(files["urbackupos-server-0.1.0"]),
		sum("urbackupos-agent", files["urbackupos-agent-0.1.0"]), len(files["urbackupos-agent-0.1.0"]),
		root)
	return body
}

func TestApplianceBundleVerifyChecksRealFilesAgainstManifest(t *testing.T) {
	root := t.TempDir()
	input := inputFile(t, writeBundleFiles(t, root, nil))
	var first, second, diagnostics bytes.Buffer
	if code := Run([]string{"appliance-bundle-verify", input}, &first, &diagnostics); code != 0 || diagnostics.Len() != 0 {
		t.Fatalf("verified manifest was not returned: exit=%d, %s", code, diagnostics.String())
	}
	if code := Run([]string{"appliance-bundle-verify", input}, &second, &diagnostics); code != 0 {
		t.Fatalf("second run failed: exit=%d, %s", code, diagnostics.String())
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Fatal("repeated verification runs are not byte-identical")
	}
	var got struct {
		Verified      bool   `json:"verified"`
		FilesVerified int    `json:"files_verified"`
		FilesRoot     string `json:"files_root"`
		PayloadBytes  uint64 `json:"payload_bytes"`
	}
	if err := json.Unmarshal(first.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Verified || got.FilesVerified != 4 || got.FilesRoot != root || got.PayloadBytes == 0 {
		t.Fatalf("wrong verification report: %+v", got)
	}
}

func TestApplianceBundleVerifyRejectsMismatchingFileSets(t *testing.T) {
	t.Run("missing-file", func(t *testing.T) {
		root := t.TempDir()
		input := inputFile(t, writeBundleFiles(t, root, nil))
		if err := os.Remove(filepath.Join(root, "rocky-release-10.1.noarch.rpm")); err != nil {
			t.Fatal(err)
		}
		var out, errOut bytes.Buffer
		if code := Run([]string{"appliance-bundle-verify", input}, &out, &errOut); code == 0 || out.Len() != 0 || errOut.Len() == 0 {
			t.Fatalf("missing file was not rejected: exit=%d, stdout=%q", code, out.String())
		}
	})
	t.Run("extra-file", func(t *testing.T) {
		root := t.TempDir()
		input := inputFile(t, writeBundleFiles(t, root, nil))
		if err := os.WriteFile(filepath.Join(root, "unlisted-entry"), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		var out, errOut bytes.Buffer
		if code := Run([]string{"appliance-bundle-verify", input}, &out, &errOut); code == 0 || out.Len() != 0 || errOut.Len() == 0 {
			t.Fatalf("extra file was not rejected: exit=%d, stdout=%q", code, out.String())
		}
	})
	t.Run("tampered-content", func(t *testing.T) {
		root := t.TempDir()
		input := inputFile(t, writeBundleFiles(t, root, func(name string, content []byte) []byte {
			if name == "urbackupos-server-0.1.0" {
				content = append(append([]byte{}, content...), '!')
			}
			return content
		}))
		var out, errOut bytes.Buffer
		if code := Run([]string{"appliance-bundle-verify", input}, &out, &errOut); code == 0 || out.Len() != 0 || errOut.Len() == 0 {
			t.Fatalf("tampered content was not rejected: exit=%d, stdout=%q", code, out.String())
		}
	})
	t.Run("size-mismatch", func(t *testing.T) {
		root := t.TempDir()
		input := inputFile(t, writeBundleFiles(t, root, func(name string, content []byte) []byte {
			if name == "urbackupos-agent-0.1.0" {
				return content[:len(content)-1]
			}
			return content
		}))
		var out, errOut bytes.Buffer
		if code := Run([]string{"appliance-bundle-verify", input}, &out, &errOut); code == 0 || out.Len() != 0 || errOut.Len() == 0 {
			t.Fatalf("size mismatch was not rejected: exit=%d, stdout=%q", code, out.String())
		}
	})
	t.Run("symlink-entry", func(t *testing.T) {
		root := t.TempDir()
		input := inputFile(t, writeBundleFiles(t, root, nil))
		target := filepath.Join(root, "urbackupos-agent-0.1.0")
		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("/etc/passwd", target); err != nil {
			if runtime.GOOS == "windows" {
				// Without SeCreateSymbolicLinkPrivilege (or developer mode) the
				// fixture cannot be created; the rejection itself stays proven on
				// POSIX runners and on privileged Windows runners.
				t.Skipf("symlink fixture unavailable on this Windows runner: %v", err)
			}
			t.Fatal(err)
		}
		var out, errOut bytes.Buffer
		if code := Run([]string{"appliance-bundle-verify", input}, &out, &errOut); code == 0 || out.Len() != 0 || errOut.Len() == 0 {
			t.Fatalf("symlink entry was not rejected: exit=%d, stdout=%q", code, out.String())
		}
	})
	t.Run("subdirectory-entry", func(t *testing.T) {
		root := t.TempDir()
		input := inputFile(t, writeBundleFiles(t, root, nil))
		if err := os.Mkdir(filepath.Join(root, "nested"), 0700); err != nil {
			t.Fatal(err)
		}
		var out, errOut bytes.Buffer
		if code := Run([]string{"appliance-bundle-verify", input}, &out, &errOut); code == 0 || out.Len() != 0 || errOut.Len() == 0 {
			t.Fatalf("subdirectory entry was not rejected: exit=%d, stdout=%q", code, out.String())
		}
	})
	t.Run("missing-root", func(t *testing.T) {
		root := t.TempDir()
		input := inputFile(t, writeBundleFiles(t, root, nil))
		if err := os.RemoveAll(root); err != nil {
			t.Fatal(err)
		}
		var out, errOut bytes.Buffer
		if code := Run([]string{"appliance-bundle-verify", input}, &out, &errOut); code == 0 || out.Len() != 0 || errOut.Len() == 0 {
			t.Fatalf("missing root was not rejected: exit=%d, stdout=%q", code, out.String())
		}
	})
}
