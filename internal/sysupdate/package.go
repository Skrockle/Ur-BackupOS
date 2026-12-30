package sysupdate

import (
	"archive/tar"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"time"

	"ur-backupos/internal/strictjson"

	"github.com/theupdateframework/go-tuf/v2/metadata"
	"github.com/theupdateframework/go-tuf/v2/metadata/trustedmetadata"
)

// A package is an uncompressed tar with exactly these members in this order.
// The metadata comes first, so a foreign package is refused before its large
// part is read.
const (
	memberRoots     = "roots.json"
	memberTimestamp = "timestamp.json"
	memberSnapshot  = "snapshot.json"
	memberTargets   = "targets.json"
	memberSlot      = "slot.tar.gz"

	maxMetadata = 1 << 20
	maxRoots    = 32
)

// Build signs a package. roots is the complete chain, first root first; slot
// yields the archive twice, once for its digest and once for the package.
func Build(w io.Writer, roots [][]byte, releaseKey ed25519.PrivateKey, r Release, slot io.ReadSeeker, now time.Time) error {
	if !r.valid() || len(roots) == 0 || len(roots) > maxRoots {
		return errParameters
	}
	root, err := parseRoot(roots[len(roots)-1])
	if err != nil {
		return err
	}
	if !root.Signed.Expires.After(now) {
		return ErrExpired
	}
	sum := sha256.New()
	size, err := io.Copy(sum, io.LimitReader(slot, MaxArchive+1))
	if err != nil {
		return err
	}
	if size < 1 || size > MaxArchive {
		return errors.New("slot archive has an invalid size")
	}
	if _, err = slot.Seek(0, io.SeekStart); err != nil {
		return err
	}
	custom, err := json.Marshal(r)
	if err != nil {
		return err
	}
	expires := now.UTC().Add(packageLifetime)
	target := metadata.TargetFile()
	target.Length = size
	target.Hashes = metadata.Hashes{"sha256": sum.Sum(nil)}
	target.Custom = (*json.RawMessage)(&custom)
	targets := metadata.Targets(expires)
	targets.Signed.Version = r.Version
	targets.Signed.Targets[memberSlot] = target
	targetData, err := signed(root, metadata.TARGETS, targets, releaseKey)
	if err != nil {
		return err
	}
	snapshot := metadata.Snapshot(expires)
	snapshot.Signed.Version = r.Version
	snapshot.Signed.Meta["targets.json"] = metadata.MetaFile(r.Version)
	snapshotData, err := signed(root, metadata.SNAPSHOT, snapshot, releaseKey)
	if err != nil {
		return err
	}
	timestamp := metadata.Timestamp(expires)
	timestamp.Signed.Version = r.Version
	timestamp.Signed.Meta["snapshot.json"] = metadata.MetaFile(r.Version)
	timestampData, err := signed(root, metadata.TIMESTAMP, timestamp, releaseKey)
	if err != nil {
		return err
	}
	chain, err := json.Marshal(roots)
	if err != nil || len(chain) > maxMetadata {
		return errParameters
	}
	t := tar.NewWriter(w)
	for _, m := range []struct {
		name string
		data []byte
	}{{memberRoots, chain}, {memberTimestamp, timestampData}, {memberSnapshot, snapshotData}, {memberTargets, targetData}} {
		if err = t.WriteHeader(memberHeader(m.name, int64(len(m.data)))); err != nil {
			return err
		}
		if _, err = t.Write(m.data); err != nil {
			return err
		}
	}
	if err = t.WriteHeader(memberHeader(memberSlot, size)); err != nil {
		return err
	}
	again := sha256.New()
	n, err := io.Copy(io.MultiWriter(t, again), io.LimitReader(slot, size))
	if err != nil {
		return err
	}
	if n != size || !bytes.Equal(again.Sum(nil), target.Hashes["sha256"]) {
		return errors.New("slot archive changed while signing")
	}
	return t.Close()
}

func memberHeader(name string, size int64) *tar.Header {
	return &tar.Header{Typeflag: tar.TypeReg, Name: name, Size: size, Mode: 0o600}
}

func signed[T metadata.Roles](root *metadata.Metadata[metadata.RootType], role string, value *metadata.Metadata[T], key ed25519.PrivateKey) ([]byte, error) {
	if err := sign(value, key); err != nil {
		return nil, err
	}
	if root.VerifyDelegate(role, value) != nil {
		return nil, errors.New("this is not the current release key")
	}
	return value.ToBytes(false)
}

