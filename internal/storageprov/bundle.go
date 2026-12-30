package storageprov

import (
	"archive/tar"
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
	"slices"
	"strings"

	"filippo.io/age"
)

// BundleManifest describes the content of a data-pool recovery bundle: for
// each slot the LUKS header backup and the key that opens it. It contains no
// key material itself.
type BundleManifest struct {
	Format     int    `json:"format"`
	Cryptsetup string `json:"cryptsetup_version"`
	// Shape is set from format 2 on, which every pool but the standard one uses.
	Shape *Shape       `json:"shape,omitempty"`
	Slots []BundleSlot `json:"slots"`
}

type BundleSlot struct {
	Slot         string `json:"slot"`
	Serial       string `json:"serial"`
	LUKSUUID     string `json:"luks_uuid"`
	HeaderSHA256 string `json:"header_sha256"`
	KeySHA256    string `json:"key_sha256"`
}

var recipientPattern = regexp.MustCompile(`^age1[a-z0-9]{58}$`)

const (
	maxBundleFile = 20 << 20
	// maxBundlePayload bounds what a reader accepts. Headers of 16 MiB are
	// streamed one at a time, so this costs disk space and time, not memory.
	maxBundlePayload = MaxPoolDisks * (17 << 20)
)

// CreateBundle writes one age-encrypted tar with the LUKS header backups and
// key files of the named slots. Every slot must be a whole disk carrying LUKS2
// with a unique UUID. Headers are streamed one at a time (a 16 MiB random
// header does not compress, so no gzip) so memory stays small. The manifest is
// the last tar entry. The output file is created exclusively with mode 0600
// and removed again on any error. shape is the recorded shape of the pool, so
// that the pool file can be written again on a replacement device.
func CreateBundle(ctx context.Context, r Runner, targets []Target, shape Shape, keyDir, recipient, out string) (BundleManifest, error) {
	if !filepath.IsAbs(keyDir) || !filepath.IsAbs(out) || filepath.Clean(keyDir) != keyDir || filepath.Clean(out) != out {
		return BundleManifest{}, errors.New("key directory and output must be clean absolute paths")
	}
	shape = shape.orStandard()
	if err := shape.check(); err != nil {
		return BundleManifest{}, err
	}
	names := shape.Layout.SlotNames()
	rcpt, err := age.ParseX25519Recipient(recipient)
	if err != nil || !recipientPattern.MatchString(recipient) {
		return BundleManifest{}, errors.New("recipient must be an age X25519 public key")
	}
	devices, err := Observe(ctx, r)
	if err != nil {
		return BundleManifest{}, err
	}
	ver, err := r.Run(ctx, nil, "cryptsetup", "--version")
	if err != nil {
		return BundleManifest{}, errors.New("cryptsetup version unavailable")
	}
	// Validate every target before anything is written.
	type item struct {
		t    Target
		disk Device
	}
	var items []item
	seen, seenSerial := map[string]bool{}, map[string]bool{}
	for _, t := range targets {
		if !slices.Contains(names, t.Slot) || !serialName.MatchString(t.Serial) || seen[t.Slot] || seenSerial[t.Serial] {
			return BundleManifest{}, errors.New("slot or serial is invalid or duplicated")
		}
		seen[t.Slot], seenSerial[t.Serial] = true, true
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
		items = append(items, item{t, *disk})
	}
	slices.SortFunc(items, func(a, b item) int { return compareSlots(a.t.Slot, b.t.Slot) })
	work, err := os.MkdirTemp(keyDir, ".bundle-")
	if err != nil {
		return BundleManifest{}, errors.New("temporary directory could not be created")
	}
	defer os.RemoveAll(work)
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return BundleManifest{}, errors.New("output file exists or cannot be created")
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
			_ = os.Remove(out)
		}
	}()
	enc, err := age.Encrypt(f, rcpt)
	if err != nil {
		return BundleManifest{}, errors.New("bundle could not be encrypted")
	}
	tw := tar.NewWriter(enc)
	manifest := BundleManifest{Format: 1, Cryptsetup: strings.TrimSpace(string(ver))}
	if !shape.standard() {
		manifest.Format, manifest.Shape = 2, &shape
	}
	var total int64
	for _, it := range items {
		slot := it.t.Slot
		headerPath := filepath.Join(work, "hdr-"+slot)
		if _, err := r.Run(ctx, nil, "cryptsetup", "luksHeaderBackup", "/dev/"+it.disk.Name, "--header-backup-file", headerPath); err != nil {
			return BundleManifest{}, fmt.Errorf("slot %s: header backup failed", slot)
		}
		headerSum, hsize, err := addFile(tw, "headers/"+slot+".luksheader", headerPath)
		_ = os.Remove(headerPath)
		total += hsize
		if err != nil {
			return BundleManifest{}, fmt.Errorf("slot %s: header backup unreadable", slot)
		}
		keySum, ksize, err := addFile(tw, "keys/"+slot+".key", filepath.Join(keyDir, "ubos-"+slot+".key"))
		if err != nil {
			return BundleManifest{}, fmt.Errorf("slot %s: key file unreadable", slot)
		}
		total += ksize
		// Stay below what the reader accepts, so a bundle that was written can
		// always be verified again (tar framing needs a little room).
		if total > maxBundlePayload-(16<<20) {
			return BundleManifest{}, errors.New("bundle would exceed the supported size")
		}
		manifest.Slots = append(manifest.Slots, BundleSlot{Slot: slot, Serial: it.t.Serial, LUKSUUID: it.disk.UUID, HeaderSHA256: headerSum, KeySHA256: keySum})
	}
	raw, _ := json.Marshal(manifest)
	if tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(raw)), Typeflag: tar.TypeReg}) != nil {
		return BundleManifest{}, errors.New("bundle could not be assembled")
	}
	if _, err := tw.Write(raw); err != nil || tw.Close() != nil || enc.Close() != nil || f.Sync() != nil || f.Close() != nil {
		return BundleManifest{}, errors.New("bundle could not be written")
	}
	ok = true
	return manifest, nil
}

