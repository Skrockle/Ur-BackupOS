package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/state"
)

// browserAgentsView is the form (and, after success, the one-time token) of
// the agent connection page.
type browserAgentsView struct {
	Sources, Targets  []string
	Source, Target    string
	Certificate       string
	ID, Token, Expiry string
	Command           string
	Config, ServerCA  string
	policies          []state.Policy
	Agents            []browserAgent
	Plans             *browserPlansView
	Computers         *browserComputersView // the page that sets one up
	CanSetup          bool
}

type browserAgent struct{ ID, Source, Target, State string }

// agentConnectable is true where this console may invite agents: managed
// identities, an administrator, no recovery mode, and a client CA to verify
// the agent certificate against.
func (b *browserUI) agentConnectable(v browserView) bool {
	return v.CanManage && b.managed && !b.recovery && b.roots != nil
}

// agentConnectPage turns a registered source, a registered target and the
// public certificate of the agent into a pending agent identity and shows the
// single-use token once. Private keys never reach the console; the certificate
// is verified against the client CA exactly as the local command does.
func (b *browserUI) agentConnectPage(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	if !b.agentConnectable(v) {
		fail(http.StatusForbidden, "Agenten anbinden benötigt Administratorrechte im Normalbetrieb.")
		return
	}
	snapshot, err := b.store.Snapshot(r.Context())
	if err != nil {
		fail(http.StatusServiceUnavailable, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return
	}
	view := &browserAgentsView{}
	for _, s := range snapshot.Sources {
		view.Sources = append(view.Sources, s.ID)
	}
	view.policies = snapshot.Policies
	for _, t := range snapshot.Targets {
		view.Targets = append(view.Targets, t.ID)
	}
	v.Title = "Agent anbinden"
	v.Section = "agents"
	v.Agents = view
	status := http.StatusOK
	if r.Method == http.MethodPost {
		view.Source, view.Target = r.PostForm.Get("source"), r.PostForm.Get("target")
		view.Certificate = strings.TrimSpace(r.PostForm.Get("certificate"))
		status, v.Error = b.inviteAgent(r, v, view)
		if v.Error == "" {
			view.Certificate = ""
		}
	}
	if ids, err := b.store.ListIdentities(r.Context(), c); err == nil {
		for _, m := range ids {
			if m.Role == access.Agent {
				view.Agents = append(view.Agents, browserAgent{ID: m.ID, Source: strings.Join(m.SourceIDs, ", "), Target: strings.Join(m.RepositoryIDs, ", "), State: v.Status(m.State)})
			}
		}
	}
	view.CanSetup = b.computers != nil
	if b.plans != nil {
		view.Plans = plansView(v, b.plans.status())
	}
	b.render(w, status, v)
}

func (b *browserUI) inviteAgent(r *http.Request, v browserView, view *browserAgentsView) (int, string) {
	if !contains(view.Sources, view.Source) || !contains(view.Targets, view.Target) {
		return http.StatusUnprocessableEntity, "Quelle und Sicherungsziel müssen registriert sein."
	}
	id := "agent-" + view.Source
	if !identifiers.Valid(id) {
		return http.StatusUnprocessableEntity, "Die Quellen-ID ist für einen Agenten zu lang."
	}
	now := time.Now()
	cert, err := access.VerifyClientPEM([]byte(view.Certificate), b.roots, now)
	if err != nil {
		return http.StatusUnprocessableEntity, "Das Zertifikat wurde nicht akzeptiert. Es muss ein gültiges, von der Client-CA ausgestelltes Agentenzertifikat sein."
	}
	for fp, p := range b.bindings {
		if fp == cert.Fingerprint() || p.ID == id {
			return http.StatusConflict, "Das Zertifikat gehört bereits zu einer festen Identität."
		}
	}
	endpoint, err := b.agentEndpoint(now)
	if err != nil {
		return computerError(errAgentEndpoint)
	}
	p := access.Principal{ID: id, Role: access.Agent, SourceIDs: []string{view.Source}, RepositoryIDs: []string{view.Target}}
	token, err := b.store.InviteIdentity(r.Context(), p, cert, now)
	if err != nil {
		return http.StatusConflict, "Für diese Quelle oder dieses Sicherungsziel besteht schon ein Agent."
	}
	view.ID, view.Token = id, token
	expiry := now.Add(10 * time.Minute)
	if cert.NotAfter().Before(expiry) {
		expiry = cert.NotAfter()
	}
	view.Expiry = v.Date(expiry)
	view.Command = "curl --cacert server-ca.pem --cert agent.pem --key agent.key -H 'Content-Type: application/json' -d '{\"token\":\"" + token + "\"}' " + endpoint.URLs[0] + "/api/v1/identities/enroll"
	view.ServerCA = string(endpoint.ServerCAPEM)
	view.Config = b.agentConfigTemplate(id, endpoint.URLs, view)
	return http.StatusOK, ""
}

// agentConfigTemplate is the protected local agent configuration with
// everything the console knows filled in. Paths and values that only exist on
// the agent machine stay marked placeholders; no secret is part of it.
func (b *browserUI) agentConfigTemplate(id string, urls []string, view *browserAgentsView) string {
	policies := []string{}
	for _, p := range view.policies {
		if p.SourceID == view.Source && p.TargetID == view.Target {
			policies = append(policies, p.ID)
		}
	}
	const dir = "/etc/urbackupos-agent/"
	cfg := map[string]any{
		"controller_urls":      urls,
		"server_ca_file":       dir + "server-ca.pem",
		"client_ca_file":       dir + "client-ca.pem",
		"request_directory":    dir + "request",
		"identity_file":        dir + "client-key",
		"certificate_file":     dir + "client.pem",
		"grant_identity_file":  dir + "grant-identity.txt",
		"agent_id":             id,
		"instance":             "<32 Hex-Zeichen>",
		"binding":              map[string]any{"source_id": view.Source, "repository_id": view.Target, "policy_ids": policies},
		"native_repository_id": "<64 Hex-Zeichen>",
		"native_config_sha256": "<64 Hex-Zeichen>",
		"maximum_millis":       3600000,
		"watch_millis":         60000,
		"poll_millis":          5000,
		"manifest":             true,
		"launcher": map[string]any{
			"launcher_path":   "/usr/libexec/urbackupos/urbackupos-source-exec",
			"launcher_sha256": "<64 Hex-Zeichen>",
			"engine_path":     "/usr/libexec/urbackupos/restic",
			"profile_dir":     dir + "profile",
			"protected":       []string{dir},
			"repository_path": "<Repository-Pfad>",
			"runtime_dir":     "/run/urbackupos-agent",
		},
	}
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return ""
	}
	return string(out)
}

// agentConnections maps source IDs to the connection state of their agent:
// "Verbunden", "Einladung offen" or "Nicht angebunden". Only administrators
// may list identities; for everyone else the map is nil and the label is
// "Unbekannt" rather than a claim about the connection.
func (b *browserUI) agentConnections(r *http.Request, c state.VaultCaller, v browserView) map[string]string {
	if !b.managed || b.recovery || !v.CanManage {
		return nil
	}
	ids, err := b.store.ListIdentities(r.Context(), c)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, m := range ids {
		if m.Role != access.Agent || m.State == "revoked" || len(m.SourceIDs) != 1 {
			continue
		}
		if m.State == "active" {
			out[m.SourceIDs[0]] = "Verbunden"
		} else {
			out[m.SourceIDs[0]] = "Einladung offen"
		}
	}
	return out
}

func agentConnectionLabel(known map[string]string, v browserView, source string) string {
	if known == nil {
		return v.Text("Unbekannt")
	}
	if label, ok := known[source]; ok {
		return v.Text(label)
	}
	return v.Text("Nicht angebunden")
}
