package server

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/agentsetup"
	"ur-backupos/internal/pki"
	"ur-backupos/internal/poolsource"
	"ur-backupos/internal/privatefs"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/rustfsiam"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
)

type computerFixture struct {
	*planFixture
	setup      ComputerSetup
	stopAfter  string // the named step works, but its answer is lost
	reason     string
	buckets    int
	passwords  []string
	issuer     *pki.Intermediate
	roots      *x509.CertPool
	repository int
}

var errLost = errors.New("answer lost")

func newComputerFixture(t *testing.T) *computerFixture {
	t.Helper()
	f := &computerFixture{planFixture: newPlanFixture(t)}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	base := filepath.Dir(f.cfg.StateDir)
	at := func(name string) string { return filepath.Join(base, name) }
	f.cfg.AgentPlans.Setup = &PoolSetup{SpoolDirectory: at("spool"), Endpoint: "https://127.0.0.1:9120", CACertPath: f.cfg.ClientCAFile, RecoveryRecipient: at("recovery/recipient.txt")}
	for _, name := range []string{"offline", "appliance", "computer", "recovery"} {
		must(secrets.InitializeIdentity(at(name)))
	}
	must(pki.InitializeRoot(at("root"), at("offline/recipient.txt")))
	must(pki.CreateIntermediateRequest(at("inter-request"), at("appliance/recipient.txt")))
	must(pki.IssueIntermediate(at("root"), at("offline/identity.txt"), at("inter-request/request.pem"), at("inter")))
	ca, err := os.ReadFile(at("root/ca.pem"))
	must(err)
	f.roots = x509.NewCertPool()
	f.roots.AppendCertsFromPEM(ca)
	f.issuer, err = pki.LoadIntermediate(at("inter-request"), at("appliance/identity.txt"), at("inter/intermediate.pem"), f.roots, time.Now())
	must(err)
	f.setup = ComputerSetup{Format: 1, Name: "laptop", Platform: "linux", Request: computerRequest(t, at("request"), at("computer/recipient.txt"), f.recipient), SourcePath: "/home/data", RetentionDays: 14, QuotaBytes: 500_000_000_000, Hour: 2, Minute: 30, Zone: "Europe/Berlin"}
	return f
}

// computerRequest is the block that the computer's administrator pastes.
func computerRequest(t *testing.T, dir, recipientFile, recipient string) string {
	t.Helper()
	if err := pki.CreateRequest(dir, recipientFile); err != nil {
		t.Fatal(err)
	}
	files, err := privatefs.ReadBundle(dir, "client-request-v1", []string{"request.pem", "client-key.age"})
	if err != nil {
		t.Fatal(err)
	}
	block, err := agentsetup.Request{Format: 1, CSR: string(files["request.pem"]), Recipient: recipient}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return block
}

// owner is a new process: nothing but the stored state carries over.
func (f *computerFixture) owner() *computerSetupOwner {
	plans := newAgentPlanOwner(f.cfg, f.store, nil, &planServices{})
	plans.initialize, plans.tools = modelInitialize, noTools
	o := newComputerSetupOwner(f.cfg, f.store, plans, f.issuer, f.roots)
	o.poll = time.Millisecond
	lost := func(step string) error {
		if f.stopAfter == step {
			f.stopAfter = ""
			return errLost
		}
		return nil
	}
	o.storage = func(ctx context.Context, caller state.VaultCaller, p poolsource.Plan, retry bool) (poolsource.Progress, error) {
		if f.reason != "" {
			return poolsource.Progress{Failed: true, Reason: f.reason}, nil
		}
		if err := rustfsiam.Registered(ctx, f.store, p.SourceID, p.RepositoryID); err != nil {
			return poolsource.Progress{}, err
		}
		refs, complete, err := rustfsiam.SourceKeyReferences(ctx, f.store, caller, p.SourceID, p.RepositoryID)
		if err != nil {
			return poolsource.Progress{}, err
		}
		if !complete {
			f.buckets++
			for id, purpose := range map[string]string{rustfsiam.AccessKeySecretID(p.SourceID): "s3-access-key", rustfsiam.SecretKeySecretID(p.SourceID): "s3-secret-key"} {
				if err := f.store.PutVaultSecret(ctx, caller, state.VaultSecret{ID: id, SourceID: p.SourceID, RepositoryID: p.RepositoryID, Purpose: purpose}, 0, []byte("synthetic")); err != nil {
					return poolsource.Progress{}, err
				}
			}
			return poolsource.Progress{Step: "start"}, lost("storage")
		}
		return poolsource.Progress{Done: true, Result: rustfsiam.Result{Endpoint: f.cfg.AgentPlans.Setup.Endpoint, Bucket: rustfsiam.SourceBucket(p.SourceID), AccessKey: refs.Access, SecretKey: refs.Secret}}, nil
	}
	o.repository = func(ctx context.Context, b native.Binding) (native.CreatedRepository, error) {
		f.repository++
		if err := f.store.UseOwnerSecret(ctx, b.Password, f.cfg.AgentPlans.VaultIdentity, func(r io.Reader) error {
			data, err := io.ReadAll(r)
			f.passwords = append(f.passwords, string(data))
			return err
		}); err != nil {
			return native.CreatedRepository{}, err
		}
		return native.CreatedRepository{Prefix: "r1", NativeRepositoryID: strings.Repeat("1", 64), NativeConfigSHA256: strings.Repeat("2", 64)}, lost("repository")
	}
	return o
}

