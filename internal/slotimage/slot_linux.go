package slotimage

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strconv"

	"golang.org/x/sys/unix"
)

const (
	labelXattr      = "security.selinux"
	capabilityXattr = "security.capability"
)

// Scan describes the slot below directory. The directory must be a file system
// of its own without anything mounted inside.
func Scan(ctx context.Context, directory string) (Manifest, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return Manifest{}, err
	}
	defer root.Close()
	s := scanner{ctx: ctx, root: root}
	if err = s.walk("."); err != nil {
		return Manifest{}, err
	}
	return Manifest{Format: 1, Entries: s.entries}, nil
}

type scanner struct {
	ctx     context.Context
	root    *os.Root
	device  uint64
	entries []Entry
	// own collects the slot's own files instead of failing on them.
	own []string
}

func (s *scanner) walk(name string) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if slices.Contains(SlotFiles(), name) {
		s.own = append(s.own, name)
		return nil
	}
	if len(s.entries) >= maxEntries {
		return errors.New("slot has too many entries")
	}
	info, err := s.root.Lstat(name)
	if err != nil {
		return err
	}
	var st unix.Stat_t
	parent, err := s.root.Open(path.Dir(name))
	if err != nil {
		return err
	}
	defer parent.Close()
	if err = unix.Fstatat(int(parent.Fd()), path.Base(name), &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if name == "." {
		s.device = uint64(st.Dev)
	} else if uint64(st.Dev) != s.device {
		return fmt.Errorf("another file system is mounted at %q", name)
	}
	e := Entry{Path: name, Mode: st.Mode & 0o7777, UID: st.Uid, GID: st.Gid, Modified: max(st.Mtim.Sec, 0)}
	at := procPath(parent, path.Base(name))
	label, err := xattr(at, labelXattr)
	if err != nil {
		return err
	}
	for len(label) > 0 && label[len(label)-1] == 0 {
		label = label[:len(label)-1]
	}
	e.Label = string(label)
	switch {
	case info.Mode().IsDir():
		e.Kind = kindDirectory
	case info.Mode()&os.ModeSymlink != 0:
		e.Kind = kindLink
		if e.Target, err = s.root.Readlink(name); err != nil {
			return err
		}
	case info.Mode().IsRegular():
		e.Kind = kindFile
		if e.Capability, err = xattr(at, capabilityXattr); err != nil {
			return err
		}
		if e.Size, e.SHA256, err = s.content(name); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%q is neither file, directory nor link", name)
	}
	s.entries = append(s.entries, e)
	if e.Kind != kindDirectory {
		return nil
	}
	dir, err := s.root.Open(name)
	if err != nil {
		return err
	}
	names, err := dir.Readdirnames(-1)
	dir.Close()
	if err != nil {
		return err
	}
	slices.Sort(names)
	for _, child := range names {
		if err = s.walk(path.Join(name, child)); err != nil {
			return err
		}
	}
	return nil
}

func (s *scanner) content(name string) (int64, string, error) {
	f, err := s.root.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	sum := sha256.New()
	n, err := io.Copy(sum, io.LimitReader(contextReader{s.ctx, f}, maxFile+1))
	if err != nil {
		return 0, "", err
	}
	if n > maxFile {
		return 0, "", fmt.Errorf("%q is too large", name)
	}
	return n, hex.EncodeToString(sum.Sum(nil)), nil
}

// Pack writes the archive of the slot below directory and returns the digest
// of its manifest and the sum of its file sizes. The slot must not change meanwhile; a changed file is an error.
func Pack(ctx context.Context, directory string, w io.Writer) (string, int64, error) {
	m, err := Scan(ctx, directory)
	if err != nil {
		return "", 0, err
	}
	data, err := m.encode()
	if err != nil {
		return "", 0, err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return "", 0, err
	}
	defer root.Close()
	z, _ := gzip.NewWriterLevel(w, gzip.BestCompression)
	t := tar.NewWriter(z)
	if err = t.WriteHeader(header(manifestName, int64(len(data)))); err != nil {
		return "", 0, err
	}
	if _, err = t.Write(data); err != nil {
		return "", 0, err
	}
	for _, e := range contents(m) {
		if err = packContent(ctx, root, t, e); err != nil {
			return "", 0, err
		}
	}
	if err = errors.Join(t.Close(), z.Close()); err != nil {
		return "", 0, err
	}
	return Digest(data), m.Size(), nil
}

