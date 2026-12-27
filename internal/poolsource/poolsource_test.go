package poolsource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ur-backupos/internal/restic"
	"ur-backupos/internal/rustfsiam"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

const (
	testEndpoint = "https://127.0.0.1:9120"
	rootSecret   = "synthetic-root-secret"
)

// fakeEngine answers the admin calls from memory. From call failAt on it
// fails: once or for good, before or after the change took effect. Its error
// text quotes every key it knows.
type fakeEngine struct {
	mu                        sync.Mutex
	calls, failAt             int
	forGood, applied          bool
	policies                  map[string]json.RawMessage
	users, bound              map[string]string
	quota                     map[string]uint64
	buckets                   map[string]int
	everSecret                []string
	userBeforeQuota, replaced bool
	offline                   int
}

func newFakeEngine() *fakeEngine {
	return &fakeEngine{policies: map[string]json.RawMessage{}, users: map[string]string{}, bound: map[string]string{}, quota: map[string]uint64{}, buckets: map[string]int{}}
}

func (f *fakeEngine) fails() bool {
	f.calls++
	return f.failAt > 0 && (f.calls == f.failAt || f.forGood && f.calls > f.failAt)
}

func (f *fakeEngine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fail := f.fails()
	if fail && !f.applied {
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, "secret "+rootSecret+" "+strings.Join(f.everSecret, " "))
		return
	}
	var out any
	q := r.URL.Query()
	body, _ := io.ReadAll(r.Body)
	op := strings.TrimPrefix(r.URL.Path, "/rustfs/admin/v3/")
	bucket, isQuota := strings.CutPrefix(op, "quota/")
	switch {
	case isQuota && r.Method == http.MethodGet:
		out = map[string]uint64{"quota": f.quota[bucket]}
	case isQuota && r.Method == http.MethodPut:
		var in struct{ Quota uint64 }
		json.Unmarshal(body, &in)
		f.quota[bucket] = in.Quota
	case op == "info":
		out = map[string]any{"info": map[string]any{"backend": map[string]any{"onlineDisks": 8 - f.offline, "offlineDisks": f.offline, "unknownDisks": 0}}}
	case op == "list-canned-policies":
		out = f.policies
	case op == "add-canned-policy":
		f.policies[q.Get("name")] = body
	case op == "list-users":
		users := map[string]map[string]string{}
		for k := range f.users {
			users[k] = map[string]string{"policyName": f.bound[k], "status": "enabled"}
		}
		out = users
	case op == "add-user":
		var in struct{ SecretKey string }
		json.Unmarshal(body, &in)
		f.users[q.Get("accessKey")] = in.SecretKey
		f.everSecret = append(f.everSecret, q.Get("accessKey"), in.SecretKey)
		f.userBeforeQuota = f.userBeforeQuota || len(f.quota) == 0
	case op == "remove-user":
		delete(f.users, q.Get("accessKey"))
		delete(f.bound, q.Get("accessKey"))
		f.replaced = true
	case op == "set-user-or-group-policy":
		f.bound[q.Get("userOrGroup")] = q.Get("policyName")
	case op == "user-info":
		out = map[string]string{"policyName": f.bound[q.Get("accessKey")], "status": "enabled"}
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if fail {
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, "secret "+rootSecret+" "+strings.Join(f.everSecret, " "))
		return
	}
	json.NewEncoder(w).Encode(out)
}

func (f *fakeEngine) bucket(_ context.Context, _, _ string, _, _ []byte, bucket string, c restic.S3ObjectLockContract, requireEmpty bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	fail := f.fails()
	quoted := errors.New("engine quoted " + rootSecret)
	if fail && !f.applied {
		return quoted
	}
	if days, ok := f.buckets[bucket]; ok && days != c.Days {
		return restic.ErrS3BucketLock
	}
	f.buckets[bucket] = c.Days
	if fail {
		return quoted
	}
	return nil
}