func (f *computerFixture) wait(t *testing.T, o *computerSetupOwner) ComputerStatus {
	t.Helper()
	o.work.Wait()
	all, err := o.status()
	if err != nil || len(all) != 1 || all[0].Running {
		t.Fatal(all, err)
	}
	return all[0]
}

// Whatever step loses its answer, the setup continues in a new process and
// ends with one bucket, one password and one plan.
func TestComputerSetupContinuesAfterEveryLostAnswer(t *testing.T) {
	ctx, admin := context.Background(), state.LocalVaultCaller()
	for _, step := range []string{"", "storage", "repository"} {
		t.Run("lost "+step, func(t *testing.T) {
			f := newComputerFixture(t)
			f.stopAfter = step
			o := f.owner()
			if err := o.begin(ctx, admin, f.setup); err != nil {
				t.Fatal(err)
			}
			st := f.wait(t, o)
			if step != "" {
				if !st.Failed || st.Step != ComputerStep(step) {
					t.Fatal("lost answer not shown at its step", st)
				}
				if _, _, err := o.invite(ctx, admin, "laptop", time.Now()); err == nil {
					t.Fatal("unfinished computer invited")
				}
				o.close()
				o = f.owner()
				if st = f.wait(t, o); !st.Failed {
					t.Fatal("interrupted setup not shown", st)
				}
				if err := o.resume(admin, "laptop"); err != nil {
					t.Fatal(err)
				}
				st = f.wait(t, o)
			}
			if st.Failed || st.Step != ComputerPrepared {
				t.Fatal(st)
			}
			for _, p := range f.passwords {
				if len(p) != 64 || p != f.passwords[0] {
					t.Fatal("repository password replaced")
				}
			}
			record, reason := readAgentPlan(*f.cfg.AgentPlans, "laptop")
			if f.buckets != 1 || reason != "" || record.SourceID != "laptop" || record.RepositoryID != "pool-laptop" || record.AgentID != "agent-laptop" || record.Prefix != "r1" {
				t.Fatal(f.buckets, reason, record)
			}
			if idle := o.plans.idle(ctx); !idle {
				t.Fatal("finished setup still delays the takeover")
			}
			snapshot, err := f.store.Snapshot(ctx)
			if err != nil || len(snapshot.Policies) != 1 {
				t.Fatal(snapshot, err)
			}
			schedules, err := f.store.Schedules(ctx)
			if err != nil || len(schedules) != 1 || schedules[0].Hour != 2 || schedules[0].Zone != "Europe/Berlin" {
				t.Fatal(schedules, err)
			}
			if err := o.begin(ctx, admin, f.setup); !errors.Is(err, errComputerExists) {
				t.Fatal("name used twice", err)
			}
		})
	}
}

func TestComputerSetupShowsTheHelperReasonAndRefusesOthers(t *testing.T) {
	f := newComputerFixture(t)
	ctx, admin := context.Background(), state.LocalVaultCaller()
	o := f.owner()
	operator := state.VaultCaller{Principal: access.Principal{ID: "operator", Role: access.BackupOperator}}
	if o.begin(ctx, operator, f.setup) == nil || o.resume(operator, "laptop") == nil {
		t.Fatal("setup without administrator")
	}
	for name, change := range map[string]func(*ComputerSetup){
		"name":      func(c *ComputerSetup) { c.Name = "Büro PC" },
		"request":   func(c *ComputerSetup) { c.Request = "-----BEGIN CERTIFICATE REQUEST-----" },
		"path":      func(c *ComputerSetup) { c.SourcePath = "/home/../etc" },
		"retention": func(c *ComputerSetup) { c.RetentionDays = 366 },
		"quota":     func(c *ComputerSetup) { c.QuotaBytes = 1 },
		"time":      func(c *ComputerSetup) { c.Hour = 24 },
		"zone":      func(c *ComputerSetup) { c.Zone = "Mars/Base" },
	} {
		c := f.setup
		change(&c)
		if got := c.invalidField(); got != name || o.begin(ctx, admin, c) == nil {
			t.Fatal("accepted", name, got)
		}
	}
	if all, err := o.status(); err != nil || len(all) != 0 {
		t.Fatal("refused setup saved", all, err)
	}
	f.reason = "bucket already exists"
	if err := o.begin(ctx, admin, f.setup); err != nil {
		t.Fatal(err)
	}
	if st := f.wait(t, o); !st.Failed || st.Reason != f.reason || st.Step != ComputerStorage || f.repository != 0 {
		t.Fatal(st)
	}
	// A computer registered before may be set up, unless it is of another kind.
	for kind, accepted := range map[string]bool{"linux": true, "qnap": false} {
		known := newComputerFixture(t)
		if err := known.store.CreateSource(ctx, state.Source{ID: "laptop", Kind: kind}); err != nil {
			t.Fatal(err)
		}
		o := known.owner()
		if err := o.begin(ctx, admin, known.setup); (err == nil) != accepted {
			t.Fatal(kind, err)
		}
		o.work.Wait()
	}
	// An existing target of another kind is not taken over.
	other := newComputerFixture(t)
	if err := other.store.CreateTarget(ctx, state.Target{ID: "pool-laptop", Kind: "local"}); err != nil {
		t.Fatal(err)
	}
	if err := other.owner().begin(ctx, admin, other.setup); !errors.Is(err, errComputerExists) {
		t.Fatal(err)
	}
}

