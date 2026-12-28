package slotimage

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"ur-backupos/internal/strictjson"

	"golang.org/x/sys/unix"
)

// A small archive leaves out contents that the running slot already has. Behind
// the complete manifest it names the file below usr/ that holds each of them.
// The manifest still decides alone: a borrowed content has to match its digest
// like any other.
const (
	reuseName   = "reuse.json"
	reusePrefix = "usr/"
	maxReuse    = 32 << 20
)

// ErrBase: the running slot lacks a content that the small archive leaves out.
var ErrBase = errors.New("the running system does not have the files this update builds on")

// Delta writes the small form of the complete archive full for systems that run
// the slot of the complete archive base. Contents below etc/ are always sent.
// It returns the digest of the base manifest.
func Delta(ctx context.Context, full, base io.Reader, w io.Writer) (string, error) {
	z, err := gzip.NewReader(contextReader{ctx, base})
	if err != nil {
		return "", errors.New("base archive is unreadable")
	}
	baseData, err := readManifest(tar.NewReader(z))
	if err != nil {
		return "", err
	}
	old, err := Decode(baseData)
	if err != nil {
		return "", err
	}
	if z, err = gzip.NewReader(contextReader{ctx, full}); err != nil {
		return "", errors.New("slot archive is unreadable")
	}
	in := tar.NewReader(z)
	data, err := readManifest(in)
	if err != nil {
		return "", err
	}
	m, err := Decode(data)
	if err != nil {
		return "", err
	}
	reuse := reusable(m, old)
	names, err := json.Marshal(reuse)
	if err != nil || len(names) > maxReuse {
		return "", errors.New("too many files to reuse")
	}
	out, _ := gzip.NewWriterLevel(w, gzip.BestCompression)
	t := tar.NewWriter(out)
	for _, member := range []struct {
		name string
		data []byte
	}{{manifestName, data}, {reuseName, names}} {
		if err = t.WriteHeader(header(member.name, int64(len(member.data)))); err != nil {
			return "", err
		}
		if _, err = t.Write(member.data); err != nil {
			return "", err
		}
	}
	for _, e := range contents(m) {
		h, err := in.Next()
		if err != nil || h.Typeflag != tar.TypeReg || h.Name != contentPrefix+e.SHA256 || h.Size != e.Size {
			return "", errors.New("slot archive does not match its manifest")
		}
		if reuse[e.SHA256] != "" {
			continue
		}
		if err = t.WriteHeader(header(h.Name, h.Size)); err != nil {
			return "", err
		}
		if _, err = io.Copy(t, in); err != nil {
			return "", err
		}
	}
	return Digest(baseData), errors.Join(t.Close(), out.Close())
}

func reusable(m, old Manifest) map[string]string {
	have := map[string]string{}
	for _, e := range old.Entries {
		if e.Kind == kindFile && strings.HasPrefix(e.Path, reusePrefix) && have[e.SHA256] == "" {
			have[e.SHA256] = e.Path
		}
	}
	out := map[string]string{}
	for _, e := range m.Entries {
		if e.Kind == kindFile && have[e.SHA256] != "" {
			out[e.SHA256] = have[e.SHA256]
		}
	}
	for _, e := range m.Entries {
		if strings.HasPrefix(e.Path, "etc/") {
			delete(out, e.SHA256)
		}
	}
	return out
}

func readReuse(t *tar.Reader, h *tar.Header, m Manifest) (map[string]string, error) {
	bad := errors.New("slot archive names no usable base files")
	if h.Typeflag != tar.TypeReg || h.Size > maxReuse {
		return nil, bad
	}
	data, err := io.ReadAll(t)
	if err != nil {
		return nil, err
	}
	var reuse map[string]string
	if strictjson.Decode(data, &reuse) != nil {
		return nil, bad
	}
	known := 0
	for _, e := range contents(m) {
		if name, ok := reuse[e.SHA256]; ok {
			if !strings.HasPrefix(name, reusePrefix) || !validPath(name) {
				return nil, bad
			}
			known++
		}
	}
	if known != len(reuse) {
		return nil, bad
	}
	return reuse, nil
}

// CheckBase reads the start of the archive r and every file of the running slot
// below base that it leaves out. It writes nothing, so a system that was
// changed is found before the other slot is given up.
func CheckBase(ctx context.Context, r io.Reader, base, digest string) error {
	z, err := gzip.NewReader(contextReader{ctx, r})
	if err != nil {
		return errors.New("slot archive is unreadable")
	}
	t := tar.NewReader(z)
	m, _, err := trusted(t, digest)
	if err != nil {
		return err
	}
	h, err := t.Next()
	if err != nil || h.Name != reuseName {
		return errors.New("slot archive names no base files")
	}
	reuse, err := readReuse(t, h, m)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer root.Close()
	s := scanner{ctx: ctx, root: root}
	for _, e := range contents(m) {
		name, ok := reuse[e.SHA256]
		if !ok {
			continue
		}
		size, sum, err := s.content(name)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || size != e.Size || sum != e.SHA256 {
			return fmt.Errorf("%w: %q", ErrBase, name)
		}
	}
	return nil
}

func openBase(root *os.Root, name string) (*os.File, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("%w: %q", ErrBase, name)
	}
	return f, nil
}