func packContent(ctx context.Context, root *os.Root, t *tar.Writer, e Entry) error {
	f, err := root.OpenFile(e.Path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = t.WriteHeader(header(contentPrefix+e.SHA256, e.Size)); err != nil {
		return err
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(t, sum), io.LimitReader(contextReader{ctx, f}, e.Size))
	if err != nil {
		return err
	}
	if n != e.Size || hex.EncodeToString(sum.Sum(nil)) != e.SHA256 {
		return fmt.Errorf("%q changed while packing", e.Path)
	}
	return nil
}

func header(name string, size int64) *tar.Header {
	return &tar.Header{Typeflag: tar.TypeReg, Name: name, Size: size, Mode: 0o600, Format: tar.FormatPAX}
}

// contents returns the first entry of every distinct content in entry order.
func contents(m Manifest) (out []Entry) {
	seen := make(map[string]bool)
	for _, e := range m.Entries {
		if e.Kind == kindFile && !seen[e.SHA256] {
			seen[e.SHA256] = true
			out = append(out, e)
		}
	}
	return out
}

// Unpack writes the archive into the empty directory. digest is the trusted
// digest of the manifest; limit bounds the sum of all file sizes. It returns the
// manifest bytes for a later Verify. After an error the directory is unusable
// and must be cleared by its owner.
//
// A small archive takes what it leaves out from the running slot below base;
// with an empty base only a complete archive is accepted.
func Unpack(ctx context.Context, r io.Reader, directory, base, digest string, limit int64) ([]byte, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	names, err := dir.Readdirnames(1)
	dir.Close()
	if len(names) != 0 || (err != nil && err != io.EOF) {
		return nil, errors.New("slot is not empty")
	}
	z, err := gzip.NewReader(contextReader{ctx, r})
	if err != nil {
		return nil, errors.New("slot archive is unreadable")
	}
	t := tar.NewReader(z)
	m, data, err := trusted(t, digest)
	if err != nil {
		return nil, err
	}
	if m.Size() > limit {
		return nil, errors.New("release does not fit into the slot")
	}
	var old *os.Root
	if base != "" {
		if old, err = os.OpenRoot(base); err != nil {
			return nil, err
		}
		defer old.Close()
	}
	if err = populate(ctx, root, old, t, m); err != nil {
		return nil, err
	}
	if n, err := io.Copy(io.Discard, io.LimitReader(z, 1<<20)); err != nil || n == 1<<20 {
		return nil, errors.New("slot archive has trailing data")
	}
	return data, nil
}

// trusted returns the manifest at the start of an archive if it is the one with
// this digest.
func trusted(t *tar.Reader, digest string) (Manifest, []byte, error) {
	data, err := readManifest(t)
	if err != nil {
		return Manifest{}, nil, err
	}
	if Digest(data) != digest {
		return Manifest{}, nil, errors.New("slot manifest differs from the release")
	}
	m, err := Decode(data)
	return m, data, err
}

func readManifest(t *tar.Reader) ([]byte, error) {
	h, err := t.Next()
	if err != nil || h.Typeflag != tar.TypeReg || h.Name != manifestName || h.Size < 1 || h.Size > maxManifest {
		return nil, errors.New("slot archive has no manifest")
	}
	return io.ReadAll(t)
}

func populate(ctx context.Context, root, base *os.Root, t *tar.Reader, m Manifest) error {
	users := make(map[string][]Entry)
	for _, e := range m.Entries {
		switch e.Kind {
		case kindDirectory:
			if e.Path != "." {
				if err := root.Mkdir(e.Path, 0o700); err != nil {
					return err
				}
			}
		case kindFile:
			users[e.SHA256] = append(users[e.SHA256], e)
		}
	}
	h, err := t.Next()
	var reuse map[string]string
	if base != nil {
		if err != nil || h.Name != reuseName {
			return errors.New("slot archive names no base files")
		}
		if reuse, err = readReuse(t, h, m); err != nil {
			return err
		}
		h, err = t.Next()
	}
	for _, first := range contents(m) {
		borrowed, small := reuse[first.SHA256]
		if !small && (err != nil || h.Typeflag != tar.TypeReg || h.Name != contentPrefix+first.SHA256 || h.Size != first.Size) {
			return errors.New("slot archive does not match its manifest")
		}
		for i, e := range users[first.SHA256] {
			var source io.Reader = t
			var copied *os.File
			var err error
			if i == 0 && small {
				if copied, err = openBase(base, borrowed); err != nil {
					return err
				}
				source = copied
			} else if i > 0 {
				if copied, err = root.OpenFile(first.Path, os.O_RDONLY|unix.O_NOFOLLOW, 0); err != nil {
					return err
				}
				source = copied
			}
			err = writeFile(ctx, root, source, e)
			if copied != nil {
				copied.Close()
			}
			if i == 0 && small && errors.Is(err, errContent) {
				return fmt.Errorf("%w: %q", ErrBase, borrowed)
			}
			if err != nil {
				return err
			}
		}
		if !small {
			h, err = t.Next()
		}
	}
	// Nothing may follow, neither in the tar nor behind it.
	if err != io.EOF {
		return errors.New("slot archive has extra entries")
	}
	for _, e := range m.Entries {
		if e.Kind != kindLink {
			continue
		}
		if err := root.Symlink(e.Target, e.Path); err != nil {
			return err
		}
	}
	// Owner, label and mode last and children first, so that no directory
	// becomes read-only or gets a new time before its content is complete.
	for _, e := range slices.Backward(m.Entries) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := attributes(root, e); err != nil {
			return fmt.Errorf("attributes of %q: %w", e.Path, err)
		}
	}
	return nil
}