// addFile appends a regular file of up to maxBundleFile bytes to the tar and
// returns its SHA-256, reading the file only once.
func addFile(tw *tar.Writer, name, path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxBundleFile {
		return "", 0, errors.New("file unusable")
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: info.Size(), Typeflag: tar.TypeReg}); err != nil {
		return "", 0, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tw, h), io.LimitReader(f, info.Size()))
	if err != nil || n != info.Size() {
		return "", 0, errors.New("file changed while reading")
	}
	return hex.EncodeToString(h.Sum(nil)), info.Size(), nil
}

// scanBundle decrypts and walks a bundle once. Each entry is hashed; entries
// accepted by keep are returned in full (keys, manifest), all others are
// discarded after hashing, and sink (if set) receives every header stream.
func scanBundle(path, identity string, sink func(slot string, r io.Reader) error) (BundleManifest, map[string][]byte, error) {
	id, err := age.ParseX25519Identity(identity)
	if err != nil {
		return BundleManifest{}, nil, errors.New("identity rejected")
	}
	f, err := os.Open(path)
	if err != nil {
		return BundleManifest{}, nil, errors.New("bundle unreadable")
	}
	defer f.Close()
	dec, err := age.Decrypt(f, id)
	if err != nil {
		return BundleManifest{}, nil, errors.New("bundle cannot be decrypted with this identity")
	}
	tr := tar.NewReader(io.LimitReader(dec, maxBundlePayload))
	digests := map[string]string{}
	small := map[string][]byte{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || h.Typeflag != tar.TypeReg || h.Size <= 0 || h.Size > maxBundleFile {
			return BundleManifest{}, nil, errors.New("bundle payload invalid")
		}
		if _, dup := digests[h.Name]; dup {
			return BundleManifest{}, nil, errors.New("bundle payload invalid")
		}
		hash := sha256.New()
		var src io.Reader = io.TeeReader(io.LimitReader(tr, h.Size), hash)
		switch {
		case h.Name == "manifest.json" || strings.HasPrefix(h.Name, "keys/"):
			body, err := io.ReadAll(src)
			if err != nil || int64(len(body)) != h.Size {
				return BundleManifest{}, nil, errors.New("bundle payload invalid")
			}
			small[h.Name] = body
		case strings.HasPrefix(h.Name, "headers/") && strings.HasSuffix(h.Name, ".luksheader"):
			slot := strings.TrimSuffix(strings.TrimPrefix(h.Name, "headers/"), ".luksheader")
			if !slotName.MatchString(slot) {
				return BundleManifest{}, nil, errors.New("bundle payload invalid")
			}
			if sink != nil {
				if err := sink(slot, src); err != nil {
					return BundleManifest{}, nil, err
				}
			}
			if n, err := io.Copy(io.Discard, src); err != nil || n < 0 {
				return BundleManifest{}, nil, errors.New("bundle payload invalid")
			}
		default:
			return BundleManifest{}, nil, errors.New("bundle payload invalid")
		}
		digests[h.Name] = hex.EncodeToString(hash.Sum(nil))
	}
	var m BundleManifest
	if json.Unmarshal(small["manifest.json"], &m) != nil || len(m.Slots) == 0 {
		return BundleManifest{}, nil, errors.New("bundle manifest invalid")
	}
	if !(m.Format == 1 && m.Shape == nil) && !(m.Format == 2 && m.Shape != nil && m.Shape.check() == nil) {
		return BundleManifest{}, nil, errors.New("bundle manifest invalid")
	}
	if len(digests) != 1+2*len(m.Slots) {
		return BundleManifest{}, nil, errors.New("bundle file set does not match the manifest")
	}
	for _, s := range m.Slots {
		if !slotName.MatchString(s.Slot) || !uuidName.MatchString(s.LUKSUUID) ||
			digests["headers/"+s.Slot+".luksheader"] != s.HeaderSHA256 || digests["keys/"+s.Slot+".key"] != s.KeySHA256 {
			return BundleManifest{}, nil, errors.New("bundle digest mismatch")
		}
	}
	return m, small, nil
}

