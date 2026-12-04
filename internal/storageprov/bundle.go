package storageprov

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"ur-backupos/internal/secrets"
)

// BundleManifest describes the content of a data-pool recovery bundle: for
// each slot the LUKS header backup and the key that opens it. It contains no
// key material itself.
type BundleManifest struct {
	Format     int          `json:"format"`
	Cryptsetup string       `json:"cryptsetup_version"`
	Slots      []BundleSlot `json:"slots"`
}

type BundleSlot struct {
	Slot         string `json:"slot"`
	Serial       string `json:"serial"`
	LUKSUUID     string `json:"luks_uuid"`
	HeaderSHA256 string `json:"header_sha256"`
	KeySHA256    string `json:"key_sha256"`
}

var recipientPattern = regexp.MustCompile(`^age1[a-z0-9]{58}$`)

const maxBundleFile = 20 << 20

// CreateBundle writes one age-encrypted, gzip-compressed tar with the LUKS
// header backups and key files of the named slots. Every slot must be a whole
// disk carrying LUKS2 with a unique UUID. The output file is created
// exclusively with mode 0600; nothing is written on any error before the
// final write.
func CreateBundle(ctx context.Context, r Runner, targets []Target, keyDir, recipient, out string) (BundleManifest, error) {
	if !filepath.IsAbs(keyDir) || !filepath.IsAbs(out) || filepath.Clean(keyDir) != keyDir || filepath.Clean(out) != out {
		return BundleManifest{}, errors.New("key directory and output must be clean absolute paths")
	}
	if !recipientPattern.MatchString(recipient) {
		return BundleManifest{}, errors.New("recipient must be an age X25519 public key")
	}
	devices, err := Observe(ctx, r)
	if err != nil {
		return BundleManifest{}, err
	}
	work, err := os.MkdirTemp("", "urbackupos-bundle-")
	if err != nil {
		return BundleManifest{}, errors.New("temporary directory could not be created")
	}
	defer os.RemoveAll(work)
	ver, err := r.Run(ctx, nil, "cryptsetup", "--version")
	if err != nil {
		return BundleManifest{}, errors.New("cryptsetup version unavailable")
	}
	manifest := BundleManifest{Format: 1, Cryptsetup: strings.TrimSpace(string(ver))}
	files := map[string][]byte{}
	seen := map[string]bool{}
	for _, t := range targets {
		if !slotName.MatchString(t.Slot) || !serialName.MatchString(t.Serial) || seen[t.Slot] {
			return BundleManifest{}, errors.New("slot or serial is invalid or duplicated")
		}
		seen[t.Slot] = true
		var disk *Device
		for i := range devices {
			if devices[i].Serial == t.Serial {
				if disk != nil {
					return BundleManifest{}, fmt.Errorf("serial %s does not identify exactly one disk", t.Serial)
				}
				disk = &devices[i]
			}
		}
		if disk == nil || disk.Type != "disk" || disk.FSType != "crypto_LUKS" || !uuidName.MatchString(disk.UUID) {
			return BundleManifest{}, fmt.Errorf("slot %s is not a LUKS disk", t.Slot)
		}
		headerPath := filepath.Join(work, "hdr-"+t.Slot)
		if _, err := r.Run(ctx, nil, "cryptsetup", "luksHeaderBackup", "/dev/"+disk.Name, "--header-backup-file", headerPath); err != nil {
			return BundleManifest{}, fmt.Errorf("slot %s: header backup failed", t.Slot)
		}
		header, err := readBounded(headerPath)
		if err != nil || len(header) == 0 {
			return BundleManifest{}, fmt.Errorf("slot %s: header backup unreadable", t.Slot)
		}
		key, err := readBounded(filepath.Join(keyDir, "ubos-"+t.Slot+".key"))
		if err != nil || len(key) == 0 {
			return BundleManifest{}, fmt.Errorf("slot %s: key file unreadable", t.Slot)
		}
		files["headers/"+t.Slot+".luksheader"] = header
		files["keys/"+t.Slot+".key"] = key
		manifest.Slots = append(manifest.Slots, BundleSlot{Slot: t.Slot, Serial: t.Serial, LUKSUUID: disk.UUID, HeaderSHA256: sum(header), KeySHA256: sum(key)})
	}
	sortSlots(manifest.Slots)
	raw, _ := json.Marshal(manifest)
	files["manifest.json"] = raw
	var tarball bytes.Buffer
	gz := gzip.NewWriter(&tarball)
	tw := tar.NewWriter(gz)
	for _, name := range sortedNames(files) {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(files[name])), Typeflag: tar.TypeReg}); err != nil {
			return BundleManifest{}, errors.New("bundle could not be assembled")
		}
		if _, err := tw.Write(files[name]); err != nil {
			return BundleManifest{}, errors.New("bundle could not be assembled")
		}
	}
	if tw.Close() != nil || gz.Close() != nil {
		return BundleManifest{}, errors.New("bundle could not be assembled")
	}
	sealed, err := secrets.SealRecovery(tarball.Bytes(), recipient)
	if err != nil {
		return BundleManifest{}, errors.New("bundle could not be encrypted (too large for the recovery format?)")
	}
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return BundleManifest{}, errors.New("output file exists or cannot be created")
	}
	_, werr := f.Write(sealed)
	if serr := f.Sync(); werr != nil || serr != nil || f.Close() != nil {
		_ = os.Remove(out)
		return BundleManifest{}, errors.New("bundle could not be written")
	}
	return manifest, nil
}

