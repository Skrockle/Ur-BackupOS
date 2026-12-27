// Package slotimage packs one system slot of the appliance into an archive,
// writes it into an empty file system and checks the result entry by entry.
//
// The archive is a gzip-compressed tar: first the manifest, then every distinct
// file content once, named by its SHA-256. The manifest alone decides what
// appears in the slot; whoever trusts its digest trusts the whole slot. The
// package verifies no signature and knows no devices.
package slotimage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path"
	"strings"
	"unicode/utf8"

	"ur-backupos/internal/strictjson"
)

const (
	manifestName  = "manifest.json"
	contentPrefix = "content/"

	maxManifest = 64 << 20
	maxEntries  = 300_000
	maxFile     = 2 << 30
	maxXattr    = 4 << 10
)

// SlotFiles belong to the slot and not to the release: they name the file
// system or identify the installation. The archive never contains them.
func SlotFiles() []string { return []string{"etc/fstab", "etc/machine-id"} }

const (
	kindDirectory = "d"
	kindFile      = "f"
	kindLink      = "l"
)

// Entry is one path of the slot, relative to its root.
type Entry struct {
	Path       string `json:"path"`
	Kind       string `json:"kind"`
	Mode       uint32 `json:"mode"`
	UID        uint32 `json:"uid"`
	GID        uint32 `json:"gid"`
	Modified   int64  `json:"modified"`
	Size       int64  `json:"size,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
	Target     string `json:"target,omitempty"`
	Label      string `json:"label,omitempty"`
	Capability []byte `json:"capability,omitempty"`
}

// Manifest lists every entry, parents before children, in path order.
type Manifest struct {
	Format  int     `json:"format"`
	Entries []Entry `json:"entries"`
}

var errManifest = errors.New("slot manifest is invalid")

// encode returns the canonical bytes; only these are ever accepted again.
func (m Manifest) encode() ([]byte, error) {
	if err := m.validate(); err != nil {
		return nil, err
	}
	data, err := json.Marshal(m)
	if err != nil || len(data) > maxManifest {
		return nil, errManifest
	}
	return data, nil
}

// Digest is the SHA-256 of the manifest bytes.
func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Decode accepts exactly the canonical form of a valid manifest.
func Decode(data []byte) (Manifest, error) {
	var m Manifest
	if len(data) > maxManifest || strictjson.Decode(data, &m) != nil {
		return Manifest{}, errManifest
	}
	again, err := m.encode()
	if err != nil || !bytes.Equal(again, data) {
		return Manifest{}, errManifest
	}
	return m, nil
}

// Size is the sum of all file sizes in the written slot.
func (m Manifest) Size() (total int64) {
	for _, e := range m.Entries {
		total += e.Size
	}
	return total
}

func (m Manifest) validate() error {
	if m.Format != 1 || len(m.Entries) == 0 || len(m.Entries) > maxEntries {
		return errManifest
	}
	directories := make(map[string]bool)
	sizes := make(map[string]int64)
	seen := make(map[string]bool, len(m.Entries))
	for i, e := range m.Entries {
		if e.Mode&^uint32(0o7777) != 0 || e.Modified < 0 || len(e.Label) > maxXattr || strings.ContainsRune(e.Label, 0) || !utf8.ValidString(e.Label) || len(e.Capability) > maxXattr {
			return errManifest
		}
		// The root comes first and is the only entry without a parent.
		if i == 0 {
			if e.Path != "." || e.Kind != kindDirectory {
				return errManifest
			}
		} else if !validPath(e.Path) || seen[e.Path] || !directories[path.Dir(e.Path)] || (i > 1 && !before(m.Entries[i-1].Path, e.Path)) {
			return errManifest
		}
		seen[e.Path] = true
		for _, own := range SlotFiles() {
			if e.Path == own {
				return errManifest
			}
		}
		plain := e.Size == 0 && e.SHA256 == "" && len(e.Capability) == 0
		switch e.Kind {
		case kindDirectory:
			if !plain || e.Target != "" {
				return errManifest
			}
			directories[e.Path] = true
		case kindLink:
			if !plain || e.Target == "" || len(e.Target) > 4095 || strings.ContainsRune(e.Target, 0) || !utf8.ValidString(e.Target) {
				return errManifest
			}
		case kindFile:
			if e.Target != "" || e.Size < 0 || e.Size > maxFile || !validDigest(e.SHA256) {
				return errManifest
			}
			if size, ok := sizes[e.SHA256]; ok && size != e.Size {
				return errManifest
			}
			sizes[e.SHA256] = e.Size
		default:
			return errManifest
		}
	}
	return nil
}

func validPath(p string) bool {
	return p != "." && p != ".." && len(p) <= 4095 && path.Clean(p) == p && !path.IsAbs(p) && !strings.HasPrefix(p, "../") && !strings.ContainsRune(p, 0) && utf8.ValidString(p)
}

func validDigest(s string) bool {
	raw, err := hex.DecodeString(s)
	return err == nil && len(raw) == sha256.Size && strings.ToLower(s) == s
}

// before orders paths by their components, as a sorted directory walk does.
func before(a, b string) bool {
	return strings.ReplaceAll(a, "/", "\x00") < strings.ReplaceAll(b, "/", "\x00")
}
