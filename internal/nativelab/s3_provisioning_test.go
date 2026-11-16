//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	native "ur-backupos/internal/restic"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
)

// s3XMLTextValue extracts the text of the first element with the given local
// name (namespace-agnostic) from one S3 XML response.
func s3XMLTextValue(body []byte, tag string) string {
	decoder := xml.NewDecoder(bytes.NewReader(body))
	for {
		token, err := decoder.Token()
		if err != nil {
			return ""
		}
		if start, ok := token.(xml.StartElement); ok && start.Name.Local == tag {
			var text string
			if err := decoder.DecodeElement(&text, &start); err == nil {
				return strings.TrimSpace(text)
			}
			return ""
		}
	}
}

// s3ObjectLockProbe reads the object-lock configuration of one bucket through
// the adapterlauf endpoint (AWS SigV4, stdlib only): the canonical query uses
// the MinIO-compatible form (every pair as k=).
func s3ObjectLockProbe(t *testing.T, env s3AdapterlaufEnv, bucket string) (string, int) {
	t.Helper()
	caPool := x509.NewCertPool()
	pem, e := os.ReadFile(env.caPath)
	if e != nil {
		t.Fatal(e)
	}
	if !caPool.AppendCertsFromPEM(pem) {
		t.Fatal("adapterlauf CA rejected")
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: caPool}}}
	host := strings.TrimPrefix(strings.TrimPrefix(env.endpoint, "https://"), "http://")
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	date := now.Format("20060102")
	hash := sha256.Sum256(nil)
	payloadHash := hex.EncodeToString(hash[:])
	canonicalQuery := "object-lock="
	canonical := "GET\n/" + bucket + "\n" + canonicalQuery + "\nhost:" + host + "\nx-amz-content-sha256:" + payloadHash + "\nx-amz-date:" + amzDate + "\n\nhost;x-amz-content-sha256;x-amz-date\n" + payloadHash
	sum := sha256.Sum256([]byte(canonical))
	scope := date + "/us-east-1/s3/aws4_request"
	stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(sum[:])
	hmacFn := func(key, data []byte) []byte {
		mac := hmac.New(sha256.New, key)
		mac.Write(data)
		return mac.Sum(nil)
	}
	kDate := hmacFn([]byte("AWS4"+env.secret), []byte(date))
	kRegion := hmacFn(kDate, []byte("us-east-1"))
	kService := hmacFn(kRegion, []byte("s3"))
	kSigning := hmacFn(kService, []byte("aws4_request"))
	signature := hex.EncodeToString(hmacFn(kSigning, []byte(stringToSign)))
	request, e := http.NewRequest("GET", env.endpoint+"/"+bucket+"?"+canonicalQuery, nil)
	if e != nil {
		t.Fatal(e)
	}
	request.Host = host
	request.Header.Set("X-Amz-Date", amzDate)
	request.Header.Set("X-Amz-Content-Sha256", payloadHash)
	request.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+env.access+"/"+scope+", SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature="+signature)
	response, e := client.Do(request)
	if e != nil {
		t.Fatal(e)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		t.Fatalf("object lock probe %s: %s %s", bucket, response.Status, body)
	}
	body, e := io.ReadAll(response.Body)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(body, []byte(env.access)) || bytes.Contains(body, []byte(env.secret)) {
		t.Fatal("credential in object lock probe output")
	}
	mode := s3XMLTextValue(body, "Mode")
	daysText := s3XMLTextValue(body, "Days")
	days, err := strconv.Atoi(daysText)
	if err != nil {
		t.Fatalf("object lock Days %q unparsable", daysText)
	}
	return mode, days
}

