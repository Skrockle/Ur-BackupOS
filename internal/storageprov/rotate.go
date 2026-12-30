package storageprov

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

var keyslotUnlocked = regexp.MustCompile(`Key slot ([0-9]{1,2}) unlocked`)

// RotateResult reports what was done per slot. The data volume key of a LUKS
// container does not change: a copy of the old header together with the old
// key still opens the disk. Rotation replaces the active keyslot; a full
// revocation requires re-encrypting the volume.
type RotateResult struct {
	Slot        string `json:"slot"`
	OldKeyslot  int    `json:"old_keyslot"`
	ArchivedKey string `json:"archived_key"`
}

// Rotate replaces the passphrase keyslot of each named, currently open slot:
// a new key is added and proven to unlock, the key file is switched (the old
// one is archived next to it, since older bundles need it), and only then the
// old keyslot is removed. Any failure stops the operation before the next
// destructive step; the key file always holds a key that unlocks the disk.
// Afterwards a new recovery bundle must be created.
func Rotate(ctx context.Context, r Runner, targets []Target, keyDir, mountRoot string) ([]RotateResult, error) {
	if !filepath.IsAbs(keyDir) || filepath.Clean(keyDir) != keyDir || !filepath.IsAbs(mountRoot) || filepath.Clean(mountRoot) != mountRoot {
		return nil, errors.New("key directory and mount root must be clean absolute paths")
	}
	devices, err := Observe(ctx, r)
	if err != nil {
		return nil, err
	}
	type job struct {
		t   Target
		dev string
	}
	var jobs []job
	seen, seenSerial := map[string]bool{}, map[string]bool{}
	for _, t := range targets {
		if !slotName.MatchString(t.Slot) || !serialName.MatchString(t.Serial) || seen[t.Slot] || seenSerial[t.Serial] {
			return nil, errors.New("slot or serial is invalid or duplicated")
		}
		seen[t.Slot], seenSerial[t.Serial] = true, true
		node, parent := findMapper(devices, "ubos-"+t.Slot)
		if node == nil || parent != t.Serial || node.Type != "crypt" || len(node.Mounts) != 1 || node.Mounts[0] != filepath.Join(mountRoot, t.Slot) {
			return nil, fmt.Errorf("slot %s is not an open, mounted LUKS disk on the named serial", t.Slot)
		}
		var dev string
		for _, d := range devices {
			if d.Serial == t.Serial && d.Type == "disk" && d.FSType == "crypto_LUKS" {
				dev = "/dev/" + d.Name
			}
		}
		if dev == "" {
			return nil, fmt.Errorf("slot %s: disk not found", t.Slot)
		}
		if _, err := os.Lstat(filepath.Join(keyDir, "ubos-"+t.Slot+".key")); err != nil {
			return nil, fmt.Errorf("slot %s: key file missing", t.Slot)
		}
		jobs = append(jobs, job{t, dev})
	}
	var results []RotateResult
	for _, j := range jobs {
		res, err := rotateOne(ctx, r, j.t.Slot, j.dev, keyDir)
		if err != nil {
			return results, fmt.Errorf("slot %s: %w", j.t.Slot, err)
		}
		results = append(results, res)
	}
	return results, nil
}

func rotateOne(ctx context.Context, r Runner, slot, dev, keyDir string) (RotateResult, error) {
	keyPath := filepath.Join(keyDir, "ubos-"+slot+".key")
	newPath := keyPath + ".new"
	out, err := r.Run(ctx, nil, "cryptsetup", "open", "--test-passphrase", "-v", "--key-file", keyPath, dev)
	if err != nil {
		return RotateResult{}, errors.New("current key does not unlock the disk")
	}
	m := keyslotUnlocked.FindSubmatch(out)
	if m == nil {
		return RotateResult{}, errors.New("current keyslot could not be determined")
	}
	oldSlot, _ := strconv.Atoi(string(m[1]))
	derivation, err := slotDerivation(ctx, r, dev, string(m[1]))
	if err != nil {
		return RotateResult{}, err
	}
	raw := make([]byte, 64)
	if _, err := rand.Read(raw); err != nil {
		return RotateResult{}, errors.New("no randomness")
	}
	f, err := os.OpenFile(newPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return RotateResult{}, errors.New("a pending new key file exists; resolve it first")
	}
	_, werr := f.Write([]byte(hex.EncodeToString(raw)))
	serr := f.Sync()
	if cerr := f.Close(); werr != nil || serr != nil || cerr != nil || syncDir(keyDir) != nil {
		_ = os.Remove(newPath)
		return RotateResult{}, errors.New("new key file could not be written")
	}
	if _, err := r.Run(ctx, nil, "cryptsetup", append(append([]string{"luksAddKey"}, derivation...), "--key-file", keyPath, dev, newPath)...); err != nil {
		_ = os.Remove(newPath)
		return RotateResult{}, errors.New("adding the new key failed")
	}
	// The new key must unlock before anything is removed.
	if _, err := r.Run(ctx, nil, "cryptsetup", "open", "--test-passphrase", "--key-file", newPath, dev); err != nil {
		return RotateResult{}, errors.New("new key does not unlock the disk; both keys are kept (new key in " + newPath + ")")
	}
	archived := fmt.Sprintf("%s.old-%d", keyPath, time.Now().Unix())
	if _, err := os.Lstat(archived); err == nil {
		return RotateResult{}, errors.New("archive name already exists")
	}
	if err := os.Link(keyPath, archived); err != nil {
		return RotateResult{}, errors.New("old key could not be archived; both keys are kept")
	}
	if err := os.Rename(newPath, keyPath); err != nil {
		return RotateResult{}, errors.New("key file could not be switched; both keys are kept")
	}
	// The old keyslot may only disappear once the new key file and the archive
	// are durably on disk; otherwise a crash could leave a disk that no key file
	// on the system opens.
	if err := syncDir(keyDir); err != nil {
		return RotateResult{}, errors.New("key directory could not be synced; both keys are kept")
	}
	if _, err := r.Run(ctx, nil, "cryptsetup", "luksKillSlot", "--key-file", keyPath, dev, strconv.Itoa(oldSlot)); err != nil {
		return RotateResult{}, errors.New("old keyslot could not be removed; the new key is active and the old one still unlocks")
	}
	return RotateResult{Slot: slot, OldKeyslot: oldSlot, ArchivedKey: filepath.Base(archived)}, nil
}

// slotDerivation keeps the kind of key derivation the container already uses:
// the fast one where the current key slot has it, otherwise the default.
func slotDerivation(ctx context.Context, r Runner, dev string, slot string) ([]string, error) {
	out, err := r.Run(ctx, nil, "cryptsetup", "luksDump", "--dump-json-metadata", dev)
	var header struct {
		Keyslots map[string]struct {
			KDF struct {
				Type string `json:"type"`
			} `json:"kdf"`
		} `json:"keyslots"`
	}
	if err != nil || json.Unmarshal(out, &header) != nil || header.Keyslots[slot].KDF.Type == "" {
		return nil, errors.New("key derivation of the current keyslot could not be determined")
	}
	if header.Keyslots[slot].KDF.Type == "pbkdf2" {
		return slotPBKDF, nil
	}
	return nil, nil
}

// syncDir flushes directory entries (new, linked and renamed files) to disk.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