func TestComputerInvitationBindsTheKeyOfTheRequest(t *testing.T) {
	f := newComputerFixture(t)
	ctx, admin := context.Background(), state.LocalVaultCaller()
	o := f.owner()
	if err := o.begin(ctx, admin, f.setup); err != nil {
		t.Fatal(err)
	}
	f.wait(t, o)
	now := time.Now()
	_, first, err := o.invite(ctx, admin, "laptop", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := o.invite(ctx, admin, "laptop", now); !errors.Is(err, errInvitationOpen) {
		t.Fatal("two usable invitations", err)
	}
	now = now.Add(10 * time.Minute)
	chain, second, err := o.invite(ctx, admin, "laptop", now)
	if err != nil {
		t.Fatal("lost file cannot be created again", err)
	}
	cert, err := access.VerifyAgentPEM(chain, f.roots, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.EnrollIdentity(ctx, first, cert, now); err == nil {
		t.Fatal("token accepted for another certificate")
	}
	if _, err := f.store.EnrollIdentity(ctx, second, cert, now.Add(11*time.Minute)); err == nil {
		t.Fatal("expired token accepted")
	}
	p, err := f.store.EnrollIdentity(ctx, second, cert, now)
	if err != nil || p.ID != "agent-laptop" || p.Role != access.Agent || len(p.SourceIDs) != 1 || p.SourceIDs[0] != "laptop" || p.RepositoryIDs[0] != "pool-laptop" {
		t.Fatal(p, err)
	}
	if _, _, err := o.invite(ctx, admin, "laptop", now.Add(11*time.Minute)); !errors.Is(err, errComputerConnected) {
		t.Fatal("connected computer invited again", err)
	}
}

// serverCertificate gives the appliance an address and a certificate that
// computers accept.
func (f *computerFixture) serverCertificate(t *testing.T) []byte {
	t.Helper()
	base := filepath.Dir(f.cfg.StateDir)
	if err := pki.InitializeServerCA(filepath.Join(base, "server-ca"), time.Now()); err != nil {
		t.Fatal(err)
	}
	cert, key, err := pki.IssueServer(filepath.Join(base, "server-ca"), netip.MustParseAddr("127.0.0.1"), nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f.cfg.Listen, f.cfg.ServerCAFile = "127.0.0.1:9300", filepath.Join(base, "server-ca/ca.pem")
	f.cfg.CertificateFile, f.cfg.KeyFile, f.cfg.ClientCAFile = filepath.Join(base, "s.pem"), filepath.Join(base, "s-key.pem"), filepath.Join(base, "root/ca.pem")
	if err := errors.Join(os.WriteFile(f.cfg.CertificateFile, cert, 0o600), os.WriteFile(f.cfg.KeyFile, key, 0o600)); err != nil {
		t.Fatal(err)
	}
	return cert
}

// The rescue bundle comes first and opens only with the recovery key; the
// setup file carries exactly the stored plan and connects this computer.
func TestComputerFilesInTheirOrder(t *testing.T) {
	f := newComputerFixture(t)
	ctx, admin := context.Background(), state.LocalVaultCaller()
	base := filepath.Dir(f.cfg.StateDir)
	cert := f.serverCertificate(t)
	o := f.owner()
	if err := o.begin(ctx, admin, f.setup); err != nil {
		t.Fatal(err)
	}
	f.wait(t, o)
	now := time.Now()
	if _, err := o.setupFile(ctx, admin, "laptop", now); !errors.Is(err, errRescueMissing) {
		t.Fatal("setup file without rescue bundle", err)
	}
	operator := state.VaultCaller{Principal: access.Principal{ID: "operator", Role: access.BackupOperator}}
	if _, err := o.rescue(ctx, operator, "laptop"); err == nil || o.rescued("laptop") {
		t.Fatal("rescue bundle without administrator")
	}
	sealed, err := o.rescue(ctx, admin, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte(f.passwords[0])) {
		t.Fatal("password readable")
	}
	open := func(who string) (r computerRescue, err error) {
		identity, err := secrets.ReadIdentity(filepath.Join(base, who, "identity.txt"))
		if err != nil {
			t.Fatal(err)
		}
		plain, err := secrets.Unseal(sealed, identity)
		if err == nil {
			err = json.Unmarshal(plain, &r)
		}
		return r, err
	}
	if _, err := open("appliance"); err == nil {
		t.Fatal("rescue bundle opens with a key of the appliance")
	}
	if r, err := open("recovery"); err != nil || r.Password != f.passwords[0] || r.Bucket != rustfsiam.SourceBucket("laptop") || r.Prefix != "r1" {
		t.Fatal("rescue bundle incomplete", err)
	}
	if _, err := o.setupFile(ctx, operator, "laptop", now); err == nil {
		t.Fatal("setup file without administrator")
	}
	// A certificate for another address invites nobody.
	listen := o.cfg.Listen
	o.cfg.Listen = "127.0.0.2:9300"
	if _, err := o.setupFile(ctx, admin, "laptop", now); !errors.Is(err, errAgentEndpoint) {
		t.Fatal("unusable certificate", err)
	}
	o.cfg.Listen = listen
	var files []agentsetup.Setup
	for i := range 2 {
		if i == 1 { // set up before the server CA existed
			o.cfg.ServerCAFile = ""
		}
		at := now.Add(time.Duration(i) * 11 * time.Minute)
		data, err := o.setupFile(ctx, admin, "laptop", at)
		if err != nil {
			t.Fatal(err)
		}
		s, err := agentsetup.DecodeSetup(data)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(f.passwords[0])) || bytes.Contains(data, []byte("PRIVATE KEY")) {
			t.Fatal("secret in the setup file")
		}
		files = append(files, s)
	}
	if files[1].ServerCA != string(cert) || files[0].ServerCA == string(cert) {
		t.Fatal("wrong trust anchor for the agent")
	}
	s := files[1]
	launcher, err := f.cfg.AgentPlans.launcherDigest()
	if err != nil {
		t.Fatal(err)
	}
	plan, _ := readAgentPlan(*f.cfg.AgentPlans, "laptop")
	// The server confirms only backups that carry its own instance.
	info, err := f.store.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.Instance != info.Instance || s.Instance != files[0].Instance || s.Token == files[0].Token || s.ControllerURLs[0] != "https://127.0.0.1:9300" || s.LauncherSHA256 != launcher || s.NativeRepositoryID != plan.NativeRepositoryID || s.Binding.PolicyIDs[0] != "laptop" || s.SourcePath != f.setup.SourcePath {
		t.Fatal("setup file does not match the plan")
	}
	client, err := access.VerifyAgentPEM([]byte(s.Certificate), f.roots, now.Add(12*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.EnrollIdentity(ctx, s.Token, client, now.Add(12*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := o.setupFile(ctx, admin, "laptop", now.Add(30*time.Minute)); !errors.Is(err, errComputerConnected) {
		t.Fatal("connected computer invited again", err)
	}
}

// A saved setup must not block the next one, and the limit counts saved ones.
func TestSecondComputerIsSetUp(t *testing.T) {
	ctx := context.Background()
	f := newComputerFixture(t)
	admin := state.LocalVaultCaller()
	o := f.owner()
	begin := func(name string) error {
		t.Helper()
		c := f.setup
		c.Name = name
		done := make(chan error, 1)
		go func() { done <- o.begin(ctx, admin, c) }()
		select {
		case err := <-done:
			o.work.Wait()
			return err
		case <-time.After(30 * time.Second):
			t.Fatal("setup blocked", name)
			return nil
		}
	}
	for _, name := range []string{"laptop", "desktop"} {
		if err := begin(name); err != nil {
			t.Fatal(name, err)
		}
	}
	all, err := o.status()
	if err != nil || len(all) != 2 || all[0].Step != ComputerPrepared || all[1].Step != ComputerPrepared {
		t.Fatal(all, err)
	}
	for i := len(all); i < maxAgentPlans; i++ {
		c := f.setup
		c.Name = "saved" + strconv.Itoa(i)
		if err := o.save(c); err != nil {
			t.Fatal(err)
		}
	}
	if err := begin("last"); !errors.Is(err, errComputerLimit) {
		t.Fatal(err)
	}
}
