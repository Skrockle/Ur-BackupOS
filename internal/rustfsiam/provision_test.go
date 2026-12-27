package rustfsiam

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"ur-backupos/internal/objectrepo"
	"ur-backupos/internal/restic"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

// fakeEngine is a minimal RustFS admin API: it records every call and keeps
// policies, users and bindings in memory.
type fakeEngine struct {
	mu       sync.Mutex
	calls    []string
	policies map[string]string
	users    map[string]string // access key -> secret
	bound    map[string]string // access key -> policy
	failOp   string
}

func newFakeEngine(t *testing.T) (*fakeEngine, *httptest.Server) {
	f := &fakeEngine{policies: map[string]string{}, users: map[string]string{}, bound: map[string]string{}}
	srv := httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeEngine) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	op := strings.TrimPrefix(r.URL.Path, adminPrefix+"/")
	f.calls = append(f.calls, r.Method+" "+op)
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=root/") {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if op == f.failOp {
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, "boom")
		return
	}
	q := r.URL.Query()
	body, _ := io.ReadAll(r.Body)
	switch r.Method + " " + op {
	case "GET list-canned-policies":
		out := map[string]json.RawMessage{}
		for k, v := range f.policies {
			out[k] = json.RawMessage(v)
		}
		json.NewEncoder(w).Encode(out)
	case "PUT add-canned-policy":
		f.policies[q.Get("name")] = string(body)
	case "DELETE remove-canned-policy":
		delete(f.policies, q.Get("name"))
	case "GET list-users":
		out := map[string]any{}
		for k := range f.users {
			out[k] = map[string]string{"status": "enabled"}
		}
		json.NewEncoder(w).Encode(out)
	case "PUT add-user":
		var in struct{ SecretKey, Status string }
		if json.Unmarshal(body, &in) != nil || in.Status != "enabled" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.users[q.Get("accessKey")] = in.SecretKey
	case "DELETE remove-user":
		delete(f.users, q.Get("accessKey"))
		delete(f.bound, q.Get("accessKey"))
	case "PUT set-user-or-group-policy":
		if q.Get("isGroup") != "false" || f.users[q.Get("userOrGroup")] == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.bound[q.Get("userOrGroup")] = q.Get("policyName")
	case "GET user-info":
		json.NewEncoder(w).Encode(map[string]string{"policyName": f.bound[q.Get("accessKey")], "status": "enabled"})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func testStore(t *testing.T) *state.Store {
	t.Helper()
	root := testsupport.TempDir(t)
	ctx := context.Background()
	st, err := state.Initialize(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Skip("native state unsupported:", err)
	}
	t.Cleanup(func() { st.Close() })
	keys := filepath.Join(root, "keys")
	for _, e := range []error{st.CreateSource(ctx, state.Source{ID: "buildhost", Kind: "linux"}), st.CreateTarget(ctx, state.Target{ID: "pool", Kind: "s3"}), st.CreateTarget(ctx, state.Target{ID: "local", Kind: "local"}), secrets.InitializeIdentity(keys)} {
		if e != nil {
			t.Fatal(e)
		}
	}
	if err := st.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(keys, "recipient.txt")); err != nil {
		t.Fatal(err)
	}
	return st
}

func request() Request {
	return Request{SourceID: "buildhost", RepositoryID: "pool", Endpoint: "https://127.0.0.1:9120", CACertPath: "/unused", Bucket: "ubos-buildhost", ObjectLock: restic.S3ObjectLockContract{Mode: "COMPLIANCE", Days: 14}}
}

