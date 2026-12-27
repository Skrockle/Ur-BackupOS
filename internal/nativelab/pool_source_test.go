//go:build linux && amd64

package nativelab

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/poolsource"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/rustfsiam"
	"ur-backupos/internal/s3sign"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

// s3Status sends one signed request and returns only its HTTP status.
func s3Status(t *testing.T, env s3AdapterlaufEnv, method, path string, query []s3sign.Pair, extra map[string]string, payload []byte) int {
	t.Helper()
	pem, e := os.ReadFile(env.caPath)
	if e != nil {
		t.Fatal(e)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		t.Fatal("CA rejected")
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}, Timeout: 30 * time.Second}
	defer client.CloseIdleConnections()
	host := strings.TrimPrefix(env.endpoint, "https://")
	signed := s3sign.Sign(method, host, path, query, extra, payload, env.access, env.secret, time.Now().UTC())
	target := env.endpoint + path
	if signed.CanonicalQuery != "" {
		target += "?" + signed.CanonicalQuery
	}
	r, e := http.NewRequest(method, target, strings.NewReader(string(payload)))
	if e != nil {
		t.Fatal(e)
	}
	r.Host = host
	for k, v := range signed.Headers {
		r.Header.Set(k, v)
	}
	answer, e := client.Do(r)
	if e != nil {
		t.Fatal(e)
	}
	defer answer.Body.Close()
	io.Copy(io.Discard, io.LimitReader(answer.Body, 1<<16))
	return answer.StatusCode
}

