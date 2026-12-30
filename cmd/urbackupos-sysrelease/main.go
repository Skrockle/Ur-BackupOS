// urbackupos-sysrelease is the offline tool for appliance updates. It packs a
// built system slot, signs packages and manages the two signing keys. It never
// runs on the appliance.
package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/buildinfo"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
	"ur-backupos/internal/sysupdate"

	"filippo.io/age"
	"golang.org/x/term"
)

const usage = `usage:
  urbackupos-sysrelease init --out DIR
  urbackupos-sysrelease replace-release-key --keys DIR --out DIR
  urbackupos-sysrelease pack --slot DIR --out DIR
  urbackupos-sysrelease delta --root FILE [--dev-root FILE] --package FILE --release DIR --out DIR
  urbackupos-sysrelease sign [--dev] --keys DIR --release DIR --out FILE
  urbackupos-sysrelease verify [--dev] --root FILE --package FILE [--out DIR [--part-bytes N]]
  urbackupos-sysrelease number --release FILE --build N --out FILE
delta turns the packed slot in --release into a small one for systems that run
the version in --package. Passphrases are asked for; --passphrase-file reads one passphrase for both keys.
sign and verify take stable versions, with --dev only development builds; each
channel has its own keys. number turns the next stable version in FILE into its
development build N.
verify checks a package like an appliance that trusts FILE; with --out it then
writes the parts of a release and their list.`

const (
	rootsFile      = "roots.json"
	rootKeyFile    = "root-key.age"
	releaseKeyFile = "release-key.age"
	archiveFile    = "slot.tar.gz"
	releaseFile    = "release.json"
)

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "sysrelease:", err)
		os.Exit(1)
	}
}

type options struct {
	out, keys, slot, release, passphrase, root, devRoot, pkg string
	part                                                     int64
	build                                                    int
	dev                                                      bool
}

func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	var o options
	flags := flag.NewFlagSet("sysrelease", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&o.out, "out", "", "")
	flags.StringVar(&o.keys, "keys", "", "")
	flags.StringVar(&o.slot, "slot", "", "")
	flags.StringVar(&o.release, "release", "", "")
	flags.StringVar(&o.passphrase, "passphrase-file", "", "")
	flags.StringVar(&o.root, "root", "", "")
	flags.StringVar(&o.devRoot, "dev-root", "", "")
	flags.StringVar(&o.pkg, "package", "", "")
	flags.Int64Var(&o.part, "part-bytes", sysupdate.PartBytes, "")
	flags.IntVar(&o.build, "build", 0, "")
	flags.BoolVar(&o.dev, "dev", false, "")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 || (o.out == "" && args[0] != "verify") || o.part < 1 || o.part > sysupdate.PartBytes {
		return errors.New(usage)
	}
	switch args[0] {
	case "init":
		trust, err := sysupdate.NewTrust(time.Now())
		if err != nil {
			return err
		}
		if err = o.writeKeys(trust, nil); err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, "Keys created. Keep "+rootKeyFile+" offline, twice and in two places.")
		return err
	case "replace-release-key":
		roots, err := readRoots(o.keys)
		if err != nil {
			return err
		}
		key, err := o.readKey(rootKeyFile, "root key")
		if err != nil {
			return err
		}
		trust, err := sysupdate.ReplaceReleaseKey(roots[len(roots)-1], key, time.Now())
		if err != nil {
			return err
		}
		if err = o.writeKeys(trust, roots); err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, "New release key created; the next package replaces the old one on every system.")
		return err
	case "pack":
		return o.pack(ctx, out)
	case "delta":
		return o.delta(ctx, out)
	case "sign":
		return o.sign(out)
	case "verify":
		return o.verify(out)
	case "number":
		return o.number(out)
	}
	return errors.New(usage)
}

