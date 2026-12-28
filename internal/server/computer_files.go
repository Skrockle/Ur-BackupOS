package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/agentsetup"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
	"ur-backupos/internal/updates"
)

// errAgentEndpoint keeps a file from being issued that no agent could use.
var errAgentEndpoint = errors.New("agents would refuse the server certificate")

var errRescueMissing = errors.New("rescue bundle not downloaded yet")

// computerRescue opens one computer's repository without this appliance's
// vault. It leaves the server only encrypted to the recovery key on paper.
type computerRescue struct {
	Format             int    `json:"format"`
	Name               string `json:"name"`
	Endpoint           string `json:"endpoint"`
	Bucket             string `json:"bucket"`
	Prefix             string `json:"prefix"`
	NativeRepositoryID string `json:"native_repository_id"`
	Password           string `json:"password"`
}

func (o *computerSetupOwner) rescueMark(name string) string {
	return filepath.Join(o.directory(), name+".rescued")
}

func (o *computerSetupOwner) rescued(name string) bool {
	info, err := os.Lstat(o.rescueMark(name))
	return err == nil && info.Mode().IsRegular()
}

// rescue seals the repository password to the recovery key and remembers that
// the bundle was handed out.
func (o *computerSetupOwner) rescue(ctx context.Context, caller state.VaultCaller, name string) ([]byte, error) {
	if !caller.Principal.Allows(access.ManageIdentities, access.Scope{}) {
		return nil, errors.New("computer setup requires an administrator")
	}
	if _, err := o.read(name); err != nil {
		return nil, err
	}
	plan, reason := readAgentPlan(*o.cfg.AgentPlans, name)
	if reason != "" {
		return nil, errors.New("setup is not finished")
	}
	recipient, err := secrets.ReadRecipient(o.cfg.AgentPlans.Setup.RecoveryRecipient)
	if err != nil {
		return nil, errors.New("recovery key unavailable")
	}
	file := computerRescue{Format: 1, Name: name, Endpoint: plan.Endpoint, Bucket: plan.Bucket, Prefix: plan.Prefix, NativeRepositoryID: plan.NativeRepositoryID}
	if err = o.store.UseOwnerSecret(ctx, plan.Password, o.cfg.AgentPlans.VaultIdentity, func(r io.Reader) error {
		data, err := io.ReadAll(io.LimitReader(r, secrets.MaxPlaintext))
		file.Password = string(data)
		clear(data)
		return err
	}); err != nil {
		return nil, errors.New("repository password unavailable")
	}
	plain, err := json.Marshal(file)
	if err != nil {
		return nil, errors.New("rescue bundle not created")
	}
	defer clear(plain)
	sealed, err := secrets.Seal(plain, recipient)
	if err != nil {
		return nil, errors.New("rescue bundle not created")
	}
	mark, err := os.OpenFile(o.rescueMark(name), os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return nil, errors.New("rescue bundle not recorded")
	}
	if err = errors.Join(mark.Sync(), mark.Close(), privatefs.SyncDirectory(o.directory())); err != nil {
		return nil, errors.New("rescue bundle not recorded")
	}
	return sealed, nil
}

// setupFile is what the computer needs to connect: its first certificate, a
// single-use token, the server's addresses and CA, and the pins of its plan.
func (o *computerSetupOwner) setupFile(ctx context.Context, caller state.VaultCaller, name string, now time.Time) ([]byte, error) {
	c, err := o.read(name)
	if err != nil {
		return nil, err
	}
	plan, reason := readAgentPlan(*o.cfg.AgentPlans, name)
	if reason != "" {
		return nil, errors.New("setup is not finished")
	}
	if !o.rescued(name) {
		return nil, errRescueMissing
	}
	request, err := agentsetup.DecodeRequest(c.Request)
	if err != nil {
		return nil, err
	}
	endpoint, err := o.cfg.AgentEndpoint(now)
	if err != nil {
		return nil, errAgentEndpoint
	}
	clientCA, err := updates.ReadLocal(o.cfg.ClientCAFile, 16<<10, false)
	if err != nil {
		return nil, errors.New("client CA unavailable")
	}
	// Only backups tagged with the server's own instance are ever confirmed.
	status, err := o.store.AuditStatus(ctx)
	if err != nil {
		return nil, errors.New("server instance unavailable")
	}
	// The computer runs the programs of this release, not those of the release
	// that created its plan.
	launcher, err := o.cfg.AgentPlans.launcherDigest()
	if err != nil {
		return nil, err
	}
	chain, token, err := o.invite(ctx, caller, name, now)
	if err != nil {
		return nil, err
	}
	file := agentsetup.Setup{Format: 1, Fingerprint: request.Fingerprint(), ControllerURLs: endpoint.URLs, ServerCA: string(endpoint.ServerCAPEM), ClientCA: string(clientCA), Certificate: string(chain), Token: token, AgentID: c.agent(), Instance: status.Instance,
		Binding:            agentwire.Binding{SourceID: c.source(), RepositoryID: c.repository(), PolicyIDs: []string{c.policy()}},
		NativeRepositoryID: plan.NativeRepositoryID, NativeConfigSHA256: plan.NativeConfigSHA256, SourcePath: c.SourcePath, LauncherSHA256: launcher}
	if err = file.Validate(); err != nil {
		return nil, err
	}
	return json.MarshalIndent(file, "", "  ")
}
