// Package agentbinding loads immutable, private controller-side delivery
// configuration. Bindings are not network inputs or execution permission.
package agentbinding

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"filippo.io/age"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/strictjson"
)

var ErrBinding = errors.New("private agent secret binding rejected")

type Registration struct {
	AgentID, PolicyID, SourceID, RepositoryID string
	SecretID                                  string
	SecretVersion                             int
	RecipientFile                             string
	// Recipient replaces RecipientFile when the public key arrives as text.
	Recipient                              string
	NativeRepositoryID, NativeConfigSHA256 string
}
type record struct {
	AgentID            string `json:"agent_id"`
	PolicyID           string `json:"policy_id"`
	SourceID           string `json:"source_id"`
	RepositoryID       string `json:"repository_id"`
	SecretID           string `json:"secret_id"`
	SecretVersion      int    `json:"secret_version"`
	Recipient          string `json:"recipient"`
	NativeRepositoryID string `json:"native_repository_id"`
	NativeConfigSHA256 string `json:"native_config_sha256"`
}
type disk struct {
	Format   int      `json:"format"`
	Bindings []record `json:"bindings"`
}
type Registry struct{ bindings []record }

// Binding has no public fields or JSON decoder. Only a checked private registry
// can create a nonzero value; do not replace it with a network DTO.
type Binding struct {
	record record
	loaded bool
}

func (b Binding) Valid() bool                { return b.loaded && validRecord(b.record) }
func (b Binding) AgentID() string            { return b.record.AgentID }
func (b Binding) PolicyID() string           { return b.record.PolicyID }
func (b Binding) SourceID() string           { return b.record.SourceID }
func (b Binding) RepositoryID() string       { return b.record.RepositoryID }
func (b Binding) SecretID() string           { return b.record.SecretID }
func (b Binding) SecretVersion() int         { return b.record.SecretVersion }
func (b Binding) Recipient() string          { return b.record.Recipient }
func (b Binding) NativeRepositoryID() string { return b.record.NativeRepositoryID }
func (b Binding) NativeConfigSHA256() string { return b.record.NativeConfigSHA256 }
func validDigest(s string) bool {
	data, e := hex.DecodeString(s)
	return e == nil && len(data) == 32 && hex.EncodeToString(data) == s
}
func validRecord(r record) bool {
	for _, id := range []string{r.AgentID, r.PolicyID, r.SourceID, r.RepositoryID, r.SecretID} {
		if !identifiers.Valid(id) {
			return false
		}
	}
	key, e := age.ParseX25519Recipient(r.Recipient)
	return e == nil && key.String() == r.Recipient && r.SecretVersion >= 1 && r.SecretVersion <= 32 && len(r.Recipient) <= 128 && validDigest(r.NativeRepositoryID) && validDigest(r.NativeConfigSHA256)
}
func validDisk(d disk) bool {
	if d.Format != 1 || len(d.Bindings) < 1 || len(d.Bindings) > 32 {
		return false
	}
	seen := map[string]bool{}
	recipients := map[string]string{}
	for _, r := range d.Bindings {
		key := r.AgentID + ":" + r.PolicyID
		if !validRecord(r) || seen[key] || recipients[r.AgentID] != "" && recipients[r.AgentID] != r.Recipient {
			return false
		}
		seen[key] = true
		recipients[r.AgentID] = r.Recipient
	}
	return true
}
func Initialize(destination string, registrations []Registration) error {
	if len(registrations) < 1 || len(registrations) > 32 {
		return ErrBinding
	}
	d := disk{Format: 1}
	for _, r := range registrations {
		recipient := r.Recipient
		if recipient == "" {
			var e error
			if recipient, e = secrets.ReadRecipient(r.RecipientFile); e != nil {
				return ErrBinding
			}
		}
		d.Bindings = append(d.Bindings, record{AgentID: r.AgentID, PolicyID: r.PolicyID, SourceID: r.SourceID, RepositoryID: r.RepositoryID, SecretID: r.SecretID, SecretVersion: r.SecretVersion, Recipient: recipient, NativeRepositoryID: r.NativeRepositoryID, NativeConfigSHA256: r.NativeConfigSHA256})
	}
	if !validDisk(d) {
		return ErrBinding
	}
	data, e := json.Marshal(d)
	if e != nil || len(data) > 64<<10 {
		return ErrBinding
	}
	if privatefs.CreateBundle(destination, "agent-secret-bindings-v1", map[string][]byte{"bindings.json": data}) != nil {
		return ErrBinding
	}
	return nil
}
func Open(directory string) (*Registry, error) {
	files, e := privatefs.ReadBundle(directory, "agent-secret-bindings-v1", []string{"bindings.json"})
	if e != nil {
		return nil, ErrBinding
	}
	var d disk
	if len(files["bindings.json"]) > 64<<10 || strictjson.Decode(files["bindings.json"], &d) != nil || !validDisk(d) {
		return nil, ErrBinding
	}
	return &Registry{bindings: d.Bindings}, nil
}

// Merge joins separately opened registries under the rules of one bundle.
func Merge(registries ...*Registry) (*Registry, error) {
	d := disk{Format: 1}
	for _, r := range registries {
		if r == nil {
			return nil, ErrBinding
		}
		d.Bindings = append(d.Bindings, r.bindings...)
	}
	if !validDisk(d) {
		return nil, ErrBinding
	}
	return &Registry{bindings: d.Bindings}, nil
}

// Policies returns the registered policy IDs in bundle order. It is a private
// configuration view, not an authorization or a wire list.
func (r *Registry) Policies() []string {
	if r == nil {
		return nil
	}
	result := make([]string, 0, len(r.bindings))
	for _, b := range r.bindings {
		result = append(result, b.PolicyID)
	}
	return result
}

// LookupPolicy resolves the single registered agent for one policy. A missing
// or ambiguous registration fails closed: the controller must never guess which
// identity receives a policy's execution.
func (r *Registry) LookupPolicy(policy string) (Binding, error) {
	if r == nil {
		return Binding{}, ErrBinding
	}
	var found record
	count := 0
	for _, b := range r.bindings {
		if b.PolicyID == policy {
			found = b
			count++
		}
	}
	if count != 1 {
		return Binding{}, ErrBinding
	}
	return Binding{record: found, loaded: true}, nil
}

func (r *Registry) Lookup(agent, policy string) (Binding, error) {
	if r == nil {
		return Binding{}, ErrBinding
	}
	for _, b := range r.bindings {
		if b.AgentID == agent && b.PolicyID == policy {
			return Binding{record: b, loaded: true}, nil
		}
	}
	return Binding{}, ErrBinding
}
