package sysupdate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"

	"ur-backupos/internal/strictjson"
)

// A release publishes one package in parts, because servers on the way limit
// the size of a single file. The list names the parts in order. It is not
// signed: it only tells which part has to be fetched again. Whether the joined
// package may be installed is decided by Open alone.
const (
	// PartBytes is the published size of every part but the last.
	PartBytes = 90_000_000
	maxParts  = 99
	// MaxPartList bounds the list itself.
	MaxPartList = 64 << 10
)

var partNamePattern = regexp.MustCompile(`^ur-backupos-[0-9.]{3,14}(-dev\.[0-9]{1,4})?(-from-[0-9.]{3,14}(-dev\.[0-9]{1,4})?)?\.ubos\.[0-9]{2}$`)

type Part struct {
	Name   string `json:"name"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type PartList struct {
	Format  int    `json:"format"`
	Version int64  `json:"version"`
	Name    string `json:"name"`
	// Base is the version that a small package builds on.
	Base  string `json:"base,omitempty"`
	Bytes int64  `json:"bytes"`
	Parts []Part `json:"parts"`
}

// PartListName is the file that names the parts of a release; with a base that
// of its small package for systems with this version.
func PartListName(name, base string) string { return "ur-backupos-" + stem(name, base) + ".parts.json" }

func stem(name, base string) string {
	if base == "" {
		return name
	}
	return name + "-from-" + base
}

func (l PartList) partName(i int) string {
	return fmt.Sprintf("ur-backupos-%s.ubos.%02d", stem(l.Name, l.Base), i+1)
}

// ParsePartList accepts nothing that a release of this program would not have.
func ParsePartList(data []byte) (PartList, error) {
	var l PartList
	if len(data) > MaxPartList || strictjson.Decode(data, &l) != nil || !l.valid() {
		return PartList{}, ErrPackage
	}
	return l, nil
}

func (l PartList) valid() bool {
	if l.Format != 1 || !numbered(l.Name, l.Version) || l.Base != "" && (!namePattern.MatchString(l.Base) || l.Base == l.Name) || l.Bytes < 1 || l.Bytes > MaxPackage || len(l.Parts) < 1 || len(l.Parts) > maxParts {
		return false
	}
	var sum int64
	for i, p := range l.Parts {
		if p.Name != l.partName(i) || !partNamePattern.MatchString(p.Name) || !validDigest(p.SHA256) || p.Bytes < 1 || p.Bytes > MaxPackage {
			return false
		}
		sum += p.Bytes
	}
	return sum == l.Bytes
}

// Split writes a package as parts of at most size bytes and returns their list.
// create opens the file of one part.
func Split(r io.Reader, release Release, size int64, create func(name string) (io.WriteCloser, error)) (PartList, error) {
	l := PartList{Format: 1, Version: release.Version, Name: release.Name}
	if release.Base != nil {
		l.Base = release.Base.Name
	}
	if size < 1 {
		return l, errParameters
	}
	next := make([]byte, 1)
	n, err := io.ReadFull(r, next)
	for i := 0; n == 1; i++ {
		if i == maxParts {
			return l, errors.New("the package needs too many parts")
		}
		w, err := create(l.partName(i))
		if err != nil {
			return l, err
		}
		sum := sha256.New()
		written, err := copyPart(io.MultiWriter(w, sum), next, r, size)
		if err = errors.Join(err, w.Close()); err != nil {
			return l, err
		}
		l.Parts = append(l.Parts, Part{Name: l.partName(i), Bytes: written, SHA256: hex.EncodeToString(sum.Sum(nil))})
		l.Bytes += written
		if n, err = io.ReadFull(r, next); err != nil && err != io.EOF {
			return l, err
		}
	}
	if err != nil && err != io.EOF {
		return l, err
	}
	if !l.valid() {
		return l, errParameters
	}
	return l, nil
}

func copyPart(w io.Writer, first []byte, r io.Reader, size int64) (int64, error) {
	if _, err := w.Write(first); err != nil {
		return 0, err
	}
	n, err := io.Copy(w, io.LimitReader(r, size-1))
	return n + 1, err
}

// Encode is the published form of the list.
func (l PartList) Encode() ([]byte, error) {
	data, err := json.MarshalIndent(l, "", "  ")
	return append(data, '\n'), err
}

// Check copies one part and refuses it unless it is exactly the listed one.
func (p Part) Check(w io.Writer, r io.Reader) error {
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, sum), io.LimitReader(r, p.Bytes+1))
	if err != nil {
		return err
	}
	if n != p.Bytes || hex.EncodeToString(sum.Sum(nil)) != p.SHA256 {
		return ErrPackage
	}
	return nil
}
