//go:build !windows

package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeRpmkeys installs a stand-in rpmkeys. Import succeeds; checksig reports
// the verdict given, so the Go-side evaluation is exercised without a real
// RPM toolchain (the native proof runs on the lab host).
func fakeRpmkeys(t *testing.T, checksigLine string, importFails bool) {
	t.Helper()
	script := "#!/bin/sh\n"
	if importFails {
		script += "case \"$*\" in *--import*) exit 1;; esac\n"
	}
	script += "for last; do :; done\ncase \"$*\" in *--checksig*) echo \"$last: " + checksigLine + "\";; esac\nexit 0\n"
	path := filepath.Join(t.TempDir(), "rpmkeys")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	old := rpmkeysBinary
	rpmkeysBinary = path
	t.Cleanup(func() { rpmkeysBinary = old })
}

func signedRequest(t *testing.T) ApplianceBundleSignedRequest {
	t.Helper()
	root := t.TempDir()
	rpm := []byte("rpm-bytes")
	bin := []byte("agent-bytes")
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(root, "rocky-release-10.1.noarch.rpm"), rpm, 0o600))
	must(os.WriteFile(filepath.Join(root, "urbackupos-agent-0.1.0"), bin, 0o600))
	key := []byte("-----BEGIN PGP PUBLIC KEY BLOCK-----\nsynthetic\n")
	keyFile := filepath.Join(t.TempDir(), "RPM-GPG-KEY-Rocky-10")
	must(os.WriteFile(keyFile, key, 0o600))
	sum := func(b []byte) string { d := sha256.Sum256(b); return hex.EncodeToString(d[:]) }
	return ApplianceBundleSignedRequest{
		ApplianceBundleVerifyRequest: ApplianceBundleVerifyRequest{
			ApplianceBundleRequest: ApplianceBundleRequest{
				Format: 1, Profile: "usb", RockyRelease: "10.1",
				SchemaSpan:       ApplianceSchemaSpan{Min: 1, Max: 17},
				SlotPayloadBytes: 5_000_000_000,
				Packages:         []ApplianceBundleEntry{{Name: "rocky-release", Version: "10.1", Arch: "noarch", SHA256: sum(rpm), Bytes: uint64(len(rpm))}},
				Components:       []ApplianceBundleEntry{{Name: "urbackupos-agent", Version: "0.1.0", SHA256: sum(bin), Bytes: uint64(len(bin))}},
			},
			FilesRoot: root,
		},
		KeyFile:   keyFile,
		KeySHA256: sum(key),
	}
}

func TestSignaturesAcceptedOnPositiveVerdict(t *testing.T) {
	fakeRpmkeys(t, "digests signatures OK", false)
	got, err := VerifyApplianceBundleSignatures(signedRequest(t))
	if err != nil {
		t.Fatal(err)
	}
	if !got.SignedVerified || got.SignaturesVerified != 1 || !got.Verified {
		t.Fatalf("unexpected result %+v", got)
	}
}

func TestSignaturesRefusedFailClosed(t *testing.T) {
	cases := map[string]func(t *testing.T, r *ApplianceBundleSignedRequest){
		"wrong key pin": func(t *testing.T, r *ApplianceBundleSignedRequest) {
			r.KeySHA256 = strings.Repeat("a", 64)
		},
		"relative key": func(t *testing.T, r *ApplianceBundleSignedRequest) { r.KeyFile = "key.asc" },
		"missing key": func(t *testing.T, r *ApplianceBundleSignedRequest) {
			r.KeyFile = filepath.Join(t.TempDir(), "none")
		},
		"bad pin format": func(t *testing.T, r *ApplianceBundleSignedRequest) { r.KeySHA256 = "xyz" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			fakeRpmkeys(t, "digests signatures OK", false)
			r := signedRequest(t)
			mutate(t, &r)
			if _, err := VerifyApplianceBundleSignatures(r); err == nil {
				t.Fatal("expected refusal")
			}
		})
	}
	for name, line := range map[string]string{
		"nokey":    "digests SIGNATURES NOT OK",
		"unsigned": "digests OK",
		"bad":      "BAD",
		"no key":   "digests signatures NOKEY",
	} {
		t.Run(name, func(t *testing.T) {
			fakeRpmkeys(t, line, false)
			if _, err := VerifyApplianceBundleSignatures(signedRequest(t)); err == nil {
				t.Fatal("expected refusal")
			}
		})
	}
	t.Run("import fails", func(t *testing.T) {
		fakeRpmkeys(t, "digests signatures OK", true)
		if _, err := VerifyApplianceBundleSignatures(signedRequest(t)); err == nil {
			t.Fatal("expected refusal")
		}
	})
	t.Run("file tampered", func(t *testing.T) {
		fakeRpmkeys(t, "digests signatures OK", false)
		r := signedRequest(t)
		if err := os.WriteFile(filepath.Join(r.FilesRoot, "rocky-release-10.1.noarch.rpm"), []byte("evil"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := VerifyApplianceBundleSignatures(r); err == nil {
			t.Fatal("expected refusal")
		}
	})
}

func TestSignatureOutputIgnoresPathText(t *testing.T) {
	file := "/tmp/signatures OK/a.rpm"
	if signatureOutputOK(file+": digests OK", file) {
		t.Fatal("unsigned package with deceptive path accepted")
	}
	bad := "/tmp/BAD/a.rpm"
	if !signatureOutputOK(bad+": digests signatures OK", bad) {
		t.Fatal("signed package with BAD in path refused")
	}
	if signatureOutputOK("other.rpm: digests signatures OK", file) {
		t.Fatal("verdict for another file accepted")
	}
}
