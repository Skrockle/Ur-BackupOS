package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/agentbinding"
	"ur-backupos/internal/agentgrant"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

const agentGrantPassword = "synthetic-dispatch-grant-password"

type agentGrantFixture struct {
	store       *state.Store
	service     *agentDispatchService
	fingerprint string
	agentKey    string
	binding     agentbinding.Binding
	offer       agentwire.Offer
	vaultKey    string
	bundle      string
}

// newAgentGrantFixture provisions a vault with the policy's repository secret,
// one enrolled agent and its private registration, then lets the productive
// dispatch owner claim and bind the queued backup.
// prepare sets up the owner before it starts; afterwards its fields are read
// without a lock.
func newAgentGrantFixture(t *testing.T, withVault bool, prepare ...func(*agentDispatchService)) agentGrantFixture {
	t.Helper()
	store := agentDispatchEvidenceStore(t)
	ctx := context.Background()
	vaultKeys := filepath.Join(testsupport.TempDir(t), "vault-key")
	if err := secrets.InitializeIdentity(vaultKeys); err != nil {
		t.Fatal(err)
	}
	if err := store.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(vaultKeys, "recipient.txt")); err != nil {
		t.Fatal(err)
	}
	if err := store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "repository-password", SourceID: "source", RepositoryID: "repo", Purpose: "restic-password"}, 0, []byte(agentGrantPassword)); err != nil {
		t.Fatal(err)
	}
	fingerprint := agentDispatchEnroll(t, store)
	agentKeys := filepath.Join(testsupport.TempDir(t), "agent-keys")
	if err := secrets.InitializeIdentity(agentKeys); err != nil {
		t.Fatal(err)
	}
	registration := agentDispatchDailyRegistration("agent")
	registration.RecipientFile = filepath.Join(agentKeys, "recipient.txt")
	registration.NativeRepositoryID = strings.Repeat("1", 64)
	registration.NativeConfigSHA256 = strings.Repeat("2", 64)
	bundle := filepath.Join(testsupport.TempDir(t), "bindings")
	if err := agentbinding.Initialize(bundle, []agentbinding.Registration{registration}); err != nil {
		t.Fatal(err)
	}
	registry, err := agentbinding.Open(bundle)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := registry.LookupPolicy("daily")
	if err != nil {
		t.Fatal(err)
	}
	agentKey, err := secrets.ReadIdentity(filepath.Join(agentKeys, "identity.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Enqueue(ctx, state.Job{ID: "job", PolicyID: "daily"}); err != nil {
		t.Fatal(err)
	}
	service := agentDispatchTestService(t, store, registry, 0)
	// Room for a slow machine: an offer whose lease ends during the setup is
	// taken back, as it should be.
	service.lease = 3 * time.Second
	if withVault {
		service.vaultIdentity = filepath.Join(vaultKeys, "identity.txt")
	}
	for _, set := range prepare {
		set(service)
	}
	if err = service.start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	offers, err := store.AgentOffers(ctx, fingerprint, time.Now().UTC())
	if err != nil || len(offers) != 1 {
		t.Fatalf("dispatch owner did not offer the registered backup: %v %+v", err, offers)
	}
	return agentGrantFixture{store: store, service: service, fingerprint: fingerprint, agentKey: agentKey, binding: binding, offer: offers[0], vaultKey: filepath.Join(vaultKeys, "identity.txt"), bundle: bundle}
}

func (f agentGrantFixture) request() agentwire.GrantRequest {
	return agentwire.GrantRequest{ProtocolVersion: agentwire.GrantVersion, JobID: f.offer.JobID, ExecutionID: f.offer.ExecutionID}
}

func (f agentGrantFixture) open(t *testing.T, sealed []byte) []byte {
	t.Helper()
	// The owner may have renewed the lease since the first observation.
	offers, err := f.store.AgentOffers(context.Background(), f.fingerprint, time.Now().UTC())
	if err != nil || len(offers) != 1 || !agentwire.SameExecution(offers[0], f.offer) {
		t.Fatal("dispatch no longer observable", err)
	}
	plain, err := agentgrant.Open(sealed, f.agentKey, offers[0], f.binding.AgentID(), f.binding.NativeRepositoryID(), f.binding.NativeConfigSHA256(), time.Now().UTC())
	if err != nil {
		t.Fatal("bound agent could not open the delivered grant", err)
	}
	return plain
}

