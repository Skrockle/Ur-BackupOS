// Package poolsource is the handoff between the unprivileged server and the
// root helper urbackupos-pool-source, which creates bucket, quota, policy and
// user of one source on the pool. The server never holds the maintenance
// identity; the helper never opens state or vault. The new S3 keys cross the
// spool only encrypted to the vault recipient.
// Rationale: docs/architecture/2026-12-27-pool-web-setup.md.
package poolsource

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/rustfsiam"
	"ur-backupos/internal/strictjson"
)

const (
	requestFile = "request.json"
	statusFile  = "status.json"
	answerFile  = "answer.age"
	format      = 1
	maxFile     = 8 << 10
)

// Status values of the helper.
const (
	StateRunning = "running"
	StateDone    = "done"
	StateFailed  = "failed"
)

// codeUserExists tells the server that the engine user exists already: the
// server repeats with Replace when its vault does not hold the keys.
const codeUserExists = "user_exists"

type request struct {
	Format        int    `json:"format"`
	ID            string `json:"id"`
	SourceID      string `json:"source_id"`
	RepositoryID  string `json:"repository_id"`
	RetentionDays int    `json:"retention_days"`
	QuotaBytes    uint64 `json:"quota_bytes"`
	Recipient     string `json:"vault_recipient"`
	Replace       bool   `json:"replace_user"`
}

type status struct {
	State string    `json:"state"`
	Step  string    `json:"step"`
	ID    string    `json:"id"`
	At    time.Time `json:"at"`
	Code  string    `json:"code,omitempty"`
	Error string    `json:"error,omitempty"`
}

// answer is only ever written encrypted.
type answer struct {
	Format        int    `json:"format"`
	ID            string `json:"id"`
	SourceID      string `json:"source_id"`
	RepositoryID  string `json:"repository_id"`
	Endpoint      string `json:"s3_endpoint"`
	Bucket        string `json:"s3_bucket"`
	RetentionDays int    `json:"retention_days"`
	QuotaBytes    uint64 `json:"quota_bytes"`
	AccessKey     []byte `json:"access_key"`
	SecretKey     []byte `json:"secret_key"`
}

func validID(id string) bool {
	raw, err := hex.DecodeString(id)
	return err == nil && len(raw) == 16 && hex.EncodeToString(raw) == id
}

func newID() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", errors.New("generate request ID")
	}
	return hex.EncodeToString(raw), nil
}

func (r request) spec(endpoint, ca string) rustfsiam.StorageSpec {
	return rustfsiam.StorageSpec{SourceID: r.SourceID, Endpoint: endpoint, CACertPath: ca, RetentionDays: r.RetentionDays, QuotaBytes: r.QuotaBytes, ReplaceUser: r.Replace}
}

func (r request) valid(endpoint string) bool {
	return r.Format == format && validID(r.ID) && identifiers.Valid(r.RepositoryID) && r.spec(endpoint, "").Valid()
}

// readFile reads one bounded regular spool file without following symlinks.
func readFile(dir, name string) ([]byte, error) {
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_RDONLY|oNoFollow, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxFile {
		return nil, errors.New("spool file must be a small regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil || len(data) > maxFile {
		return nil, errors.New("spool file unreadable")
	}
	return data, nil
}

func readJSON(dir, name string, into any) error {
	data, err := readFile(dir, name)
	if err != nil {
		return err
	}
	if strictjson.Decode(data, into) != nil {
		return errors.New("spool file malformed")
	}
	return nil
}

// writeFile creates the file exclusively under a random name, flushes it and
// renames it over the target. The directory is private to the server user, so
// a readable mode lets the server read what the root helper wrote.
func writeFile(dir, name string, data []byte, mode os.FileMode) error {
	suffix, err := newID()
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, name+"."+suffix+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|oNoFollow, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	err = errors.Join(err, f.Chmod(mode), f.Sync(), f.Close())
	if err == nil {
		err = os.Rename(tmp, filepath.Join(dir, name))
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return privatefs.SyncDirectory(dir)
}

func writeJSON(dir, name string, value any, mode os.FileMode) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return writeFile(dir, name, data, mode)
}