var errContent = errors.New("slot archive is damaged")

func writeFile(ctx context.Context, root *os.Root, r io.Reader, e Entry) error {
	f, err := root.OpenFile(e.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, sum), io.LimitReader(contextReader{ctx, r}, e.Size))
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if n != e.Size || hex.EncodeToString(sum.Sum(nil)) != e.SHA256 {
		return errContent
	}
	return nil
}

func attributes(root *os.Root, e Entry) error {
	parent, err := root.Open(path.Dir(e.Path))
	if err != nil {
		return err
	}
	defer parent.Close()
	base := path.Base(e.Path)
	// Changing the owner clears capabilities and set-id bits: owner first.
	if err = unix.Fchownat(int(parent.Fd()), base, int(e.UID), int(e.GID), unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	at := procPath(parent, base)
	if e.Label != "" {
		if err = unix.Lsetxattr(at, labelXattr, append([]byte(e.Label), 0), 0); err != nil {
			return err
		}
	}
	if e.Kind != kindLink {
		if err = unix.Fchmodat(int(parent.Fd()), base, e.Mode, 0); err != nil {
			return err
		}
	}
	if len(e.Capability) > 0 {
		if err = unix.Lsetxattr(at, capabilityXattr, e.Capability, 0); err != nil {
			return err
		}
	}
	when := []unix.Timespec{{Sec: e.Modified}, {Sec: e.Modified}}
	return unix.UtimesNanoAt(int(parent.Fd()), base, when, unix.AT_SYMLINK_NOFOLLOW)
}

// Verify reads the whole slot and compares it with the manifest. Only the
// slot's own files may exist besides, and all of them must. Times are not
// compared: writing the own files changes their directory.
func Verify(ctx context.Context, directory string, manifest []byte) error {
	want, err := Decode(manifest)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	s := scanner{ctx: ctx, root: root}
	if err = s.walk("."); err != nil {
		return err
	}
	slices.Sort(s.own)
	if !slices.Equal(s.own, SlotFiles()) {
		return errors.New("slot lacks its own files")
	}
	for _, name := range s.own {
		info, err := root.Lstat(name)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("%q is not a regular file", name)
		}
	}
	for i := range max(len(want.Entries), len(s.entries)) {
		if i >= len(want.Entries) {
			return fmt.Errorf("%q does not belong to the release", s.entries[i].Path)
		}
		if i >= len(s.entries) {
			return fmt.Errorf("%q is missing", want.Entries[i].Path)
		}
		a, b := want.Entries[i], s.entries[i]
		a.Modified, b.Modified = 0, 0
		if !equal(a, b) {
			return fmt.Errorf("slot differs from the release at %q", a.Path)
		}
	}
	return nil
}

func equal(a, b Entry) bool {
	if !slices.Equal(a.Capability, b.Capability) {
		return false
	}
	a.Capability, b.Capability = nil, nil
	return a.Path == b.Path && a.Kind == b.Kind && a.Mode == b.Mode && a.UID == b.UID && a.GID == b.GID &&
		a.Size == b.Size && a.SHA256 == b.SHA256 && a.Target == b.Target && a.Label == b.Label
}

// procPath names an entry below an open directory without resolving its path
// again. The last component is never followed by the l-calls used here.
func procPath(parent *os.File, base string) string {
	return "/proc/self/fd/" + strconv.Itoa(int(parent.Fd())) + "/" + base
}

func xattr(at, name string) ([]byte, error) {
	value := make([]byte, maxXattr)
	n, err := unix.Lgetxattr(at, name, value)
	if errors.Is(err, unix.ENODATA) || errors.Is(err, unix.ENOTSUP) {
		return nil, nil
	}
	if err != nil || n == 0 {
		return nil, err
	}
	return value[:n], nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