type fixture struct {
	t      *testing.T
	engine *fakeEngine
	store  *state.Store
	helper Helper
	client *Client
	log    bytes.Buffer
	seen   []string // every status and log text of the run
	plan   Plan
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	root := testsupport.TempDir(t)
	store, err := state.Initialize(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Skip("native state unsupported:", err)
	}
	t.Cleanup(func() { store.Close() })
	spool, vault := filepath.Join(root, "spool"), filepath.Join(root, "vault-key")
	for _, err := range []error{os.Mkdir(spool, 0o700), store.EnsureVault(ctx, state.LocalVaultCaller(), vault),
		store.CreateSource(ctx, state.Source{ID: "office_pc", Kind: "linux"}), store.CreateSource(ctx, state.Source{ID: "other", Kind: "linux"}),
		store.CreateTarget(ctx, state.Target{ID: "pool", Kind: "s3"}), store.CreateTarget(ctx, state.Target{ID: "pool2", Kind: "s3"})} {
		if err != nil {
			t.Fatal(err)
		}
	}
	f := &fixture{t: t, engine: newFakeEngine(), store: store, plan: Plan{SourceID: "office_pc", RepositoryID: "pool", RetentionDays: 14, QuotaBytes: 5_000_000_000}}
	srv := httptest.NewTLSServer(f.engine)
	t.Cleanup(srv.Close)
	f.helper = Helper{Dir: spool, Endpoint: testEndpoint, CAPath: "/unused", Log: &f.log, Connect: func() (rustfsiam.Provisioner, error) {
		admin, err := rustfsiam.NewAdmin(srv.URL, "", []byte("root"), []byte(rootSecret), srv.Client())
		return rustfsiam.Provisioner{Admin: admin, MaintenanceAccess: []byte("root"), MaintenanceSecret: []byte(rootSecret), BucketEnsure: f.engine.bucket}, err
	}}
	f.client = &Client{Dir: spool, Endpoint: testEndpoint, VaultDir: vault}
	return f
}

func (f *fixture) handle() bool {
	ok := f.helper.Handle(context.Background())
	data, _ := os.ReadFile(filepath.Join(f.helper.Dir, statusFile))
	f.seen = append(f.seen, string(data), f.log.String())
	return ok
}

func (f *fixture) advance(store rustfsiam.Store, retry bool) (Progress, error) {
	return f.client.Advance(context.Background(), store, state.LocalVaultCaller(), f.plan, retry)
}

// finish drives both sides without further faults and checks the outcome.
func (f *fixture) finish() {
	f.t.Helper()
	var p Progress
	var err error
	for i := 0; i < 8 && !p.Done; i++ {
		if p, err = f.advance(f.store, true); err != nil {
			f.t.Fatal(err)
		}
		if !p.Done {
			f.handle()
		}
	}
	if !p.Done {
		f.t.Fatalf("not finished: %+v, status %v", p, f.seen[len(f.seen)-2])
	}
	f.check(p)
}

func (f *fixture) secret(ref state.VaultReference) string {
	f.t.Helper()
	var out string
	if err := f.store.UseOwnerSecret(context.Background(), ref, filepath.Join(f.client.VaultDir, "identity.txt"), func(r io.Reader) error {
		data, err := io.ReadAll(r)
		out = string(data)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f *fixture) check(p Progress) {
	f.t.Helper()
	bucket := rustfsiam.SourceBucket(f.plan.SourceID)
	access, secret := f.secret(p.Result.AccessKey), f.secret(p.Result.SecretKey)
	e := f.engine
	if len(e.users) != 1 || e.users[access] != secret || e.bound[access] != p.Result.Policy || p.Result.Bucket != bucket {
		f.t.Fatalf("vault keys do not match the one engine user (%d users)", len(e.users))
	}
	if len(e.buckets) != 1 || e.buckets[bucket] != 14 || e.quota[bucket] != f.plan.QuotaBytes || len(e.policies) != 1 || e.userBeforeQuota {
		f.t.Fatalf("engine state: buckets %v quota %v policies %d userBeforeQuota %v", e.buckets, e.quota, len(e.policies), e.userBeforeQuota)
	}
	if _, err := os.Lstat(filepath.Join(f.client.Dir, answerFile)); !errors.Is(err, os.ErrNotExist) {
		f.t.Fatal("answer left in the spool")
	}
	f.noKeys()
}

// noKeys looks for every key in status, log and all spool files.
func (f *fixture) noKeys() {
	f.t.Helper()
	texts := append([]string(nil), f.seen...)
	entries, err := os.ReadDir(f.client.Dir)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(f.client.Dir, entry.Name()))
		if err != nil {
			f.t.Fatal(err)
		}
		texts = append(texts, string(data))
	}
	for _, text := range texts {
		for _, key := range append([]string{rootSecret}, f.engine.everSecret...) {
			if strings.Contains(text, key) {
				f.t.Fatalf("a key appears in the spool or log (%d bytes)", len(text))
			}
		}
	}
}

