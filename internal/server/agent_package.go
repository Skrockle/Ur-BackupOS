package server

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	agentfiles "ur-backupos/deploy/agent"
)

const (
	agentPackageName = "urbackupos-agent-linux-amd64.tar"
	agentPackageSend = 25 * time.Minute
)

// agentPrograms are the programs of a computer, all of this release.
var agentPrograms = []string{"restic", "urbackupos-agent", launcherProgram}

// agentPackage hands out the programs for a computer. It contains the same
// bytes for everyone and nothing of this appliance: no address, name or key.
type agentPackage struct {
	directory string
	mu        sync.Mutex
	sum       string
	size      int64
	stamps    []time.Time // of the programs behind sum
}

// write builds the archive. The same programs always give the same bytes.
func (p *agentPackage) write(out io.Writer) ([]time.Time, error) {
	archive := tar.NewWriter(out)
	add := func(name string, mode, size int64, content io.Reader) error {
		header := tar.Header{Typeflag: tar.TypeReg, Name: "urbackupos-agent/" + name, Mode: mode, Size: size, Uname: "root", Gname: "root", ModTime: time.Unix(0, 0), Format: tar.FormatUSTAR}
		if content == nil {
			header.Typeflag = tar.TypeDir
		}
		if err := archive.WriteHeader(&header); err != nil || content == nil {
			return err
		}
		_, err := io.CopyN(archive, content, size)
		return err
	}
	if err := add("", 0o755, 0, nil); err != nil {
		return nil, err
	}
	var stamps []time.Time
	for _, name := range agentPrograms {
		f, info, err := p.open(name)
		if err != nil {
			return nil, err
		}
		err = add(name, 0o755, info.Size(), f)
		f.Close()
		if err != nil {
			return nil, err
		}
		stamps = append(stamps, info.ModTime())
	}
	for _, file := range []struct {
		name string
		data []byte
	}{{"urbackupos-agent@.service", agentfiles.Unit}, {"LICENSE-restic.txt", agentfiles.ResticLicence}} {
		if err := add(file.name, 0o644, int64(len(file.data)), bytes.NewReader(file.data)); err != nil {
			return nil, err
		}
	}
	return stamps, archive.Close()
}

func (p *agentPackage) open(name string) (*os.File, os.FileInfo, error) {
	path := filepath.Join(p.directory, name)
	before, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() || before.Size() == 0 {
		return nil, nil, errors.New("agent program is not a file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) {
		f.Close()
		return nil, nil, errors.New("agent program changed")
	}
	return f, info, nil
}

// facts returns checksum and size. The programs are read once per release; a
// missing one means that there is no package.
func (p *agentPackage) facts() (string, int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sum != "" && p.unchanged() {
		return p.sum, p.size, nil
	}
	p.sum = ""
	hash := sha256.New()
	count := &countingWriter{w: hash}
	stamps, err := p.write(count)
	if err != nil {
		return "", 0, err
	}
	p.sum, p.size, p.stamps = hex.EncodeToString(hash.Sum(nil)), count.n, stamps
	return p.sum, p.size, nil
}

func (p *agentPackage) unchanged() bool {
	for i, name := range agentPrograms {
		info, err := os.Lstat(filepath.Join(p.directory, name))
		if err != nil || !info.Mode().IsRegular() || !info.ModTime().Equal(p.stamps[i]) {
			return false
		}
	}
	return true
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(data []byte) (int, error) {
	n, err := c.w.Write(data)
	c.n += int64(n)
	return n, err
}

func (b *browserUI) agentPackageDownload(w http.ResponseWriter, fail func(int, string)) {
	_, size, err := b.agentPackage.facts()
	if err != nil {
		fail(http.StatusNotFound, "Diese Appliance enthält das Programm für Rechner nicht.")
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(agentPackageSend))
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set("Content-Disposition", `attachment; filename="`+agentPackageName+`"`)
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	// A failure leaves the download shorter than announced.
	_, _ = b.agentPackage.write(w)
}