func (o options) pack(ctx context.Context, out io.Writer) error {
	system, err := sysupdate.ReadSystem(filepath.Join(o.slot, "usr/share/urbackupos"))
	if err != nil {
		return err
	}
	// The state schema comes from this program, so it must be the same source.
	if build := buildinfo.Current("urbackupos-sysrelease"); build.Modified || build.Commit != system.Commit {
		return errors.New("this tool was built from another source than the slot")
	}
	// A lab image with an SSH key must never become an update for anyone else.
	if _, err = os.Lstat(filepath.Join(o.slot, "root/.ssh/authorized_keys")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("slot contains a lab access key")
	}
	if err = os.Mkdir(o.out, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(o.out, archiveFile), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	digest, size, err := packSlot(ctx, o.slot, f)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	r, err := system.Release(state.SchemaVersion, digest, size)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err = writeNew(filepath.Join(o.out, releaseFile), append(data, '\n'), 0o644); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Packed %s (%d), %d MiB unpacked.\n", r.Name, r.Version, size>>20)
	return err
}

// delta leaves out what the published complete package of an earlier version
// has already brought. That package is checked like on an appliance.
func (o options) delta(ctx context.Context, out io.Writer) error {
	root, err := os.ReadFile(o.root)
	if err != nil {
		return err
	}
	r, err := readRelease(o.release)
	if err != nil {
		return err
	}
	old, err := os.Open(o.pkg)
	if err != nil {
		return err
	}
	defer old.Close()
	trusted := []sysupdate.Trusted{{Channel: sysupdate.Stable, Root: root}}
	if o.devRoot != "" {
		dev, err := os.ReadFile(o.devRoot)
		if err != nil {
			return err
		}
		trusted = append(trusted, sysupdate.Trusted{Channel: sysupdate.Dev, Root: dev})
	}
	p, err := sysupdate.OpenChannel(old, trusted, time.Now())
	if err != nil {
		return err
	}
	if r.Base != nil || p.Release.Base != nil {
		return errors.New("a small package needs two complete ones")
	}
	if sysupdate.ChannelOf(r.Name) == sysupdate.Stable && sysupdate.ChannelOf(p.Release.Name) != sysupdate.Stable {
		return errors.New("a stable version never builds on a development build")
	}
	if p.Release.Version < r.MinimumVersion || p.Release.Version >= r.Version {
		return errors.New("this release does not update the version in the package")
	}
	full, err := os.Open(filepath.Join(o.release, archiveFile))
	if err != nil {
		return err
	}
	defer full.Close()
	if err = os.Mkdir(o.out, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(o.out, archiveFile), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	digest, err := deltaSlot(ctx, full, p.Slot(), f)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if digest != p.Release.Manifest {
		return errors.New("the earlier package holds another slot")
	}
	if err = p.Finish(); err != nil {
		return err
	}
	r.Base = &sysupdate.Base{Version: p.Release.Version, Name: p.Release.Name, Commit: p.Release.Commit, Manifest: digest}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err = writeNew(filepath.Join(o.out, releaseFile), append(data, '\n'), 0o644); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Small package of %s for systems with %s.\n", r.Name, r.Base.Name)
	return err
}

func readRelease(directory string) (r sysupdate.Release, err error) {
	data, err := os.ReadFile(filepath.Join(directory, releaseFile))
	if err == nil && strictjson.Decode(data, &r) != nil {
		err = errors.New("release description is invalid")
	}
	return r, err
}

func (o options) sign(out io.Writer) error {
	roots, err := readRoots(o.keys)
	if err != nil {
		return err
	}
	r, err := readRelease(o.release)
	if err != nil {
		return err
	}
	if sysupdate.ChannelOf(r.Name) != o.channel() {
		return sysupdate.ErrChannel
	}
	slot, err := os.Open(filepath.Join(o.release, archiveFile))
	if err != nil {
		return err
	}
	defer slot.Close()
	key, err := o.readKey(releaseKeyFile, "release key")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(o.out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	err = sysupdate.Build(f, roots, key, r, slot, time.Now())
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		os.Remove(o.out)
		return err
	}
	_, err = fmt.Fprintf(out, "Signed %s (%d), commit %s.\n", r.Name, r.Version, r.Commit)
	return err
}

// verify reads the package completely, as an appliance does, before it writes
// any part of it.
func (o options) verify(out io.Writer) error {
	root, err := os.ReadFile(o.root)
	if err != nil {
		return err
	}
	f, err := os.Open(o.pkg)
	if err != nil {
		return err
	}
	defer f.Close()
	p, err := sysupdate.OpenChannel(f, []sysupdate.Trusted{{Channel: o.channel(), Root: root}}, time.Now())
	if err != nil {
		return err
	}
	if err = p.Finish(); err != nil {
		return err
	}
	if o.out != "" {
		if _, err = f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err = os.Mkdir(o.out, 0o755); err != nil {
			return err
		}
		list, err := sysupdate.Split(f, p.Release, o.part, func(name string) (io.WriteCloser, error) {
			return os.OpenFile(filepath.Join(o.out, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		})
		if err != nil {
			return err
		}
		data, err := list.Encode()
		if err != nil {
			return err
		}
		if err = writeNew(filepath.Join(o.out, sysupdate.PartListName(list.Name, list.Base)), data, 0o644); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(out, "Verified %s (%d), commit %s.\n", p.Release.Name, p.Release.Version, p.Release.Commit)
	return err
}

func (o options) channel() string {
	if o.dev {
		return sysupdate.Dev
	}
	return sysupdate.Stable
}

// number writes the release file that the image of a development build gets
// instead of the one in the source, which so stays unmodified.
func (o options) number(out io.Writer) error {
	var r struct {
		Version        int64  `json:"version"`
		Name           string `json:"name"`
		MinimumVersion int64  `json:"minimum_version"`
	}
	data, err := os.ReadFile(o.release)
	if err != nil {
		return err
	}
	if strictjson.Decode(data, &r) != nil {
		return errors.New("release description is invalid")
	}
	if r.Name, r.Version, err = sysupdate.DevBuild(r.Name, r.Version, o.build); err != nil {
		return err
	}
	if data, err = json.Marshal(r); err != nil {
		return err
	}
	if err = writeNew(o.out, append(data, '\n'), 0o644); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, r.Name)
	return err
}

func readRoots(directory string) ([][]byte, error) {
	data, err := os.ReadFile(filepath.Join(directory, rootsFile))
	if err != nil {
		return nil, err
	}
	var roots [][]byte
	if strictjson.Decode(data, &roots) != nil || len(roots) == 0 {
		return nil, errors.New("root chain is invalid")
	}
	return roots, nil
}

// writeKeys fills a new directory. The root key is written again so that the
// directory is complete by itself.
func (o options) writeKeys(t sysupdate.Trust, earlier [][]byte) error {
	if err := os.Mkdir(o.out, 0o700); err != nil {
		return err
	}
	roots, err := json.Marshal(append(earlier, t.Root))
	if err != nil {
		return err
	}
	if err = writeNew(filepath.Join(o.out, rootsFile), roots, 0o644); err != nil {
		return err
	}
	// The newest root alone is what an image ships.
	if err = writeNew(filepath.Join(o.out, "appliance-root.json"), t.Root, 0o644); err != nil {
		return err
	}
	for _, k := range []struct {
		file, name string
		key        ed25519.PrivateKey
	}{{rootKeyFile, "root key", t.RootKey}, {releaseKeyFile, "release key", t.ReleaseKey}} {
		pass, err := o.ask("New passphrase for the "+k.name, true)
		if err != nil {
			return err
		}
		to, err := age.NewScryptRecipient(pass)
		if err != nil {
			return err
		}
		var sealed bytes.Buffer
		w, err := age.Encrypt(&sealed, to)
		if err != nil {
			return err
		}
		if _, err = w.Write(k.key.Seed()); err != nil {
			return err
		}
		if err = w.Close(); err != nil {
			return err
		}
		if err = writeNew(filepath.Join(o.out, k.file), sealed.Bytes(), 0o600); err != nil {
			return err
		}
	}
	return nil
}

func (o options) readKey(file, name string) (ed25519.PrivateKey, error) {
	sealed, err := os.ReadFile(filepath.Join(o.keys, file))
	if err != nil {
		return nil, err
	}
	pass, err := o.ask("Passphrase for the "+name, false)
	if err != nil {
		return nil, err
	}
	id, err := age.NewScryptIdentity(pass)
	if err != nil {
		return nil, err
	}
	r, err := age.Decrypt(bytes.NewReader(sealed), id)
	if err != nil {
		return nil, errors.New("wrong passphrase or damaged " + name)
	}
	seed, err := io.ReadAll(io.LimitReader(r, ed25519.SeedSize+1))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("damaged " + name)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func (o options) ask(prompt string, twice bool) (string, error) {
	const minimum = 12
	if o.passphrase != "" {
		data, err := os.ReadFile(o.passphrase)
		pass := string(bytes.TrimRight(data, "\r\n"))
		if err != nil || len(pass) < minimum {
			return "", errors.New("passphrase file is unusable or too short")
		}
		return pass, nil
	}
	read := func(text string) (string, error) {
		fmt.Fprint(os.Stderr, text+": ")
		data, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		return string(data), err
	}
	pass, err := read(prompt)
	if err != nil {
		return "", err
	}
	if !twice {
		return pass, nil
	}
	if len(pass) < minimum {
		return "", fmt.Errorf("passphrase needs at least %d characters", minimum)
	}
	if again, err := read("Once more"); err != nil || again != pass {
		return "", errors.New("passphrases differ")
	}
	return pass, nil
}

func writeNew(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Sync(), f.Close())
}