// OpenBundle decrypts and fully validates a bundle: manifest, exact file set
// and every digest. It returns the manifest and the file contents.
func OpenBundle(path, identity string) (BundleManifest, map[string][]byte, error) {
	sealed, err := os.ReadFile(path)
	if err != nil {
		return BundleManifest{}, nil, errors.New("bundle unreadable")
	}
	plain, err := secrets.UnsealRecovery(sealed, identity)
	if err != nil {
		return BundleManifest{}, nil, errors.New("bundle cannot be decrypted with this identity")
	}
	gz, err := gzip.NewReader(bytes.NewReader(plain))
	if err != nil {
		return BundleManifest{}, nil, errors.New("bundle payload invalid")
	}
	files := map[string][]byte{}
	tr := tar.NewReader(io.LimitReader(gz, int64(secrets.MaxRecoveryPlaintext)*4))
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || h.Typeflag != tar.TypeReg || h.Size < 0 || h.Size > maxBundleFile+1 {
			return BundleManifest{}, nil, errors.New("bundle payload invalid")
		}
		body, err := io.ReadAll(io.LimitReader(tr, h.Size+1))
		if err != nil || int64(len(body)) != h.Size {
			return BundleManifest{}, nil, errors.New("bundle payload invalid")
		}
		if _, dup := files[h.Name]; dup {
			return BundleManifest{}, nil, errors.New("bundle payload invalid")
		}
		files[h.Name] = body
	}
	var m BundleManifest
	if json.Unmarshal(files["manifest.json"], &m) != nil || m.Format != 1 || len(m.Slots) == 0 {
		return BundleManifest{}, nil, errors.New("bundle manifest invalid")
	}
	if len(files) != 1+2*len(m.Slots) {
		return BundleManifest{}, nil, errors.New("bundle file set does not match the manifest")
	}
	for _, s := range m.Slots {
		if !slotName.MatchString(s.Slot) || !uuidName.MatchString(s.LUKSUUID) {
			return BundleManifest{}, nil, errors.New("bundle manifest invalid")
		}
		if sum(files["headers/"+s.Slot+".luksheader"]) != s.HeaderSHA256 || sum(files["keys/"+s.Slot+".key"]) != s.KeySHA256 {
			return BundleManifest{}, nil, errors.New("bundle digest mismatch")
		}
	}
	return m, files, nil
}

// ExtractBundle verifies a bundle and writes headers and keys into a new
// private directory for use on a replacement host.
func ExtractBundle(path, identity, dest string) (BundleManifest, error) {
	if !filepath.IsAbs(dest) || filepath.Clean(dest) != dest {
		return BundleManifest{}, errors.New("destination must be a clean absolute path")
	}
	m, files, err := OpenBundle(path, identity)
	if err != nil {
		return BundleManifest{}, err
	}
	if err := os.Mkdir(dest, 0o700); err != nil {
		return BundleManifest{}, errors.New("destination must be a new directory")
	}
	for _, s := range m.Slots {
		for name, body := range map[string][]byte{s.Slot + ".luksheader": files["headers/"+s.Slot+".luksheader"], s.Slot + ".key": files["keys/"+s.Slot+".key"]} {
			if err := os.WriteFile(filepath.Join(dest, name), body, 0o600); err != nil {
				return BundleManifest{}, errors.New("bundle content could not be written")
			}
		}
	}
	return m, nil
}

func readBounded(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBundleFile+1))
	if err != nil || len(data) > maxBundleFile {
		return nil, errors.New("file too large")
	}
	return data, nil
}

func sum(b []byte) string { d := sha256.Sum256(b); return hex.EncodeToString(d[:]) }

func sortSlots(s []BundleSlot) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j-1].Slot > s[j].Slot; j-- {
			s[j-1], s[j] = s[j], s[j-1]
		}
	}
}

func sortedNames(m map[string][]byte) []string {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	for i := 1; i < len(names); i++ {
		for j := i; j > 0 && names[j-1] > names[j]; j-- {
			names[j-1], names[j] = names[j], names[j-1]
		}
	}
	return names
}
