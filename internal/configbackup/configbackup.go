// Package configbackup writes and reads the one file that rebuilds an
// appliance around its existing data disks
// (docs/architecture/2026-12-27-config-backup.md). The file is a tar,
// compressed and encrypted with age to the recovery key on paper. It holds
// every key of the appliance and is worthless without that paper.
package configbackup

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"filippo.io/age"

	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/strictjson"
)

const (
	Format = 1
	// Directory belongs to the server; the root helper writes the file there.
	Directory = "/srv/ubos/config"
	// Spool takes the requests: SELinux lets systemd watch files there.
	Spool        = "/var/lib/urbackupos-config"
	RequestFile  = "request.json"
	StatusFile   = "status.json"
	PackageFile  = "backup.age"
	SnapshotName = "state"

	manifestName = "manifest.json"
	maxManifest  = 4 << 20
	maxFiles     = 20000
	maxFile      = 256 << 20
	// The rescue bundle grows by about 4 MiB per disk, 16 MiB for a disk set
	// up before December 2026. The limits fit the largest pool.
	maxBundle     = 5 << 30
	maxTotal      = maxBundle + 1<<30
	launcherStart = "urbackupos-source-exec-"
)

// Request asks the helper for a new file. The snapshot of the state database
// already lies in Directory/state.
type Request struct {
	Actor string    `json:"actor"`
	At    time.Time `json:"at"`
}

// Status is the answer of the helper.
type Status struct {
	State  string    `json:"state"` // working | done | failed
	Actor  string    `json:"actor,omitempty"`
	Asked  time.Time `json:"asked"` // At of the request
	At     time.Time `json:"at"`
	Size   int64     `json:"size,omitempty"`
	SHA256 string    `json:"sha256,omitempty"`
	Reason string    `json:"reason,omitempty"` // space | content | recipient | request
}

const (
	Working = "working"
	Done    = "done"
	Failed  = "failed"
)

// Info says where and when a file was made.
type Info struct {
	Created time.Time `json:"created"`
	Version string    `json:"version"`
	Name    string    `json:"name"`
	// Copy: made without anyone asking, so the rescue bundle is not in it.
	Copy bool `json:"copy,omitempty"`
}

type Manifest struct {
	Format int  `json:"format"`
	Info   Info `json:"info"`
	// Pool tells whether the device had a pool; then its rescue bundle is in,
	// except in a copy.
	Pool  bool   `json:"pool"`
	Files []File `json:"files"`
}

