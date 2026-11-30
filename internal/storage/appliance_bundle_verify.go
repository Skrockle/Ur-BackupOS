package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// ApplianceBundleVerifyRequest extends the strict bundle composition with
// the absolute directory of real files to check against it. Verification is
// read-only; nothing is executed, written or downloaded.
type ApplianceBundleVerifyRequest struct {
	ApplianceBundleRequest
	FilesRoot string `json:"files_root"`
}

// ApplianceBundleVerification is the canonical manifest plus file-level
// evidence. A matching digest proves integrity against the requirement, not
// origin or authenticity.
type ApplianceBundleVerification struct {
	ApplianceBundle
	FilesRoot     string `json:"files_root"`
	FilesVerified int    `json:"files_verified"`
	Verified      bool   `json:"verified"`
}

// VerifyApplianceBundle validates the composition, then checks that
// files_root contains exactly the derived bundle files with matching size
// and SHA-256 digest. Derived names come from charset-validated fields and
// cannot contain path separators.
func VerifyApplianceBundle(request ApplianceBundleVerifyRequest) (ApplianceBundleVerification, error) {
	manifest, err := BundleAppliance(request.ApplianceBundleRequest)
	if err != nil {
		return ApplianceBundleVerification{}, err
	}
	if request.FilesRoot == "" || !filepath.IsAbs(request.FilesRoot) {
		return ApplianceBundleVerification{}, errors.New("appliance bundle files root must be an absolute path")
	}
	entries, err := os.ReadDir(request.FilesRoot)
	if err != nil {
		return ApplianceBundleVerification{}, errors.New("appliance bundle files root is not a readable directory")
	}
	expected := make(map[string]ApplianceBundleEntry, len(manifest.Packages)+len(manifest.Components))
	for _, entry := range manifest.Packages {
		expected[entry.Name+"-"+entry.Version+"."+entry.Arch+".rpm"] = entry
	}
	for _, entry := range manifest.Components {
		expected[entry.Name+"-"+entry.Version] = entry
	}
	if len(expected) != len(manifest.Packages)+len(manifest.Components) {
		return ApplianceBundleVerification{}, errors.New("appliance bundle entries derive colliding file names")
	}
	if len(entries) != len(expected) {
		return ApplianceBundleVerification{}, errors.New("appliance bundle files root does not contain exactly the manifest files")
	}
	verified := 0
	for _, dirEntry := range entries {
		if !dirEntry.Type().IsRegular() {
			return ApplianceBundleVerification{}, errors.New("appliance bundle files root contains a non-regular entry")
		}
		entry, listed := expected[dirEntry.Name()]
		if !listed {
			return ApplianceBundleVerification{}, errors.New("appliance bundle files root contains an unlisted file")
		}
		if err := verifyBundleFile(filepath.Join(request.FilesRoot, dirEntry.Name()), entry); err != nil {
			return ApplianceBundleVerification{}, err
		}
		verified++
	}
	return ApplianceBundleVerification{
		ApplianceBundle: manifest,
		FilesRoot:       request.FilesRoot,
		FilesVerified:   verified,
		Verified:        verified == len(expected),
	}, nil
}

// verifyBundleFile streams one file and compares size and digest against
// the manifest requirement.
func verifyBundleFile(path string, entry ApplianceBundleEntry) error {
	file, err := os.Open(path)
	if err != nil {
		return errors.New("appliance bundle file is not readable")
	}
	defer file.Close()
	hasher := sha256.New()
	written, err := io.Copy(hasher, file)
	if err != nil {
		return errors.New("appliance bundle file is not readable")
	}
	if written < 0 || uint64(written) != entry.Bytes {
		return errors.New("appliance bundle file size does not match the manifest")
	}
	if hex.EncodeToString(hasher.Sum(nil)) != entry.SHA256 {
		return errors.New("appliance bundle file digest does not match the manifest")
	}
	return nil
}
