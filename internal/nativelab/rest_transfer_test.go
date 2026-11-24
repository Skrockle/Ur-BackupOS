//go:build linux && amd64

package nativelab

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/restgateway"
)

func TestNativeRESTTransferMeasurements(t *testing.T) {
	tracer := os.Getenv("URBACKUPOS_NATIVE_STRACE_BIN")
	if tracer == "" {
		t.Skip("explicit source trace opt-in required")
	}
	if !filepath.IsAbs(tracer) {
		t.Fatal("absolute tracer path required")
	}
	l := newLab(t)
	source := filepath.Join(l.root, "source")
	generateDataset(t, source)
	original, err := manifest(source)
	if err != nil {
		t.Fatal(err)
	}
	nativeRoot := filepath.Join(l.root, "native-root")
	l.repo = filepath.Join(nativeRoot, "s-source", "r-repo")
	if err := os.MkdirAll(filepath.Dir(l.repo), 0o700); err != nil {
		t.Fatal(err)
	}
	l.run(t, 0, "init", "--repository-version", "2")
	socket, _ := startNativeREST(t, l, nativeRoot)
	gateway, err := restgateway.New(socket, []restgateway.Binding{{SourceID: "source", RepositoryID: "repo"}})
	if err != nil {
		t.Fatal(err)
	}
	defer gateway.Close()
	ca := issueNetworkCertificate(t, nil, 200, false)
	server := issueNetworkCertificate(t, &ca, 201, true)
	client := issueNetworkCertificate(t, &ca, 202, false)
	roots := x509.NewCertPool()
	roots.AddCert(ca.parsed)
	caFile := filepath.Join(l.root, "public-ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.parsed.Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	principal := access.Principal{ID: "agent", Role: access.Agent, SourceIDs: []string{"source"}, RepositoryIDs: []string{"repo"}}
	start := func() (*httptest.Server, *tlsStreamMeter) {
		front := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.TLS == nil || len(r.TLS.PeerCertificates) != 1 || !r.TLS.PeerCertificates[0].Equal(client.parsed) {
				http.Error(w, "identity unavailable", http.StatusForbidden)
				return
			}
			gateway.ServeAgent(w, r, principal)
		}))
		total := new(tlsStreamMeter)
		front.Listener = meteredTLSListener{Listener: front.Listener, total: total}
		front.Config.ErrorLog = log.New(io.Discard, "", 0)
		front.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{server.certificate}, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert, SessionTicketsDisabled: true}
		front.StartTLS()
		t.Cleanup(front.Close)
		return front, total
	}
	remoteFor := func(front *httptest.Server) nativeLab {
		remote := l
		remote.repo = "rest:" + front.URL + restgateway.Prefix + "repo/"
		return remote
	}
	type sample struct {
		summary                      backupSummary
		sourceRead, upload, download uint64
		growth                       int64
	}
	backup := func(phase string) sample {
		t.Helper()
		front, total := start()
		trace := filepath.Join(l.root, "trace-"+phase)
		args := []string{tracer, "-ff", "-y", "-s", "0", "-e", "signal=none", "-e", "trace=read,pread64,readv,preadv,preadv2,mmap,sendfile,splice,copy_file_range,io_uring_setup,io_uring_enter,io_uring_register", "-o", trace, "--"}
		before := treeBytes(t, l.repo)
		now := time.Now()
		raw := runNetworkResticWithPrefix(t, remoteFor(front), caFile, client, args, 2*time.Minute, 0, "", "backup", "--host", "source", "--", source)
		front.Close()
		elapsed := time.Since(now)
		result, err := parseSummary(raw)
		if err != nil {
			t.Fatal("incomplete native backup summary")
		}
		measured := sample{result, collectTraceBytes(t, trace, source), total.in.Load(), total.out.Load(), treeBytes(t, l.repo) - before}
		if measured.upload == 0 || measured.download == 0 || measured.growth <= 0 {
			t.Fatalf("empty transport or storage observation for %s", phase)
		}
		t.Logf("%s: source-read=%d TLS-upload=%d TLS-download=%d repo-growth=%d logical=%d new-raw=%d new-packed=%d new-data-blobs=%d runtime=%s", phase, measured.sourceRead, measured.upload, measured.download, measured.growth, result.TotalBytes, result.DataAdded, result.DataPacked, result.DataBlobs, elapsed.Round(time.Millisecond))
		return measured
	}
	first := backup("first")
	repeat := backup("unchanged")
	file, err := os.OpenFile(filepath.Join(source, "mutable.bin"), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := file.Write(bytes.Repeat([]byte("z"), 512<<10))
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		t.Fatal("synthetic modification failed")
	}
	changedManifest, err := manifest(source)
	if err != nil {
		t.Fatal(err)
	}
	changed := backup("changed")
	if first.sourceRead != first.summary.TotalBytes || first.sourceRead == 0 || repeat.sourceRead != 0 || changed.sourceRead != 4<<20 ||
		first.summary.DataBlobs == 0 || first.summary.DataPacked == 0 || first.summary.DataPacked >= first.summary.DataAdded ||
		repeat.summary.DataBlobs != 0 || changed.summary.FilesChanged != 1 ||
		repeat.upload >= changed.upload || changed.upload >= first.upload ||
		repeat.growth >= changed.growth || changed.growth >= first.growth ||
		repeat.summary.TotalBytes != first.summary.TotalBytes || changed.summary.TotalBytes != first.summary.TotalBytes {
		t.Fatal("byte observations did not distinguish the three backup phases")
	}
	if err := os.Rename(source, filepath.Join(l.root, "source-hidden")); err != nil {
		t.Fatal(err)
	}
	front, _ := start()
	for _, check := range []struct {
		point string
		want  map[string]fileProof
	}{{first.summary.SnapshotID, original}, {changed.summary.SnapshotID, changedManifest}} {
		dest := filepath.Join(l.root, "restore-"+check.point)
		runNetworkRestic(t, remoteFor(front), caFile, client, "restore", check.point+":"+source, "--target", dest, "--verify", "--overwrite", "never")
		got, err := manifest(dest)
		if err != nil || !reflect.DeepEqual(got, check.want) {
			t.Fatal("measured snapshot did not restore with identical manifest", err)
		}
		t.Logf("manifest verified: %d entries", len(got))
	}
}

func collectTraceBytes(t *testing.T, prefix, source string) uint64 {
	t.Helper()
	parent, stem := filepath.Dir(prefix), filepath.Base(prefix)+"."
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal("trace inventory unavailable")
	}
	var sum uint64
	count := 0
	for _, entry := range entries {
		id, match := strings.CutPrefix(entry.Name(), stem)
		if !match {
			continue
		}
		count++
		pid, idErr := strconv.ParseUint(id, 10, 31)
		if count > 128 || !entry.Type().IsRegular() || idErr != nil || pid == 0 {
			t.Fatal("invalid per-thread trace inventory")
		}
		file, err := os.Open(filepath.Join(parent, entry.Name()))
		if err != nil {
			t.Fatal("trace unavailable")
		}
		info, statErr := file.Stat()
		if statErr != nil || !info.Mode().IsRegular() || info.Size() > 4<<20 {
			file.Close()
			t.Fatal("trace not a bounded regular file")
		}
		n, readErr := readSourceTrace(file, source)
		closeErr := file.Close()
		if readErr != nil || closeErr != nil {
			t.Fatal("trace observation not qualified", readErr)
		}
		sum += n
	}
	if count == 0 {
		t.Fatal("source trace inventory empty")
	}
	return sum
}
