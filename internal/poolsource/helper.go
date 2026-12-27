package poolsource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"ur-backupos/internal/rustfsiam"
	"ur-backupos/internal/secrets"
)

// Helper is the root side. Endpoint, CA and maintenance key come from the
// unit, never from the request.
type Helper struct {
	Dir              string
	Endpoint, CAPath string
	// Connect opens the engine with the maintenance identity; it runs after
	// the request was checked.
	Connect func() (rustfsiam.Provisioner, error)
	Log     io.Writer
}

// Handle works on the current request once. A finished request is not run
// again, a failed or interrupted one may be. It reports whether the request
// succeeded; every reason in status and log is a fixed text or an HTTP
// status, because engine answers may quote a key.
func (h Helper) Handle(ctx context.Context) bool {
	var r request
	if err := readJSON(h.Dir, requestFile, &r); errors.Is(err, os.ErrNotExist) {
		return true
	} else if err != nil {
		return h.fail("", "request", errors.New("request unreadable"))
	}
	if !r.valid(h.Endpoint) {
		id := ""
		if validID(r.ID) {
			id = r.ID
		}
		return h.fail(id, "request", errors.New("request outside the allowed names and limits"))
	}
	if probe, err := secrets.Seal([]byte("probe"), r.Recipient); err != nil || len(probe) == 0 {
		return h.fail(r.ID, "request", errors.New("vault recipient is not an age public key"))
	}
	var last status
	if readJSON(h.Dir, statusFile, &last) == nil && last.ID == r.ID && last.State == StateDone {
		return true
	}
	current := "start"
	progress := func(step string) {
		current = step
		_ = writeJSON(h.Dir, statusFile, status{State: StateRunning, Step: step, ID: r.ID, At: time.Now().UTC()}, 0o644)
	}
	progress(current)
	storage, err := h.Connect()
	if err != nil {
		return h.fail(r.ID, current, errors.New("maintenance key or engine CA unusable"))
	}
	keys, err := storage.EnsureStorage(ctx, r.spec(h.Endpoint, h.CAPath), progress)
	if err != nil {
		return h.fail(r.ID, current, err)
	}
	defer keys.Clear()
	progress("answer")
	if err = h.answer(r, keys); err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if storage.Admin.RemoveUser(cleanup, string(keys.Access)) != nil {
			err = errors.New("answer not written and new user not removed")
		}
		return h.fail(r.ID, current, err)
	}
	if err = writeJSON(h.Dir, statusFile, status{State: StateDone, Step: "done", ID: r.ID, At: time.Now().UTC()}, 0o644); err != nil {
		fmt.Fprintln(h.Log, "error: status not written")
		return false
	}
	return true
}

func (h Helper) answer(r request, keys rustfsiam.SourceKeys) error {
	plain, err := json.Marshal(answer{Format: format, ID: r.ID, SourceID: r.SourceID, RepositoryID: r.RepositoryID, Endpoint: h.Endpoint,
		Bucket: rustfsiam.SourceBucket(r.SourceID), RetentionDays: r.RetentionDays, QuotaBytes: r.QuotaBytes, AccessKey: keys.Access, SecretKey: keys.Secret})
	defer clear(plain)
	if err != nil {
		return errors.New("answer not encoded")
	}
	sealed, err := secrets.Seal(plain, r.Recipient)
	if err != nil {
		return errors.New("answer not encrypted")
	}
	if writeFile(h.Dir, answerFile, sealed, 0o644) != nil {
		return errors.New("answer not written")
	}
	return nil
}

func (h Helper) fail(id, step string, err error) bool {
	s := status{State: StateFailed, Step: step, ID: id, At: time.Now().UTC(), Error: publicError(err)}
	if errors.Is(err, rustfsiam.ErrUserExists) {
		s.Code = codeUserExists
	}
	fmt.Fprintf(h.Log, "error: %s: %s\n", s.Step, s.Error)
	if writeJSON(h.Dir, statusFile, s, 0o644) != nil {
		fmt.Fprintln(h.Log, "error: status not written")
	}
	return false
}

func publicError(err error) string {
	var http *rustfsiam.StatusError
	var step rustfsiam.StepError
	switch {
	case errors.As(err, &http):
		return fmt.Sprintf("storage engine answered HTTP %d to %s", http.Status, http.Op)
	case errors.As(err, &step):
		return string(step)
	case errors.Is(err, rustfsiam.ErrAdmin):
		return "storage engine not reachable or answer unreadable"
	case errors.Is(err, rustfsiam.ErrUserExists), errors.Unwrap(err) == nil && !errors.Is(err, rustfsiam.ErrProvision):
		return err.Error()
	}
	return "source could not be created"
}