// The bucket provisioning runs from the adapter path: a new bucket that does
// not exist is created by the adapter with the contracted object lock from the
// immutable binding (Retention aus dem Zielvertrag) under the owner's
// authority, the protection is verified fail-closed, and the backup runs
// through the shared runner against the provisioned bucket.
func TestS3BucketProvisionierungMitLockAusDemAdapterpfad(t *testing.T) {
	env := newS3AdapterlaufEnv(t)
	l := newLab(t)
	seed := make([]byte, 8)
	if _, e := rand.Read(seed); e != nil {
		t.Fatal(e)
	}
	bucket := env.bucket + "-prov-" + hex.EncodeToString(seed)
	// The bucket is deliberately NOT pre-created: the adapter must provision
	// it with the contracted lock from the binding (the productive path).
	ctx := context.Background()
	store, e := state.Initialize(ctx, filepath.Join(l.root, "controller"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { store.Close() })
	for _, e := range []error{
		store.CreateSource(ctx, state.Source{ID: "s3-source", Kind: "linux"}),
		store.CreateTarget(ctx, state.Target{ID: "s3-repo", Kind: "s3"}),
		store.CreatePolicy(ctx, state.Policy{ID: "s3-daily", SourceID: "s3-source", TargetID: "s3-repo"}),
	} {
		if e != nil {
			t.Fatal(e)
		}
	}
	key := filepath.Join(l.root, "vault-key")
	if e = secrets.InitializeIdentity(key); e != nil {
		t.Fatal(e)
	}
	if e = store.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(key, "recipient.txt")); e != nil {
		t.Fatal(e)
	}
	if e = store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "repository-password", SourceID: "s3-source", RepositoryID: "s3-repo", Purpose: "restic-password"}, 0, bytes.TrimSpace(l.password)); e != nil {
		t.Fatal(e)
	}
	if e = store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "s3-access", SourceID: "s3-source", RepositoryID: "s3-repo", Purpose: "s3-access-key"}, 0, []byte(env.access)); e != nil {
		t.Fatal(e)
	}
	if e = store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "s3-secret", SourceID: "s3-source", RepositoryID: "s3-repo", Purpose: "s3-secret-key"}, 0, []byte(env.secret)); e != nil {
		t.Fatal(e)
	}
	source := filepath.Join(l.root, "source")
	generateDataset(t, source)
	// The first adapter owns a synthetic repository identity: its
	// initialization provisions the missing bucket with the contracted lock.
	provisioning := native.Binding{
		PolicyID:           "s3-daily",
		SourceID:           "s3-source",
		RepositoryID:       "s3-repo",
		NativeRepositoryID: strings.Repeat("a", 64),
		NativeConfigSHA256: strings.Repeat("b", 64),
		SourcePath:         source,
		RepositoryKind:     "s3",
		Endpoint:           env.endpoint,
		Bucket:             bucket,
		Prefix:             "restic",
		CACertPath:         env.caPath,
		Password:           state.VaultReference{ID: "repository-password", Version: 1},
		S3AccessKey:        &state.VaultReference{ID: "s3-access", Version: 1},
		S3SecretKey:        &state.VaultReference{ID: "s3-secret", Version: 1},
		S3ObjectLock:       &native.S3ObjectLockContract{Mode: "COMPLIANCE", Days: 1},
	}
	provisioningCfg := native.Config{
		Store:            store,
		Binary:           l.bin,
		RuntimeDirectory: filepath.Join(l.root, "provisioning-runtime"),
		VaultIdentity:    filepath.Join(key, "identity.txt"),
		Bindings:         []native.Binding{provisioning},
	}
	provisioner, e := native.Initialize(ctx, provisioningCfg)
	if e != nil {
		t.Fatal("adapter initialization with provisioning", e)
	}
	if e = provisioner.Close(); e != nil {
		t.Fatal("provisioning adapter close", e)
	}
	// The protection is verified on the provisioned bucket: COMPLIANCE, Days=1.
	mode, days := s3ObjectLockProbe(t, env, bucket)
	if mode != "COMPLIANCE" || days != 1 {
		t.Fatalf("provisioned bucket lock: Mode=%q Days=%d, want COMPLIANCE/1", mode, days)
	}
	// The repository initialization stays explicit lab work; the backup runs
	// through the shared runner against the provisioned bucket under a fresh
	// owner with the real repository identity.
	repoAddress := "s3:" + strings.TrimPrefix(env.endpoint, "https://") + "/" + bucket + "/restic"
	s3ResticRun(t, env, l, repoAddress, "init", "--repository-version", "2")
	var repoID struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(s3ResticRun(t, env, l, repoAddress, "cat", "config"), &repoID) != nil || len(repoID.ID) != 64 {
		t.Fatal("native repository UUID unavailable")
	}
	binding := provisioning
	binding.NativeRepositoryID = repoID.ID
	cfg := native.Config{
		Store:            store,
		Binary:           l.bin,
		RuntimeDirectory: filepath.Join(l.root, "native-runtime"),
		VaultIdentity:    filepath.Join(key, "identity.txt"),
		Bindings:         []native.Binding{binding},
	}
	adapter, e := native.Initialize(ctx, cfg)
	if e != nil {
		t.Fatal("adapter initialization", e)
	}
	t.Cleanup(func() { adapter.Close() })
	stop := runQualifiedNativeRunner(t, store, adapter)
	if e = store.Enqueue(ctx, state.Job{ID: "s3-provisioning-first", PolicyID: binding.PolicyID}); e != nil {
		t.Fatal(e)
	}
	awaitNativeJob(t, store, "s3-provisioning-first", "succeeded")
	stop()
	inventory, e := store.Inventory(ctx)
	if e != nil || len(inventory) != 1 || len(inventory[0].Reference) != 64 || inventory[0].Attempt != 1 {
		t.Fatal("no durable native reference", e)
	}
}
