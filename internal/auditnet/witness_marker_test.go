package auditnet_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"ur-backupos/internal/auditnet"
	"ur-backupos/internal/auditwire"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
	"ur-backupos/internal/witness"
)

func TestVaultMarkerAbsentAtWitnessMTLSReceiver(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native state unqualified")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	base := testsupport.TempDir(t)
	sourceDir := filepath.Join(base, "controller")
	source, err := state.Initialize(ctx, sourceDir)
	if err != nil {
		t.Fatal(err)
	}
	sourceClosed := false
	t.Cleanup(func() {
		if !sourceClosed {
			if err := source.Close(); err != nil {
				t.Error(err)
			}
		}
	})
	for _, err := range []error{
		source.CreateSource(ctx, state.Source{ID: "lab-source", Kind: "qnap"}),
		source.CreateTarget(ctx, state.Target{ID: "lab-repo", Kind: "local"}),
		source.CreatePolicy(ctx, state.Policy{ID: "lab-policy", SourceID: "lab-source", TargetID: "lab-repo"}),
		source.Enqueue(ctx, state.Job{ID: "lab-job", PolicyID: "lab-policy"}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	keys := filepath.Join(base, "vault")
	if err = secrets.InitializeIdentity(keys); err != nil {
		t.Fatal(err)
	}
	if err = source.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(keys, "recipient.txt")); err != nil {
		t.Fatal(err)
	}
	marker := []byte("synthetic-vault-v-" + auditwire.NewID())
	spec := state.VaultSecret{ID: "lab-secret", SourceID: "lab-source", RepositoryID: "lab-repo", Purpose: "restic-password"}
	if err = source.PutVaultSecret(ctx, state.LocalVaultCaller(), spec, 0, marker); err != nil {
		t.Fatal(err)
	}
	claim, err := source.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err = source.UseJobSecret(ctx, claim, state.VaultReference{ID: spec.ID, Version: 1}, filepath.Join(keys, "identity.txt"), func(r io.Reader) error {
		got, err := io.ReadAll(io.LimitReader(r, int64(len(marker))+1))
		defer clear(got)
		if err != nil || !bytes.Equal(got, marker) {
			return errors.New("wrong synthetic value at vault consumer")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	status, err := source.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}

	ca := newWitnessTestCert(t, base, nil, 1, 0)
	serverCert := newWitnessTestCert(t, base, &ca, 2, x509.ExtKeyUsageServerAuth)
	writer := newWitnessTestCert(t, base, &ca, 3, x509.ExtKeyUsageClientAuth)
	officer := newWitnessTestCert(t, base, &ca, 4, x509.ExtKeyUsageClientAuth)
	dir := filepath.Join(base, "witness")
	archive, err := witness.Initialize(ctx, dir, status.Instance, writer.fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	if err = archive.Close(); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	address := listener.Addr().String()
	endpoint := "https://" + address
	makeClient := func(cert witnessTestCert) *auditnet.Client {
		t.Helper()
		c, err := auditnet.NewClient(auditnet.ClientConfig{URL: endpoint, CAFile: ca.certFile, CertificateFile: cert.certFile, KeyFile: cert.keyFile})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	collector := makeClient(writer)
	service, err := auditnet.NewServer(auditnet.ServerConfig{Listen: address, CertificateFile: serverCert.certFile, KeyFile: serverCert.keyFile, ClientCAFile: ca.certFile, StateDir: dir, RecoveryFingerprints: []string{officer.fingerprint}})
	if err != nil {
		t.Fatal(err)
	}
	type receivedBatch struct {
		body           []byte
		target         string
		writerVerified bool
	}
	captured := make(chan receivedBatch, 1)
	service.WrapHandlerForTest(func(handler http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && r.URL.Path == "/v1/batches" && r.TLS != nil && len(r.TLS.PeerCertificates) > 0 && r.TLS.PeerCertificates[0].Equal(writer.leaf) {
				body, err := io.ReadAll(io.LimitReader(r.Body, auditwire.MaxBody+1))
				if err != nil || len(body) > auditwire.MaxBody {
					http.Error(w, "invalid fixture capture", http.StatusBadRequest)
					return
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
				select {
				case captured <- receivedBatch{body, r.RequestURI, len(r.TLS.VerifiedChains) > 0 && r.TLS.Version == tls.VersionTLS13}:
				default:
					http.Error(w, "duplicate fixture batch", http.StatusBadRequest)
					return
				}
			}
			handler.ServeHTTP(w, r)
		})
	})
	serveCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	var serveErr error
	go func() { defer close(done); serveErr = service.Serve(serveCtx, listener) }()
	join := func() bool {
		stop()
		select {
		case <-done:
			return true
		case <-time.After(6 * time.Second):
			return false
		}
	}
	t.Cleanup(func() {
		if !join() {
			t.Error("witness did not stop")
		} else if serveErr != nil {
			t.Error(serveErr)
		}
	})
	if err = source.PublishAudit(ctx, collector); err != nil {
		t.Fatal("mTLS publication failed", err)
	}
	var capture receivedBatch
	select {
	case capture = <-captured:
	default:
		t.Fatal("no authenticated witness request observed")
	}
	if capture.target != "/v1/batches" || !capture.writerVerified {
		t.Fatal("wrong request target or unverified TLS writer")
	}
	padded, unpadded := base64.StdEncoding.EncodeToString(marker), base64.RawStdEncoding.EncodeToString(marker)
	if padded == unpadded {
		t.Fatal("fixture must exercise distinct standard Base64 forms")
	}
	markerForms := [][]byte{marker, []byte(hex.EncodeToString(marker)), []byte(padded), []byte(unpadded)}
	if containsWitnessMarker(capture.body, markerForms) || containsWitnessMarker([]byte(capture.target), markerForms) {
		t.Fatal("synthetic vault marker observed in witness HTTP request")
	}
	var batch auditwire.Batch
	if json.Unmarshal(capture.body, &batch) != nil || !batch.Valid() || batch.Instance != status.Instance {
		t.Fatal("invalid observed batch")
	}
	stored, released := false, false
	for _, e := range batch.Vault {
		if e.Subject == spec.ID && e.Accepted {
			stored = stored || e.Action == "secret.stored"
			released = released || (e.Action == "secret.released" && e.JobID == claim.ID)
		}
	}
	if !stored || !released {
		t.Fatal("observed batch lacks the synthetic secret's store/release events")
	}
	digest, canonical, err := auditwire.Digest(batch)
	if err != nil || !bytes.Equal(canonical, capture.body) {
		t.Fatal("non-canonical observed payload")
	}
	v, i := batch.Through()
	final, err := source.AuditStatus(ctx)
	if err != nil || !final.WitnessRequired || final.PublicationPending || final.AuditReceiptsUsed != 1 || final.VaultArchived != v || final.IdentityArchived != i {
		t.Fatal("controller did not commit the witness acknowledgement", err)
	}

	want := auditwire.Receipt{Instance: batch.Instance, Epoch: batch.Epoch, ID: batch.ID, Digest: digest, VaultThrough: v, IdentityThrough: i}
	closeErr := source.Close()
	sourceClosed = true
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	dsn := url.URL{Scheme: "file", Path: filepath.Join(sourceDir, "state.db"), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var local auditwire.Receipt
	var kind string
	local.Instance = final.Instance // the controller instance is stored separately
	if err := db.QueryRowContext(ctx, "SELECT id, kind, epoch, digest, vault_through, identity_through FROM audit_receipts WHERE id=?", batch.ID).Scan(&local.ID, &kind, &local.Epoch, &local.Digest, &local.VaultThrough, &local.IdentityThrough); err != nil || kind != "batch" || local != want {
		t.Fatal("durable controller receipt does not bind the received publication", err)
	}

	roots := x509.NewCertPool()
	roots.AddCert(ca.leaf)
	httpClient := func(cert witnessTestCert) *http.Client {
		t.Helper()
		pair, err := tls.LoadX509KeyPair(cert.certFile, cert.keyFile)
		if err != nil {
			t.Fatal(err)
		}
		transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS13}, DisableKeepAlives: true}
		return &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	call := func(c *http.Client, method, path string, body []byte, status int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, endpoint+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Cache-Control", "no-store")
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := c.Do(req)
		if err != nil {
			t.Fatal("witness request did not reach HTTP", err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(res.Body, (16<<10)+1))
		if err != nil || len(raw) > 16<<10 || res.StatusCode != status || res.TLS == nil || len(res.TLS.VerifiedChains) == 0 || res.TLS.Version != tls.VersionTLS13 {
			t.Fatalf("witness %s %s: got HTTP %d, wanted %d over verified TLS 1.3", method, path, res.StatusCode, status)
		}
		return raw
	}
	recovery := httpClient(officer)
	var head auditwire.Head
	if json.Unmarshal(call(recovery, http.MethodGet, "/v1/head", nil, http.StatusOK), &head) != nil || !head.Valid() || head.Instance != batch.Instance || head.Epoch != batch.Epoch || head.VaultThrough != v || head.IdentityThrough != i || head.Writer != writer.fingerprint {
		t.Fatal("recovery identity did not read the matching witness head")
	}
	// Compare otherwise identical POSTs over valid mTLS sessions. The same
	// batch is accepted as an idempotent retry only for the writer.
	var retry auditwire.Receipt
	if json.Unmarshal(call(httpClient(writer), http.MethodPost, "/v1/batches", capture.body, http.StatusOK), &retry) != nil || retry != want {
		t.Fatal("writer retry did not return the bound receipt")
	}
	call(recovery, http.MethodPost, "/v1/batches", capture.body, http.StatusForbidden)
	if !join() {
		t.Fatal("witness did not stop before durable readback")
	}
	archive, err = witness.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	record, err := archive.ReadRecord(ctx, batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	var observed struct {
		ID, Kind, Actor, Digest string
		Payload                 json.RawMessage
		Response                auditwire.Receipt
	}
	if json.Unmarshal(record, &observed) != nil || observed.ID != batch.ID || observed.Kind != "batch" || observed.Actor != writer.fingerprint || observed.Digest != digest || observed.Response != want || !bytes.Equal(observed.Payload, capture.body) {
		t.Fatal("durable witness record does not bind the received publication")
	}
	if containsWitnessMarker(record, markerForms) {
		t.Fatal("synthetic vault marker observed in durable witness record")
	}
	for _, data := range [][]byte{[]byte(capture.target), capture.body, record} {
		for _, form := range markerForms {
			if !containsWitnessMarker(append(bytes.Clone(data), form...), markerForms) {
				t.Fatal("marker detection control failed")
			}
		}
	}
}

func containsWitnessMarker(data []byte, forms [][]byte) bool {
	for _, form := range forms {
		if bytes.Contains(data, form) {
			return true
		}
	}
	return false
}

type witnessTestCert struct {
	leaf                           *x509.Certificate
	private                        ed25519.PrivateKey
	certFile, keyFile, fingerprint string
}

func newWitnessTestCert(t *testing.T, base string, parent *witnessTestCert, serial int64, usage x509.ExtKeyUsage) witnessTestCert {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(serial), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature}
	issuer, signer := tmpl, private
	if parent == nil {
		tmpl.IsCA = true
		tmpl.KeyUsage |= x509.KeyUsageCertSign
	} else {
		issuer, signer = parent.leaf, parent.private
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{usage}
	}
	if usage == x509.ExtKeyUsageServerAuth {
		tmpl.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1)}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, issuer, public, signer)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	write := func(suffix, kind string, raw []byte) string {
		t.Helper()
		file := filepath.Join(base, tmpl.SerialNumber.String()+suffix)
		if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: raw}), 0600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(pkcs8)
	fp := sha256.Sum256(der)
	return witnessTestCert{leaf, private, write(".crt", "CERTIFICATE", der), write(".key", "PRIVATE KEY", pkcs8), hex.EncodeToString(fp[:])}
}