type File struct {
	Path   string `json:"path"`
	Mode   uint32 `json:"mode"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

var (
	bundleName  = regexp.MustCompile(`^ubos-pool-bundle-[0-9]{8}-[0-9]{6}\.age$`)
	keyName     = regexp.MustCompile(`^ubos-s[0-9]{1,4}\.key$`)
	digestName  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	errContent  = errors.New("configuration backup is damaged or foreign")
	ErrIdentity = errors.New("recovery key does not open this file")
)

// Allowed names what a file may contain. Creating and reading use the same
// rule, so nothing else can ever be put back.
func Allowed(name string) bool {
	if !fs.ValidPath(name) || name == "." || len(name) > 1024 || strings.ContainsAny(name, "\\\x00\n") {
		return false
	}
	p := strings.Split(name, "/")
	switch p[0] {
	case "rustfs-ca.pem":
		return len(p) == 1
	case "state":
		return name == "state/state.db"
	case "system":
		return len(p) == 2 && strings.HasSuffix(p[1], ".json")
	case "keys":
		return len(p) == 2 && keyName.MatchString(p[1])
	case "rescue":
		return len(p) == 2 && (p[1] == "recipient.txt" || bundleName.MatchString(p[1]))
	case "pool", "rustfs":
		return len(p) >= 2
	case "server":
		if len(p) < 2 {
			return false
		}
		switch p[1] {
		case "state":
			return false
		case "notify":
			// What was reported already is of no use on another device.
			return name == "server/notify/settings.json"
		case "update-source":
			return name == "server/update-source/settings.json"
		case "plans":
			return len(p) >= 5 && identifiers.Valid(p[2]) && (p[3] == "plan" || p[3] == "registry")
		case "plan-runtime":
			return len(p) == 4 && p[2] == "tools" && strings.HasPrefix(p[3], launcherStart) && digestName.MatchString(strings.TrimPrefix(p[3], launcherStart))
		}
		return true
	}
	return false
}

func sizeLimit(name string) int64 {
	if strings.HasPrefix(name, "rescue/ubos-") {
		return maxBundle
	}
	return maxFile
}

// Create writes the file. root is /srv/ubos, snapshot the directory with the
// finished copy of the state database.
func Create(w io.Writer, recipient, root, snapshot string, info Info) (Manifest, error) {
	to, err := age.ParseX25519Recipient(recipient)
	if err != nil {
		return Manifest{}, errors.New("recipient is no recovery key")
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return Manifest{}, errors.New("service directory unavailable")
	}
	defer r.Close()
	snap, err := os.OpenRoot(snapshot)
	if err != nil {
		return Manifest{}, errors.New("state snapshot unavailable")
	}
	defer snap.Close()
	names, err := collect(r)
	if err != nil {
		return Manifest{}, err
	}
	if info.Copy {
		names = slices.DeleteFunc(names, func(name string) bool { return strings.HasPrefix(name, "rescue/ubos-") })
	}
	enc, err := age.Encrypt(w, to)
	if err != nil {
		return Manifest{}, err
	}
	// The rescue bundle does not compress, everything else is small.
	zip, _ := gzip.NewWriterLevel(enc, gzip.BestSpeed)
	tw := tar.NewWriter(zip)
	m := Manifest{Format: Format, Info: info, Pool: slices.Contains(names, "pool/pool.json")}
	var total int64
	add := func(from *os.Root, source, name string) error {
		f, err := addFile(tw, from, source, name)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if total += f.Size; total > maxTotal {
			return errors.New("configuration is too large")
		}
		m.Files = append(m.Files, f)
		return nil
	}
	if err = add(snap, "state.db", "state/state.db"); err != nil {
		return Manifest{}, err
	}
	for _, name := range names {
		if err = add(r, name, name); err != nil {
			return Manifest{}, err
		}
	}
	if err = m.check(); err != nil {
		return Manifest{}, err
	}
	raw, err := json.Marshal(m)
	if err != nil || len(raw) > maxManifest {
		return Manifest{}, errors.New("configuration is too large")
	}
	if err = tw.WriteHeader(header(manifestName, int64(len(raw)))); err == nil {
		_, err = tw.Write(raw)
	}
	return m, errors.Join(err, tw.Close(), zip.Close(), enc.Close())
}

func header(name string, size int64) *tar.Header {
	return &tar.Header{Name: name, Mode: 0o600, Size: size, Typeflag: tar.TypeReg, Format: tar.FormatPAX}
}

func addFile(tw *tar.Writer, r *os.Root, source, name string) (File, error) {
	before, err := r.Lstat(source)
	if err != nil {
		return File{}, errors.New("missing")
	}
	if !before.Mode().IsRegular() || before.Size() > sizeLimit(name) {
		return File{}, errors.New("no usable file")
	}
	f, err := r.Open(source)
	if err != nil {
		return File{}, errors.New("unreadable")
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(before, opened) {
		return File{}, errors.New("changed while reading")
	}
	if err = tw.WriteHeader(header(name, opened.Size())); err != nil {
		return File{}, err
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(tw, sum), io.LimitReader(f, opened.Size()))
	if err != nil {
		return File{}, err
	}
	after, err := f.Stat()
	if err != nil || n != opened.Size() || after.Size() != n || !after.ModTime().Equal(opened.ModTime()) {
		return File{}, errors.New("changed while reading")
	}
	return File{Path: name, Mode: uint32(opened.Mode().Perm()), Size: n, SHA256: hex.EncodeToString(sum.Sum(nil))}, nil
}

// collect lists what belongs in the file, sorted. A link or special file in a
// kept place is an error: leaving it out would make a file that cannot rebuild
// the appliance.
func collect(r *os.Root) ([]string, error) {
	var names []string
	launchers := map[string]bool{}
	err := fs.WalkDir(r.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name != "." && !wanted(name) {
				return fs.SkipDir
			}
			return nil
		}
		if !Allowed(name) || strings.HasPrefix(name, "state/") {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s: no regular file", name)
		}
		if p := strings.Split(name, "/"); len(p) == 5 && p[1] == "plans" && p[3] == "plan" && p[4] == "plan.json" {
			digest, err := launcherOf(r, name)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			launchers["server/plan-runtime/tools/"+launcherStart+digest] = true
		}
		if names = append(names, name); len(names) > maxFiles {
			return errors.New("too many files")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Only the newest rescue bundle counts, and only launchers a plan names.
	newest := ""
	for _, name := range names {
		if bundleName.MatchString(path.Base(name)) && strings.HasPrefix(name, "rescue/") {
			newest = max(newest, name)
		}
	}
	names = slices.DeleteFunc(names, func(name string) bool {
		if strings.HasPrefix(name, "rescue/ubos-") {
			return name != newest
		}
		return strings.HasPrefix(name, "server/plan-runtime/") && !launchers[name]
	})
	for name := range launchers {
		if !slices.Contains(names, name) {
			return nil, errors.New("plan without its launcher")
		}
	}
	slices.Sort(names)
	return names, nil
}

// wanted tells whether a directory can hold something that is kept.
func wanted(name string) bool {
	p := strings.Split(name, "/")
	switch p[0] {
	case "system", "keys", "rescue":
		return len(p) == 1
	case "pool", "rustfs":
		return true
	case "server":
		if len(p) == 1 {
			return true
		}
		switch p[1] {
		case "state":
			return false
		case "plans":
			return len(p) == 2 || identifiers.Valid(p[2]) && (len(p) == 3 || p[3] == "plan" || p[3] == "registry")
		case "plan-runtime":
			return len(p) == 2 || len(p) == 3 && p[2] == "tools"
		}
		return true
	}
	return false
}

func launcherOf(r *os.Root, name string) (string, error) {
	f, err := r.Open(name)
	if err != nil {
		return "", errors.New("unreadable")
	}
	defer f.Close()
	var plan struct {
		Launcher string `json:"launcher_sha256"`
	}
	if json.NewDecoder(io.LimitReader(f, 64<<10)).Decode(&plan) != nil || !digestName.MatchString(plan.Launcher) {
		return "", errors.New("damaged plan")
	}
	return plan.Launcher, nil
}

// check holds the rules between the files. They hold for a new file as for
// one that comes back.
func (m Manifest) check() error {
	have := map[string]bool{}
	keys, bundles := 0, 0
	for _, f := range m.Files {
		if !Allowed(f.Path) || have[f.Path] || f.Size < 0 || f.Size > sizeLimit(f.Path) || f.Mode&^0o777 != 0 || !digestName.MatchString(f.SHA256) {
			return errContent
		}
		have[f.Path] = true
		switch {
		case strings.HasPrefix(f.Path, "keys/"):
			keys++
		case strings.HasPrefix(f.Path, "rescue/ubos-"):
			bundles++
		case strings.HasPrefix(f.Path, "server/plan-runtime/") && !strings.HasSuffix(f.Path, "-"+f.SHA256):
			return errors.New("launcher does not match its name")
		}
	}
	for _, name := range []string{"state/state.db", "server/server.json", "server/vault-key/identity.txt", "rescue/recipient.txt"} {
		if !have[name] {
			return fmt.Errorf("%s: missing", name)
		}
	}
	if m.Format != Format || m.Pool != have["pool/pool.json"] {
		return errContent
	}
	// Without all of these the disks stay closed on a new device.
	want := 1
	if m.Info.Copy {
		want = 0
	}
	if m.Pool && (keys == 0 || bundles != want || !have["rustfs/credentials.env"] || !have["rustfs-ca.pem"]) {
		return errors.New("pool without its keys or rescue bundle")
	}
	return nil
}

// Extract reads a file into the new directory dest. It returns only after the
// whole content agrees with the manifest; on any error dest is removed.
func Extract(source io.Reader, identity, dest string) (m Manifest, err error) {
	id, err := age.ParseX25519Identity(strings.TrimSpace(identity))
	if err != nil {
		return m, ErrIdentity
	}
	plain, err := age.Decrypt(source, id)
	var other *age.NoIdentityMatchError
	if errors.As(err, &other) {
		return m, ErrIdentity
	}
	if err != nil {
		return m, errContent
	}
	zip, err := gzip.NewReader(plain)
	if err != nil {
		return m, errContent
	}
	zip.Multistream(false)
	if err = os.Mkdir(dest, 0o700); err != nil {
		return m, errors.New("destination exists or cannot be created")
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dest)
		}
	}()
	r, err := os.OpenRoot(dest)
	if err != nil {
		return m, err
	}
	defer r.Close()
	tr := tar.NewReader(zip)
	got := map[string]File{}
	var raw []byte
	var total int64
	for {
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil || raw != nil || h.Typeflag != tar.TypeReg || h.Size < 0 || len(got) > maxFiles {
			return m, errContent
		}
		if h.Name == manifestName {
			if h.Size > maxManifest {
				return m, errContent
			}
			if raw, e = io.ReadAll(tr); e != nil {
				return m, errContent
			}
			continue
		}
		if total += h.Size; !Allowed(h.Name) || got[h.Name].Path != "" || h.Size > sizeLimit(h.Name) || total > maxTotal {
			return m, errContent
		}
		f, e := extractFile(r, tr, h)
		if e != nil {
			return m, e
		}
		got[h.Name] = f
	}
	// Reading to the end lets age confirm the last block.
	if n, e := io.Copy(io.Discard, zip); e != nil || n != 0 {
		return m, errContent
	}
	if n, e := io.Copy(io.Discard, plain); e != nil || n != 0 {
		return m, errContent
	}
	if raw == nil || strictjson.Decode(raw, &m) != nil || len(m.Files) != len(got) {
		return m, errContent
	}
	if err = m.check(); err != nil {
		return m, err
	}
	for _, f := range m.Files {
		if have := got[f.Path]; have.Size != f.Size || have.SHA256 != f.SHA256 {
			return m, errContent
		}
		if err = r.Chmod(filepath.FromSlash(f.Path), fs.FileMode(f.Mode)); err != nil {
			return m, errors.New("file rights not set")
		}
	}
	return m, nil
}

func extractFile(r *os.Root, from io.Reader, h *tar.Header) (File, error) {
	name := filepath.FromSlash(h.Name)
	if r.MkdirAll(filepath.Dir(name), 0o700) != nil {
		return File{}, errContent
	}
	f, err := r.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return File{}, errContent
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, sum), from)
	err = errors.Join(err, f.Sync(), f.Close())
	if err != nil {
		return File{}, fmt.Errorf("%s: not written", h.Name)
	}
	if n != h.Size {
		return File{}, errContent
	}
	return File{Path: h.Name, Size: n, SHA256: hex.EncodeToString(sum.Sum(nil))}, nil
}