func TestSourceIsCreatedOnceAndRepeatable(t *testing.T) {
	f := newFixture(t)
	f.finish()
	calls := f.engine.calls
	p, err := f.advance(f.store, true)
	if err != nil || !p.Done {
		t.Fatalf("repeat: %+v %v", p, err)
	}
	f.check(p)
	// A replayed finished request changes nothing either.
	if !f.handle() || f.engine.calls != calls || f.engine.replaced {
		t.Fatal("repeat reached the engine")
	}
}

func TestResumeAfterEveryEngineStep(t *testing.T) {
	probe := newFixture(t)
	probe.finish()
	total := probe.engine.calls
	if total < 10 {
		t.Fatalf("only %d engine calls", total)
	}
	for _, mode := range []struct {
		name             string
		applied, forGood bool
	}{{"refused", false, false}, {"answer lost", true, false}, {"engine gone", false, true}, {"engine gone after change", true, true}} {
		for at := 1; at <= total; at++ {
			t.Run(fmt.Sprintf("%s/%d", mode.name, at), func(t *testing.T) {
				f := newFixture(t)
				f.engine.failAt, f.engine.applied, f.engine.forGood = at, mode.applied, mode.forGood
				if _, err := f.advance(f.store, false); err != nil {
					t.Fatal(err)
				}
				if f.handle() {
					t.Fatal("fault not reported")
				}
				if p, err := f.advance(f.store, false); err != nil || p.Done || (!p.Failed && p.Step == "") {
					t.Fatalf("after the fault: %+v %v", p, err)
				}
				f.noKeys()
				f.engine.failAt = 0
				f.finish()
			})
		}
	}
}

// faultyVault fails one of the vault writes.
type faultyVault struct {
	*state.Store
	failAt, puts int
}

func (v *faultyVault) PutVaultSecret(ctx context.Context, c state.VaultCaller, s state.VaultSecret, expected int, value []byte) error {
	v.puts++
	if v.puts == v.failAt {
		return errors.New("interrupted")
	}
	return v.Store.PutVaultSecret(ctx, c, s, expected, value)
}

func TestResumeWhileTheVaultTakesTheKeys(t *testing.T) {
	for at := 1; at <= 2; at++ {
		for _, lost := range []bool{false, true} {
			t.Run(fmt.Sprintf("write %d lost %v", at, lost), func(t *testing.T) {
				f := newFixture(t)
				if _, err := f.advance(f.store, false); err != nil {
					t.Fatal(err)
				}
				if !f.handle() {
					t.Fatal("helper failed")
				}
				if _, err := f.advance(&faultyVault{Store: f.store, failAt: at}, false); err == nil {
					t.Fatal("interrupted vault write not reported")
				}
				if lost {
					if err := os.Remove(filepath.Join(f.client.Dir, answerFile)); err != nil {
						t.Fatal(err)
					}
				}
				f.finish()
				if f.engine.replaced != lost {
					t.Fatalf("user replaced %v, want %v", f.engine.replaced, lost)
				}
			})
		}
	}
}

func TestLostOrForeignAnswerReplacesTheUser(t *testing.T) {
	for name, damage := range map[string]func(*fixture, string){
		"lost":      func(f *fixture, path string) { os.Remove(path) },
		"truncated": func(f *fixture, path string) { os.WriteFile(path, []byte("age"), 0o600) },
		"link": func(f *fixture, path string) {
			os.Rename(path, path+".moved")
			os.Symlink(path+".moved", path)
		},
		"other request": func(f *fixture, path string) {
			// A valid answer of an earlier request must not be taken.
			var r request
			if readJSON(f.client.Dir, requestFile, &r) != nil {
				f.t.Fatal("request unreadable")
			}
			r.ID = strings.Repeat("ab", 16)
			writeJSON(f.client.Dir, requestFile, r, 0o600)
			writeJSON(f.client.Dir, statusFile, status{State: StateDone, Step: "done", ID: r.ID, At: time.Now().UTC()}, 0o644)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			if _, err := f.advance(f.store, false); err != nil {
				t.Fatal(err)
			}
			if !f.handle() {
				t.Fatal("helper failed")
			}
			old := f.engine.everSecret[0]
			damage(f, filepath.Join(f.client.Dir, answerFile))
			f.finish()
			if _, still := f.engine.users[old]; still || !f.engine.replaced {
				t.Fatal("user with lost keys still exists")
			}
		})
	}
}