// The helper binary creates two sources on RustFS: each key pair works in its
// own bucket only, the hard quota is set, an interrupted bucket is completed,
// a lost answer replaces the user, and a bucket with foreign data is refused.
func TestPoolSourceHelferGegenRustFS(t *testing.T) {
	env := newS3AdapterlaufEnv(t)
	l := newLab(t)
	ctx := context.Background()
	root := testsupport.TempDir(t)
	helper := filepath.Join(root, "helper")
	if out, e := exec.Command("go", "build", "-o", helper, "ur-backupos/cmd/urbackupos-pool-source").CombinedOutput(); e != nil {
		t.Fatalf("build helper: %v %s", e, out)
	}
	key, spool, vault := filepath.Join(root, "maintenance.key"), filepath.Join(root, "spool"), filepath.Join(root, "vault-key")
	store, e := state.Initialize(ctx, filepath.Join(root, "state"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { store.Close() })
	caller := state.LocalVaultCaller()
	seed := make([]byte, 4)
	rand.Read(seed)
	mark := hex.EncodeToString(seed)
	first, second, foreign := "pc-"+mark, "office_pc_"+mark, "foreign-"+mark
	for _, e := range []error{os.WriteFile(key, []byte(env.access+"\n"+env.secret+"\n"), 0o600), os.Mkdir(spool, 0o700), store.EnsureVault(ctx, caller, vault),
		store.CreateTarget(ctx, state.Target{ID: "pool-" + first, Kind: "s3"}), store.CreateTarget(ctx, state.Target{ID: "pool-" + second, Kind: "s3"}),
		store.CreateTarget(ctx, state.Target{ID: "pool-" + foreign, Kind: "s3"}), store.CreateSource(ctx, state.Source{ID: first, Kind: "linux"}),
		store.CreateSource(ctx, state.Source{ID: second, Kind: "linux"}), store.CreateSource(ctx, state.Source{ID: foreign, Kind: "linux"})} {
		if e != nil {
			t.Fatal(e)
		}
	}
	client := &poolsource.Client{Dir: spool, Endpoint: env.endpoint, VaultDir: vault}
	plan := func(source string) poolsource.Plan {
		return poolsource.Plan{SourceID: source, RepositoryID: "pool-" + source, RetentionDays: 1, QuotaBytes: 2_000_000_000}
	}
	run := func() (bool, string) {
		out, e := exec.Command(helper, "handle", spool, env.endpoint, env.caPath, key).CombinedOutput()
		status, _ := os.ReadFile(filepath.Join(spool, "status.json"))
		if text := string(out) + string(status); strings.Contains(text, env.access) || strings.Contains(text, env.secret) {
			t.Fatal("maintenance key in output or status")
		}
		return e == nil, string(status)
	}
	create := func(source string) rustfsiam.Result {
		t.Helper()
		for i := 0; i < 4; i++ {
			p, e := client.Advance(ctx, store, caller, plan(source), true)
			if e != nil {
				t.Fatal(e)
			}
			if p.Done {
				return p.Result
			}
			run()
		}
		_, status := run()
		t.Fatal("source not created: ", status)
		return rustfsiam.Result{}
	}
	keys := func(r rustfsiam.Result) s3AdapterlaufEnv {
		t.Helper()
		out := env
		out.bucket = r.Bucket
		for ref, into := range map[state.VaultReference]*string{r.AccessKey: &out.access, r.SecretKey: &out.secret} {
			if e := store.UseOwnerSecret(ctx, ref, filepath.Join(vault, "identity.txt"), func(reader io.Reader) error {
				data, e := io.ReadAll(reader)
				*into = string(data)
				return e
			}); e != nil {
				t.Fatal(e)
			}
		}
		return out
	}

	// An interrupted earlier run left the bucket without its retention rule.
	lock := map[string]string{"x-amz-bucket-object-lock-enabled": "true"}
	if got := s3Status(t, env, "PUT", "/"+rustfsiam.SourceBucket(first), nil, lock, nil); got != 200 {
		t.Fatal("prepare interrupted bucket: HTTP", got)
	}
	a := keys(create(first))

	// The first answer for the second source gets lost.
	if _, e = client.Advance(ctx, store, caller, plan(second), false); e != nil {
		t.Fatal(e)
	}
	if ok, status := run(); !ok {
		t.Fatal("helper failed: ", status)
	}
	if e = os.Remove(filepath.Join(spool, "answer.age")); e != nil {
		t.Fatal(e)
	}
	b := keys(create(second))
	if a.bucket == b.bucket || a.access == b.access || !strings.HasPrefix(b.bucket, "ubos-h-") {
		t.Fatal("sources share storage names")
	}

	admin, e := rustfsiam.NewAdmin(env.endpoint, env.caPath, []byte(env.access), []byte(env.secret), nil)
	if e != nil {
		t.Fatal(e)
	}
	users, e := admin.Users(ctx)
	if e != nil {
		t.Fatal(e)
	}
	for _, source := range []string{first, second} {
		n := 0
		for _, policy := range users {
			if policy == rustfsiam.PolicyName(source) {
				n++
			}
		}
		if quota, e := admin.BucketQuota(ctx, rustfsiam.SourceBucket(source)); e != nil || quota != 2_000_000_000 || n != 1 {
			t.Fatalf("%s: quota %d users %d %v", source, quota, n, e)
		}
	}

	// The server creates the repositories with the source's own keys. The
	// second bucket holds the key of an interrupted attempt, which stays.
	left := "/" + b.bucket + "/r1/keys/" + strings.Repeat("a", 64)
	// A bucket with a new quota answers 503 SlowDown for a few seconds; restic
	// repeats such requests itself.
	got := 503
	for end := time.Now().Add(time.Minute); got == 503 && time.Now().Before(end); time.Sleep(time.Second) {
		got = s3Status(t, b, "PUT", left, nil, nil, []byte("synthetic"))
	}
	if got != 200 {
		t.Fatal("prepare interrupted repository: HTTP", got)
	}
	runtime := filepath.Join(root, "repository-runtime")
	for _, directory := range []string{runtime, filepath.Join(runtime, "tmp")} {
		if e := os.Mkdir(directory, 0o700); e != nil {
			t.Fatal(e)
		}
	}
	for source, prefix := range map[string]string{first: "r1", second: "r2"} {
		password := state.VaultReference{ID: "password-" + source, Version: 1}
		if e := store.PutVaultSecret(ctx, caller, state.VaultSecret{ID: password.ID, SourceID: source, RepositoryID: "pool-" + source, Purpose: "restic-password"}, 0, []byte("synthetic-"+source)); e != nil {
			t.Fatal(e)
		}
		made := create(source)
		binding := native.Binding{Endpoint: made.Endpoint, CACertPath: env.caPath, Bucket: made.Bucket, Password: password, S3AccessKey: &made.AccessKey, S3SecretKey: &made.SecretKey}
		var results []native.CreatedRepository
		for range 2 {
			created, e := native.CreateObjectRepository(ctx, store, l.bin, runtime, filepath.Join(vault, "identity.txt"), binding)
			if e != nil || created.Prefix != prefix {
				t.Fatal(source, created, e)
			}
			results = append(results, created)
		}
		if results[0] != results[1] {
			t.Fatal("repeated call made another repository")
		}
		other := state.VaultReference{ID: password.ID, Version: 2}
		if e := store.PutVaultSecret(ctx, caller, state.VaultSecret{ID: other.ID, SourceID: source, RepositoryID: "pool-" + source, Purpose: "restic-password"}, 1, []byte("another")); e != nil {
			t.Fatal(e)
		}
		binding.Password = other
		if _, e := native.CreateObjectRepository(ctx, store, l.bin, runtime, filepath.Join(vault, "identity.txt"), binding); !errors.Is(e, native.ErrRepositoryExists) {
			t.Fatal("repository with another password adopted", e)
		}
	}
	if got := s3Status(t, b, "GET", left, nil, nil, nil); got != 200 {
		t.Fatal("interrupted attempt removed: HTTP", got)
	}
	if got := s3Status(t, a, "GET", "/"+b.bucket+"/r2/config", nil, nil, nil); got != 403 {
		t.Fatal("source reads another bucket: HTTP", got)
	}
	if got := s3Status(t, a, "PUT", "/"+b.bucket+"/data/x", nil, nil, []byte("x")); got != 403 {
		t.Fatal("source writes another bucket: HTTP", got)
	}

	// A bucket with data under the derived name is never adopted.
	path := "/" + rustfsiam.SourceBucket(foreign)
	if got := s3Status(t, env, "PUT", path, nil, lock, nil); got != 200 {
		t.Fatal("prepare foreign bucket: HTTP", got)
	}
	if got := s3Status(t, env, "PUT", path+"/data", nil, nil, []byte("synthetic")); got != 200 {
		t.Fatal("prepare foreign object: HTTP", got)
	}
	if _, e = client.Advance(ctx, store, caller, plan(foreign), false); e != nil {
		t.Fatal(e)
	}
	if ok, status := run(); ok || !strings.Contains(status, "already exists") {
		t.Fatal("foreign bucket adopted: ", status)
	}
	t.Log("pool source helper: two sources, resumed bucket, lost answer, own-bucket keys, hard quota, foreign bucket refused")
}
