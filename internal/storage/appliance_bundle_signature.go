package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// rpmkeysBinary is the fixed absolute path of the native RPM signature tool.
// It is a variable only so tests can point it at a stand-in executable.
var rpmkeysBinary = "/usr/bin/rpmkeys"

const (
	rpmSignatureTimeout  = 60 * time.Second
	rpmSignatureMaxKey   = 1 << 20
	rpmSignatureMaxOuput = 1 << 16
)

// ApplianceBundleSignedRequest extends file verification with a pinned
// OpenPGP public key. The key file itself is pinned by SHA-256 so that a
// swapped key file is refused before it is ever imported.
type ApplianceBundleSignedRequest struct {
	ApplianceBundleVerifyRequest
	KeyFile   string `json:"key_file"`
	KeySHA256 string `json:"key_sha256"`
}

// ApplianceBundleSignedVerification adds signature evidence to the file
// verification. Signatures_verified counts RPM packages only; components are
// plain binaries and carry no RPM signature.
type ApplianceBundleSignedVerification struct {
	ApplianceBundleVerification
	KeySHA256          string `json:"key_sha256"`
	SignaturesVerified int    `json:"signatures_verified"`
	SignedVerified     bool   `json:"signed_verified"`
}

// VerifyApplianceBundleSignatures first performs the complete file
// verification, then checks every RPM against the pinned key with the native
// rpmkeys tool in a throw-away RPM database. Nothing in the system RPM
// database or on the file root is modified.
func VerifyApplianceBundleSignatures(request ApplianceBundleSignedRequest) (ApplianceBundleSignedVerification, error) {
	base, err := VerifyApplianceBundle(request.ApplianceBundleVerifyRequest)
	if err != nil {
		return ApplianceBundleSignedVerification{}, err
	}
	if !validApplianceDigest(request.KeySHA256) {
		return ApplianceBundleSignedVerification{}, errors.New("appliance bundle key digest must be 64 hex characters")
	}
	if request.KeyFile == "" || !filepath.IsAbs(request.KeyFile) {
		return ApplianceBundleSignedVerification{}, errors.New("appliance bundle key file must be an absolute path")
	}
	if err := verifyPinnedKey(request.KeyFile, request.KeySHA256); err != nil {
		return ApplianceBundleSignedVerification{}, err
	}
	dbPath, err := os.MkdirTemp("", "urbackupos-rpmdb-")
	if err != nil {
		return ApplianceBundleSignedVerification{}, errors.New("appliance bundle signature database could not be created")
	}
	defer os.RemoveAll(dbPath)
	ctx, cancel := context.WithTimeout(context.Background(), rpmSignatureTimeout)
	defer cancel()
	if _, err := runRpmkeys(ctx, "--dbpath", dbPath, "--import", request.KeyFile); err != nil {
		return ApplianceBundleSignedVerification{}, errors.New("appliance bundle key could not be imported")
	}
	verified := 0
	for _, pkg := range base.Packages {
		file := filepath.Join(request.FilesRoot, pkg.Name+"-"+pkg.Version+"."+pkg.Arch+".rpm")
		out, err := runRpmkeys(ctx, "--dbpath", dbPath, "--checksig", file)
		if err != nil || !signatureOutputOK(out) {
			return ApplianceBundleSignedVerification{}, errors.New("appliance bundle package signature is not valid for the pinned key")
		}
		verified++
	}
	return ApplianceBundleSignedVerification{
		ApplianceBundleVerification: base,
		KeySHA256:                   request.KeySHA256,
		SignaturesVerified:          verified,
		SignedVerified:              verified == len(base.Packages),
	}, nil
}

func verifyPinnedKey(path, want string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > rpmSignatureMaxKey {
		return errors.New("appliance bundle key file is not a readable regular file")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return errors.New("appliance bundle key file is not a readable regular file")
	}
	sum := sha256.Sum256(content)
	if hex.EncodeToString(sum[:]) != want {
		return errors.New("appliance bundle key file digest does not match the pin")
	}
	return nil
}

// signatureOutputOK accepts only rpmkeys' positive verdict. rpmkeys also
// exits zero for unsigned packages in some versions, so the text is checked.
func signatureOutputOK(out string) bool {
	line := strings.TrimSpace(out)
	if strings.Contains(line, "NOT OK") || strings.Contains(line, "NOKEY") || strings.Contains(line, "BAD") {
		return false
	}
	return strings.Contains(line, "digests signatures OK") || strings.Contains(line, "signatures OK")
}

func runRpmkeys(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, rpmkeysBinary, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "HOME=/nonexistent"}
	var out bytes.Buffer
	cmd.Stdout = &limitedBuffer{buf: &out, max: rpmSignatureMaxOuput}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Run(); err != nil {
		return out.String(), err
	}
	return out.String(), nil
}

type limitedBuffer struct {
	buf *bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if room := l.max - l.buf.Len(); room > 0 {
		if len(p) > room {
			l.buf.Write(p[:room])
		} else {
			l.buf.Write(p)
		}
	}
	return len(p), nil
}