func provisioner(t *testing.T, srv *httptest.Server, buckets *[]string) Provisioner {
	t.Helper()
	admin, err := NewAdmin(srv.URL, "", []byte("root"), []byte("rootsecret"), srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	return Provisioner{Admin: admin, MaintenanceAccess: []byte("root"), MaintenanceSecret: []byte("rootsecret"),
		BucketProvision: func(_ context.Context, endpoint, _ string, access, _ []byte, bucket string, c restic.S3ObjectLockContract) error {
			if string(access) != "root" || c.Mode != "COMPLIANCE" || c.Days != 14 {
				t.Errorf("bucket step got %s %s %+v", endpoint, access, c)
			}
			*buckets = append(*buckets, bucket)
			return nil
		}}
}

func TestProvisionCreatesScopedUserAndStoresOnlyReferences(t *testing.T) {
	st := testStore(t)
	f, srv := newFakeEngine(t)
	var buckets []string
	res, err := provisioner(t, srv, &buckets).Provision(context.Background(), st, request())
	if err != nil {
		t.Fatal(err)
	}
	if len(buckets) != 1 || buckets[0] != "ubos-buildhost" {
		t.Fatalf("bucket step %v", buckets)
	}
	if len(f.users) != 1 {
		t.Fatalf("users %v", f.users)
	}
	var access, secret string
	for k, v := range f.users {
		access, secret = k, v
	}
	if !strings.HasPrefix(access, "ubos") || len(access) != 20 || len(secret) != 40 || f.bound[access] != "ubos-src-buildhost" {
		t.Fatalf("user %q secret len %d bound %q", access, len(secret), f.bound[access])
	}
	var doc struct {
		Statement []struct{ Action, Resource []string }
	}
	if err := json.Unmarshal([]byte(f.policies["ubos-src-buildhost"]), &doc); err != nil || len(doc.Statement) != 3 {
		t.Fatalf("policy %s", f.policies["ubos-src-buildhost"])
	}
	if got := doc.Statement[2].Resource[0]; got != "arn:aws:s3:::ubos-buildhost/locks/*" {
		t.Fatalf("delete scope %s", got)
	}
	out, _ := json.Marshal(res)
	if strings.Contains(string(out), access) || strings.Contains(string(out), secret) {
		t.Fatalf("result leaks a key: %s", out)
	}
	if res.AccessKey != (state.VaultReference{ID: "s3-ak-buildhost", Version: 1}) || res.SecretKey != (state.VaultReference{ID: "s3-sk-buildhost", Version: 1}) {
		t.Fatalf("references %+v %+v", res.AccessKey, res.SecretKey)
	}
	vault, err := st.ListVault(context.Background(), state.LocalVaultCaller())
	if err != nil || len(vault) != 2 {
		t.Fatalf("vault %v %v", vault, err)
	}
	for _, s := range vault {
		if s.SourceID != "buildhost" || s.RepositoryID != "pool" || (s.Purpose != "s3-access-key" && s.Purpose != "s3-secret-key") {
			t.Fatalf("vault entry %+v", s)
		}
	}
	// A second run for the same source is refused before any engine call.
	before := len(f.calls)
	if _, err := provisioner(t, srv, &buckets).Provision(context.Background(), st, request()); err == nil {
		t.Fatal("second provisioning accepted")
	}
	if len(f.calls) != before || len(buckets) != 1 {
		t.Fatalf("second run touched the engine: %v", f.calls[before:])
	}
}

func TestProvisionRollsBackUserAndPolicyOnFailure(t *testing.T) {
	st := testStore(t)
	f, srv := newFakeEngine(t)
	f.failOp = "set-user-or-group-policy"
	var buckets []string
	if _, err := provisioner(t, srv, &buckets).Provision(context.Background(), st, request()); err == nil {
		t.Fatal("failure not reported")
	}
	if len(f.users) != 0 || len(f.policies) != 0 {
		t.Fatalf("left behind users %v policies %v", f.users, f.policies)
	}
	if vault, _ := st.ListVault(context.Background(), state.LocalVaultCaller()); len(vault) != 0 {
		t.Fatalf("vault written on failure: %v", vault)
	}
}

func TestProvisionRefusesExistingPolicyAndWrongTarget(t *testing.T) {
	st := testStore(t)
	f, srv := newFakeEngine(t)
	f.policies["ubos-src-buildhost"] = `{}`
	var buckets []string
	if _, err := provisioner(t, srv, &buckets).Provision(context.Background(), st, request()); err == nil || len(buckets) != 0 {
		t.Fatalf("existing policy: err %v buckets %v", err, buckets)
	}
	r := request()
	r.RepositoryID = "local"
	if _, err := provisioner(t, srv, &buckets).Provision(context.Background(), st, r); err == nil {
		t.Fatal("non-S3 target accepted")
	}
	r = request()
	r.ObjectLock.Mode = "GOVERNANCE"
	if _, err := provisioner(t, srv, &buckets).Provision(context.Background(), st, r); err == nil {
		t.Fatal("GOVERNANCE accepted")
	}
	if len(f.users) != 0 || len(buckets) != 0 {
		t.Fatal("refused request changed the engine")
	}
}

func TestSourcePolicyScopesPrefix(t *testing.T) {
	doc := string(SourcePolicy("b", "src-a"))
	for _, want := range []string{`"arn:aws:s3:::b/src-a/*"`, `"arn:aws:s3:::b/src-a/locks/*"`, `"s3:GetBucketObjectLockConfiguration"`} {
		if !strings.Contains(doc, want) {
			t.Fatalf("policy %s lacks %s", doc, want)
		}
	}
	if strings.Contains(doc, `"arn:aws:s3:::b/*"`) || strings.Contains(doc, "DeleteBucket") || strings.Contains(doc, "PutBucket") {
		t.Fatalf("policy too wide: %s", doc)
	}
}

// The console creates a repository below one of the fixed prefixes. Its locks
// must be removable, everything else in the bucket stays append-only.
func TestSourcePolicyReleasesOnlyLocksOfCreatedRepositories(t *testing.T) {
	var doc struct {
		Statement []struct{ Action, Resource []string }
	}
	if e := json.Unmarshal(SourcePolicy("b", ""), &doc); e != nil {
		t.Fatal(e)
	}
	want := []string{"arn:aws:s3:::b/locks/*"}
	for _, prefix := range objectrepo.CreatedPrefixes() {
		want = append(want, "arn:aws:s3:::b/"+prefix+"/locks/*")
	}
	if len(want) != 6 || !slices.Equal(doc.Statement[2].Resource, want) {
		t.Fatal(doc.Statement[2].Resource)
	}
	for _, s := range doc.Statement[:2] {
		if slices.Contains(s.Action, "s3:DeleteObject") {
			t.Fatal("delete outside the locks")
		}
	}
}