func TestMissingVaultKeyIsNoLostAnswer(t *testing.T) {
	f := newFixture(t)
	if _, err := f.advance(f.store, false); err != nil {
		t.Fatal(err)
	}
	f.handle()
	key := filepath.Join(f.client.VaultDir, "identity.txt")
	if err := os.Rename(key, key+".away"); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(f.client.Dir, requestFile))
	if _, err := f.advance(f.store, true); err == nil {
		t.Fatal("missing vault key accepted")
	}
	after, _ := os.ReadFile(filepath.Join(f.client.Dir, requestFile))
	if !bytes.Equal(before, after) {
		t.Fatal("missing vault key triggered a new request")
	}
}

func TestSilentHelperIsRetriedOnlyAfterItsTimeLimit(t *testing.T) {
	f := newFixture(t)
	for i := 0; i < 2; i++ {
		if p, err := f.advance(f.store, true); err != nil || p.Done || p.Failed || p.Step != "start" {
			t.Fatalf("%+v %v", p, err)
		}
	}
	first, _ := os.ReadFile(filepath.Join(f.client.Dir, requestFile))
	plan := f.plan
	f.plan.SourceID = "other"
	if _, err := f.advance(f.store, true); !errors.Is(err, ErrBusy) {
		t.Fatalf("second source during a run: %v", err)
	}
	f.plan = plan
	f.client.Now = func() time.Time { return time.Now().Add(2 * staleAfter) }
	if _, err := f.advance(f.store, false); err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(filepath.Join(f.client.Dir, requestFile))
	if bytes.Equal(first, second) {
		t.Fatal("interrupted request not repeated")
	}
}

func TestHelperRefusesWrongRequests(t *testing.T) {
	f := newFixture(t)
	if _, err := f.advance(f.store, false); err != nil {
		t.Fatal(err)
	}
	var good request
	if err := readJSON(f.client.Dir, requestFile, &good); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*request){
		"format":           func(r *request) { r.Format = 2 },
		"id":               func(r *request) { r.ID = "../../x" },
		"source path":      func(r *request) { r.SourceID = "../other" },
		"source too long":  func(r *request) { r.SourceID = strings.Repeat("a", 60) },
		"repository":       func(r *request) { r.RepositoryID = "Pool 1" },
		"no lock":          func(r *request) { r.RetentionDays = 0 },
		"lock for decades": func(r *request) { r.RetentionDays = 3650 },
		"no quota":         func(r *request) { r.QuotaBytes = 0 },
		"huge quota":       func(r *request) { r.QuotaBytes = rustfsiam.MaxBucketQuota + 1 },
		"recipient":        func(r *request) { r.Recipient = "age1invalid" },
	} {
		r := good
		change(&r)
		if err := writeJSON(f.client.Dir, requestFile, r, 0o600); err != nil {
			t.Fatal(err)
		}
		if f.handle() {
			t.Errorf("%s accepted", name)
		}
	}
	for name, raw := range map[string]string{"unknown field": `{"format":1,"s3_bucket":"foreign"}`, "no JSON": "x", "too large": strings.Repeat(" ", maxFile+1)} {
		if err := os.WriteFile(filepath.Join(f.client.Dir, requestFile), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if f.handle() {
			t.Errorf("%s accepted", name)
		}
	}
	path := filepath.Join(f.client.Dir, requestFile)
	os.Remove(path)
	if err := os.Symlink(filepath.Join(f.client.VaultDir, "identity.txt"), path); err != nil {
		t.Fatal(err)
	}
	if f.handle() {
		t.Error("linked request accepted")
	}
	if f.engine.calls != 0 {
		t.Fatalf("refused requests reached the engine %d times", f.engine.calls)
	}
}