// Package is a package whose metadata is verified. Its slot archive is not:
// Slot checks it while reading and reports damage only at its end.
type Package struct {
	Release Release
	// Root is the newest root of the package. It is to be kept, so that
	// packages of a replaced release key stay refused.
	Root []byte
	// Channel is set by OpenChannel.
	Channel string
	slot    *checkedReader
	tar     *tar.Reader
}

// Open verifies the metadata against the trusted root at the given time.
func Open(r io.Reader, trusted []byte, now time.Time) (*Package, error) {
	if _, err := parseRoot(trusted); err != nil {
		return nil, err
	}
	t := tar.NewReader(io.LimitReader(r, MaxPackage))
	members := map[string][]byte{}
	for _, name := range []string{memberRoots, memberTimestamp, memberSnapshot, memberTargets} {
		h, err := t.Next()
		if err != nil || h.Typeflag != tar.TypeReg || h.Name != name || h.Size < 1 || h.Size > maxMetadata {
			return nil, ErrPackage
		}
		if members[name], err = io.ReadAll(t); err != nil {
			return nil, ErrPackage
		}
	}
	var roots [][]byte
	if strictjson.Decode(members[memberRoots], &roots) != nil || len(roots) == 0 || len(roots) > maxRoots {
		return nil, ErrPackage
	}
	state, err := trustedmetadata.New(trusted)
	if err != nil {
		return nil, ErrNoTrust
	}
	state.RefTime = now.UTC()
	newest := trusted
	for _, data := range roots {
		if len(data) > maxRoot {
			return nil, ErrPackage
		}
		next, err := metadata.Root().FromBytes(data)
		if err != nil {
			return nil, ErrPackage
		}
		// Older roots are history; every newer one needs the signature of
		// its predecessor, so none can be skipped.
		if next.Signed.Version <= state.Root.Signed.Version {
			continue
		}
		if _, err = state.UpdateRoot(data); err != nil {
			return nil, ErrSignature
		}
		newest = data
	}
	if _, err = state.UpdateTimestamp(members[memberTimestamp]); err != nil {
		return nil, refusal(err)
	}
	if _, err = state.UpdateSnapshot(members[memberSnapshot], false); err != nil {
		return nil, refusal(err)
	}
	targets, err := state.UpdateTargets(members[memberTargets])
	if err != nil {
		return nil, refusal(err)
	}
	target := targets.Signed.Targets[memberSlot]
	if len(targets.Signed.Targets) != 1 || target == nil || target.Custom == nil || target.Length < 1 || target.Length > MaxArchive || len(target.Hashes) != 1 || len(target.Hashes["sha256"]) != sha256.Size {
		return nil, ErrPackage
	}
	p := &Package{Root: newest, tar: t}
	if strictjson.Decode(*target.Custom, &p.Release) != nil || !p.Release.valid() || p.Release.Version != targets.Signed.Version {
		return nil, ErrPackage
	}
	h, err := t.Next()
	if err != nil || h.Typeflag != tar.TypeReg || h.Name != memberSlot || h.Size != target.Length {
		return nil, ErrPackage
	}
	p.slot = &checkedReader{r: t, left: target.Length, sum: sha256.New(), want: hex.EncodeToString(target.Hashes["sha256"])}
	return p, nil
}

func refusal(err error) error {
	var expired *metadata.ErrExpiredMetadata
	if errors.As(err, &expired) {
		return ErrExpired
	}
	return fmt.Errorf("%w", ErrSignature)
}

// Slot reads the slot archive. The last read fails when the content is not the
// signed one.
func (p *Package) Slot() io.Reader { return p.slot }

// Finish reads what is left of the slot archive and requires the package to end
// behind it.
func (p *Package) Finish() error {
	if _, err := io.Copy(io.Discard, p.slot); err != nil {
		return ErrPackage
	}
	if _, err := p.tar.Next(); err != io.EOF {
		return ErrPackage
	}
	return nil
}

type checkedReader struct {
	r    io.Reader
	left int64
	sum  hash.Hash
	want string
	err  error
}

func (c *checkedReader) Read(p []byte) (int, error) {
	if c.err != nil {
		return 0, c.err
	}
	n, err := c.r.Read(p)
	c.sum.Write(p[:n])
	c.left -= int64(n)
	switch {
	case c.left == 0:
		if hex.EncodeToString(c.sum.Sum(nil)) != c.want {
			c.err = ErrPackage
			return 0, c.err
		}
		c.err = io.EOF
	case err != nil:
		c.err = ErrPackage
		return 0, c.err
	}
	return n, nil
}