// The dispatch owner releases the repository secret of an execution it holds to
// exactly the registered agent, once, and only through the shared vault owner.
func TestAgentDispatchGrantDeliversOnceToTheBoundAgent(t *testing.T) {
	f := newAgentGrantFixture(t, true)
	ctx := context.Background()
	foreign := agentwire.GrantRequest{ProtocolVersion: agentwire.GrantVersion, JobID: f.offer.JobID, ExecutionID: strings.Repeat("c", 32)}
	if sealed, err := f.service.grant(ctx, f.fingerprint, foreign); err == nil || sealed != nil {
		t.Fatal("grant released a secret for an execution the owner does not hold")
	}
	otherJob := f.request()
	otherJob.JobID = "local-job"
	if sealed, err := f.service.grant(ctx, f.fingerprint, otherJob); err == nil || sealed != nil {
		t.Fatal("grant accepted a job that differs from the held execution")
	}
	// An identity without the binding is refused by the vault transaction and
	// does not consume the bound agent's single delivery.
	if sealed, err := f.service.grant(ctx, strings.Repeat("d", 64), f.request()); err == nil || sealed != nil {
		t.Fatal("grant released a secret to an unbound fingerprint")
	}
	sealed, err := f.service.grant(ctx, f.fingerprint, f.request())
	if err != nil {
		t.Fatal("bound agent was refused its grant", err)
	}
	if bytes.Contains(sealed, []byte(agentGrantPassword)) {
		t.Fatal("repository secret left the controller outside recipient encryption")
	}
	plain := f.open(t, sealed)
	if string(plain) != agentGrantPassword {
		t.Fatal("delivered grant carries another secret")
	}
	clear(plain)
	if again, err := f.service.grant(ctx, f.fingerprint, f.request()); err == nil || again != nil {
		t.Fatal("grant delivered a second release for the same execution")
	}
	inventory := agentDispatchInventory(t, f.store)
	for _, claim := range inventory {
		if claim.ID == "job" && (claim.State != "running" || claim.ExecutionID != f.offer.ExecutionID) {
			t.Fatalf("grant changed the dispatched execution: %+v", claim)
		}
	}
}

func TestAgentDispatchGrantRefusedWithoutVaultIdentityOrAfterClose(t *testing.T) {
	disabled := newAgentGrantFixture(t, false)
	if sealed, err := disabled.service.grant(context.Background(), disabled.fingerprint, disabled.request()); err == nil || sealed != nil {
		t.Fatal("grant released a secret without a configured vault identity")
	}
	f := newAgentGrantFixture(t, true)
	if err := f.service.Close(); err != nil {
		t.Fatal(err)
	}
	if sealed, err := f.service.grant(context.Background(), f.fingerprint, f.request()); err == nil || sealed != nil {
		t.Fatal("grant released a secret after the owner stopped holding the claim")
	}
}

func TestAgentDispatchGrantProfileProtectsTheVaultIdentity(t *testing.T) {
	f := newAgentGrantFixture(t, true)
	profile := AgentDispatch{RegistryDirectory: f.bundle, Workers: 1, PollMillis: 1000, LeaseMillis: 60000, MaxRunMillis: 3600000}
	cfg := Config{ManagedIdentities: true, StateDir: f.store.Directory()}
	// Real identity files inside protected roots: only the placement refuses.
	for _, root := range []string{f.bundle, f.store.Directory()} {
		if err := secrets.InitializeIdentity(filepath.Join(root, "grant-key")); err != nil {
			t.Fatal(err)
		}
	}
	for name, key := range map[string]string{
		"relative":        "vault/identity.txt",
		"missing":         filepath.Join(testsupport.TempDir(t), "missing", "identity.txt"),
		"inside registry": filepath.Join(f.bundle, "grant-key", "identity.txt"),
		"inside state":    filepath.Join(f.store.Directory(), "grant-key", "identity.txt"),
		"not an identity": filepath.Dir(f.vaultKey),
	} {
		t.Run(name, func(t *testing.T) {
			candidate := profile
			candidate.VaultIdentity = key
			c := cfg
			c.AgentDispatch = &candidate
			if err := validateAgentDispatchProfile(c); err == nil {
				t.Fatal("unqualified vault identity accepted")
			}
		})
	}
	valid := profile
	valid.VaultIdentity = f.vaultKey
	c := cfg
	c.AgentDispatch = &valid
	if err := validateAgentDispatchProfile(c); err != nil {
		t.Fatal("qualified vault identity refused", err)
	}
}

// The route handler returns the envelope as bounded, non-cacheable JSON and
// answers every refusal alike.
func TestAgentGrantRouteDeliversBoundedEnvelope(t *testing.T) {
	f := newAgentGrantFixture(t, true)
	post := func(body string) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/api/v1/agent/grant", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		serveAgentGrant(recorder, request, f.store, f.service, "agent", f.fingerprint)
		return recorder
	}
	data, err := json.Marshal(f.request())
	if err != nil {
		t.Fatal(err)
	}
	foreign := `{"protocol_version":1,"job_id":"job","execution_id":"` + strings.Repeat("e", 32) + `"}`
	if response := post(foreign); response.Code != http.StatusForbidden {
		t.Fatalf("foreign execution answered %d", response.Code)
	}
	response := post(string(data))
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "application/json" || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("grant route answered %d %v", response.Code, response.Header())
	}
	if bytes.Contains(response.Body.Bytes(), []byte(agentGrantPassword)) {
		t.Fatal("grant route exposed the repository secret")
	}
	envelope, err := agentwire.DecodeGrantResponse(response.Body.Bytes())
	if err != nil {
		t.Fatal("grant route response rejected by the agent decoder", err)
	}
	plain := f.open(t, envelope)
	if string(plain) != agentGrantPassword {
		t.Fatal("grant route delivered another secret")
	}
	clear(plain)
	if again := post(string(data)); again.Code != http.StatusForbidden {
		t.Fatalf("repeated grant answered %d", again.Code)
	}
	{
		none := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/api/v1/agent/grant", bytes.NewReader(data))
		request.Header.Set("Content-Type", "application/json")
		serveAgentGrant(none, request, f.store, nil, "agent", f.fingerprint)
		if none.Code != http.StatusNotFound {
			t.Fatalf("grant without dispatch owner answered %d", none.Code)
		}
	}
}