func TestExistingStorageIsCheckedNeverReplaced(t *testing.T) {
	for name, prepare := range map[string]func(*fixture){
		"foreign policy": func(f *fixture) { f.engine.policies["ubos-src-office_pc"] = json.RawMessage(`{"Statement":[]}`) },
		"other lock":     func(f *fixture) { f.engine.buckets[rustfsiam.SourceBucket("office_pc")] = 30 },
		"other quota":    func(f *fixture) { f.engine.quota[rustfsiam.SourceBucket("office_pc")] = 7_000_000_000 },
		"too many sources": func(f *fixture) {
			for i := 0; i < rustfsiam.MaxPoolSources; i++ {
				f.engine.policies[fmt.Sprintf("ubos-src-s%d", i)] = json.RawMessage(`{}`)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			prepare(f)
			policies := len(f.engine.policies)
			if _, err := f.advance(f.store, false); err != nil {
				t.Fatal(err)
			}
			if f.handle() {
				t.Fatal("accepted")
			}
			p, err := f.advance(f.store, false)
			if err != nil || !p.Failed || p.Reason == "" || len(f.engine.users) != 0 || len(f.engine.policies) != policies {
				t.Fatalf("%+v %v users %d", p, err, len(f.engine.users))
			}
		})
	}
}

func TestExistingUserIsKeptWithoutReplace(t *testing.T) {
	f := newFixture(t)
	f.finish()
	r := request{Format: format, ID: strings.Repeat("cd", 16), SourceID: "office_pc", RepositoryID: "pool", RetentionDays: 14, QuotaBytes: 5_000_000_000}
	var last request
	if readJSON(f.client.Dir, requestFile, &last) != nil {
		t.Fatal("request unreadable")
	}
	r.Recipient = last.Recipient
	if err := writeJSON(f.client.Dir, requestFile, r, 0o600); err != nil {
		t.Fatal(err)
	}
	if f.handle() || len(f.engine.users) != 1 || f.engine.replaced {
		t.Fatal("user of a finished source was touched")
	}
}

func TestClientRefusesWrongPlans(t *testing.T) {
	f := newFixture(t)
	good := f.plan
	for name, change := range map[string]func(*Plan){
		"unknown source": func(p *Plan) { p.SourceID = "nobody" },
		"unknown target": func(p *Plan) { p.RepositoryID = "nowhere" },
		"no quota":       func(p *Plan) { p.QuotaBytes = 0 },
		"no lock":        func(p *Plan) { p.RetentionDays = 0 },
	} {
		f.plan = good
		change(&f.plan)
		if _, err := f.advance(f.store, false); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := os.Lstat(filepath.Join(f.client.Dir, requestFile)); err == nil {
		t.Fatal("refused plan left a request")
	}
	f.plan = good
	f.finish()
	before := f.engine.calls
	first := f.plan
	f.plan.SourceID = "other"
	if _, err := f.advance(f.store, false); err == nil || !strings.Contains(err.Error(), "another source") {
		t.Fatalf("second source accepted for the same target: %v", err)
	}
	if f.handle(); f.engine.calls != before {
		t.Fatal("refused source reached the engine")
	}
	f.plan = first
	// The keys belong to one target; another one must not reuse them.
	f.plan.RepositoryID = "pool2"
	if _, err := f.advance(f.store, false); err == nil {
		t.Fatal("source accepted for a second target")
	}
}

// The engine refuses a new bucket while a disk is missing, but keeps traces of
// the attempt that make the name unusable for good. The helper must not try.
func TestNewSourceWaitsForAllDisks(t *testing.T) {
	f := newFixture(t)
	f.engine.offline = 1
	if _, err := f.advance(f.store, false); err != nil {
		t.Fatal(err)
	}
	if f.handle() {
		t.Fatal("a new source was created while a disk is missing")
	}
	if len(f.engine.buckets) != 0 || len(f.engine.policies) != 0 || len(f.engine.users) != 0 {
		t.Fatal("engine changed", f.engine.buckets)
	}
	if status := f.seen[len(f.seen)-2]; !strings.Contains(status, "disks") {
		t.Fatal("reason missing:", status)
	}
	f.engine.offline = 0
	f.finish()
	// An existing source can still renew its user.
	f.engine.offline = 2
	p, err := f.helper.Connect()
	if err != nil {
		t.Fatal(err)
	}
	keys, err := p.EnsureStorage(context.Background(), rustfsiam.StorageSpec{SourceID: f.plan.SourceID, Endpoint: testEndpoint, CACertPath: "/unused", RetentionDays: f.plan.RetentionDays, QuotaBytes: f.plan.QuotaBytes, ReplaceUser: true}, func(string) {})
	if err != nil {
		t.Fatal("existing source refused:", err)
	}
	keys.Clear()
}
