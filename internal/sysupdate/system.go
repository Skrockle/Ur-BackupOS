package sysupdate

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/strictjson"
)

// System is what a slot says about itself in /usr/share/urbackupos: the release
// file of the image build and the program manifest.
type System struct {
	Version        int64
	Name           string
	Commit         string
	MinimumVersion int64
	Restic, RustFS string
}

var errSystem = errors.New("system does not state its version")

// ReadSystem reads both files below directory.
func ReadSystem(directory string) (System, error) {
	var numbers struct {
		Version        int64  `json:"version"`
		Name           string `json:"name"`
		MinimumVersion int64  `json:"minimum_version"`
	}
	data, err := readBounded(filepath.Join(directory, "release.json"))
	if err != nil || strictjson.Decode(data, &numbers) != nil {
		return System{}, errSystem
	}
	// The payload manifest has further fields; its build checks them.
	var payload struct {
		Commit string `json:"source_commit"`
		Files  []struct {
			Kind   string `json:"kind"`
			Name   string `json:"name"`
			SHA256 string `json:"sha256"`
		} `json:"files"`
	}
	data, err = readBounded(filepath.Join(directory, "payload.json"))
	if err != nil || json.Unmarshal(data, &payload) != nil {
		return System{}, errSystem
	}
	s := System{Version: numbers.Version, Name: numbers.Name, MinimumVersion: numbers.MinimumVersion, Commit: payload.Commit}
	for _, f := range payload.Files {
		switch {
		case f.Kind == "engine" && f.Name == "restic":
			s.Restic = f.SHA256
		case f.Kind == "engine" && f.Name == "rustfs":
			s.RustFS = f.SHA256
		}
	}
	if s.Version < 1 || s.MinimumVersion < 1 || s.MinimumVersion > s.Version || !namePattern.MatchString(s.Name) || !commitPattern.MatchString(s.Commit) || !validDigest(s.Restic) || !validDigest(s.RustFS) {
		return System{}, errSystem
	}
	return s, nil
}

// EnginesInUse returns the restic digests that the restore runtimes below the
// plan directory name. The directory belongs to the server: names lead nowhere
// outside, and a plan without a readable record does not run in any version.
func EnginesInUse(plans string) ([]string, error) {
	root, err := os.OpenRoot(plans)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil || len(entries) > 256 {
		return nil, errors.New("plan directory unreadable")
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := filepath.Join(e.Name(), "restore-runtime/config/binding.json")
		if info, err := root.Lstat(name); err != nil || !info.Mode().IsRegular() {
			continue
		}
		f, err := root.Open(name)
		if err != nil {
			continue
		}
		var stored struct {
			Digest string `json:"engine_digest"`
		}
		err = json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&stored)
		f.Close()
		if err == nil && validDigest(stored.Digest) && !slices.Contains(out, stored.Digest) {
			out = append(out, stored.Digest)
		}
	}
	return out, nil
}

// Installed adds the state schema, which only the running program knows.
func (s System) Installed(stateSchema int) Installed {
	return Installed{Version: s.Version, Commit: s.Commit, StateSchema: stateSchema, Restic: s.Restic, RustFS: s.RustFS}
}

// Release describes the packed slot of this system.
func (s System) Release(stateSchema int, manifest string, unpacked int64) (Release, error) {
	engines := nativeexec.Restics()
	if engines[0].Digest != s.Restic {
		return Release{}, errors.New("slot holds another restic than its source expects")
	}
	var from []string
	for _, e := range engines[1:] {
		from = append(from, e.Digest)
	}
	r := Release{ResticFrom: from, Schema: 1, Product: product, Version: s.Version, Name: s.Name, Commit: s.Commit, MinimumVersion: s.MinimumVersion, StateSchema: stateSchema, Restic: s.Restic, RustFS: s.RustFS, Manifest: manifest, Unpacked: unpacked}
	if !r.valid() {
		return Release{}, errParameters
	}
	return r, nil
}

func readBounded(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 256<<10+1))
	if err != nil || len(data) > 256<<10 {
		return nil, errSystem
	}
	return data, nil
}