// OpenBundle decrypts and fully validates a bundle without keeping the
// headers in memory. It returns the manifest and the (small) key files.
func OpenBundle(path, identity string) (BundleManifest, map[string][]byte, error) {
	return scanBundle(path, identity, nil)
}

// ExtractBundle verifies a bundle and writes headers and keys into a new
// private directory for use on a replacement host, together with the pool file
// if the bundle holds the whole pool. Headers are streamed to disk; on any failure the new directory is removed again.
func ExtractBundle(path, identity, dest string) (BundleManifest, error) {
	if !filepath.IsAbs(dest) || filepath.Clean(dest) != dest {
		return BundleManifest{}, errors.New("destination must be a clean absolute path")
	}
	if err := os.Mkdir(dest, 0o700); err != nil {
		return BundleManifest{}, errors.New("destination must be a new directory")
	}
	done := false
	defer func() {
		if !done {
			_ = os.RemoveAll(dest)
		}
	}()
	m, small, err := scanBundle(path, identity, func(slot string, r io.Reader) error {
		out, err := os.OpenFile(filepath.Join(dest, slot+".luksheader"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return errors.New("bundle content could not be written")
		}
		if _, err := io.Copy(out, r); err != nil {
			return errors.New("bundle payload invalid (damaged or truncated)")
		}
		if out.Close() != nil {
			return errors.New("bundle content could not be written")
		}
		return nil
	})
	if err != nil {
		return BundleManifest{}, err
	}
	for _, s := range m.Slots {
		if err := os.WriteFile(filepath.Join(dest, s.Slot+".key"), small["keys/"+s.Slot+".key"], 0o600); err != nil {
			return BundleManifest{}, errors.New("bundle content could not be written")
		}
	}
	// Headers and keys are what counts: a pool file that cannot be made, for
	// example from a bundle of single slots, is left out.
	if pool := m.pool(); pool.check() == nil {
		if err := writePool(filepath.Join(dest, "pool.json"), pool); err != nil {
			return BundleManifest{}, errors.New("bundle content could not be written")
		}
	}
	done = true
	return m, nil
}

func (m BundleManifest) pool() Pool {
	p := Pool{Shape: Shape{Layout: StandardLayout()}}
	if m.Shape != nil {
		p.Shape = *m.Shape
	}
	for _, s := range m.Slots {
		p.Slots = append(p.Slots, PoolSlot{Slot: s.Slot, Serial: s.Serial, LUKSUUID: s.LUKSUUID})
	}
	return p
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
