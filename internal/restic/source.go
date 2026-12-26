package restic

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/sourceexec"
	"ur-backupos/internal/sourceguard"
	"ur-backupos/internal/sourceprofile"
	"ur-backupos/internal/state"
)

// SourceProcessConfig is private controller configuration, never a wire input.
// Scratch must not expose the protected execution journal to the native worker.
type SourceProcessConfig struct {
	Binary           string `json:"binary"`
	SHA256           string `json:"sha256"`
	ScratchDirectory string `json:"scratch_directory"`
	MaximumMillis    int64  `json:"maximum_millis"`
}
type sourceProcess struct {
	mu                     sync.Mutex
	config                 SourceProcessConfig
	binary, guard, scratch *os.File
	root                   *os.Root
	profiles               map[string]*sourceprofile.Handle
	descriptions           map[string]*sourceprofile.Description
}

func validateSourceConfig(c Config) error {
	s := c.SourceProcess
	if c.Store == nil || s == nil || !filepath.IsAbs(s.Binary) || filepath.Clean(s.Binary) != s.Binary || !digestID(s.SHA256) || s.MaximumMillis < 1 || s.MaximumMillis > int64(7*24*time.Hour/time.Millisecond) {
		return ErrUnavailable
	}
	canonical, err := privatefs.Destination(s.ScratchDirectory)
	if err != nil || canonical != s.ScratchDirectory || s.ScratchDirectory == string(filepath.Separator) {
		return ErrUnavailable
	}
	for _, p := range []string{c.Store.Directory(), c.RuntimeDirectory, c.VaultIdentity, c.Binary, s.Binary} {
		if contained(p, s.ScratchDirectory) || contained(s.ScratchDirectory, p) {
			return ErrIdentity
		}
	}
	return nil
}
func openSourceProcess(c Config, create bool) (owner *sourceProcess, result error) {
	if c.SourceProcess == nil {
		return nil, nil
	}
	if _, err := sourceguard.ABI(); err != nil {
		return nil, ErrUnavailable
	}
	s := &sourceProcess{config: *c.SourceProcess, profiles: map[string]*sourceprofile.Handle{}, descriptions: map[string]*sourceprofile.Description{}}
	defer func() {
		if result != nil {
			s.close()
		}
	}()
	var err error
	s.binary, err = nativeexec.OpenBinary(s.config.Binary, s.config.SHA256)
	if err != nil {
		return nil, ErrUnavailable
	}
	if create {
		if err = os.Mkdir(s.config.ScratchDirectory, 0o700); err != nil {
			return nil, ErrUnavailable
		}
		if err = os.Mkdir(filepath.Join(s.config.ScratchDirectory, "tmp"), 0o700); err != nil {
			return nil, ErrUnavailable
		}
	}
	if privateDirectory(s.config.ScratchDirectory) != nil || privateDirectory(filepath.Join(s.config.ScratchDirectory, "tmp")) != nil {
		return nil, ErrUnavailable
	}
	s.root, err = os.OpenRoot(s.config.ScratchDirectory)
	if err != nil {
		return nil, ErrUnavailable
	}
	s.guard, err = privatefs.Lock(s.root, "source-exec.guard")
	if err != nil {
		return nil, ErrUncertain
	}
	s.scratch, err = s.root.Open(".")
	if err != nil {
		return nil, ErrUnavailable
	}
	for _, b := range c.Bindings {
		if b.RestoreOnly {
			// A restore-only binding owns no source profile and no local source
			// root; the restore launcher opens only repository and target.
			continue
		}
		for _, protected := range []string{c.Store.Directory(), c.RuntimeDirectory, c.VaultIdentity, b.SourcePath, b.RepositoryPath, s.config.ScratchDirectory} {
			if contained(b.SourceProfileDirectory, protected) || contained(protected, b.SourceProfileDirectory) {
				return nil, ErrIdentity
			}
		}
		if checkSourceDigest(b) != nil {
			return nil, ErrIdentity
		}
		binding := agentwire.Binding{SourceID: b.SourceID, RepositoryID: b.RepositoryID, PolicyIDs: []string{b.PolicyID}}
		description, err := sourceprofile.Describe(b.SourceProfileDirectory, binding, []string{c.Store.Directory(), c.RuntimeDirectory, c.VaultIdentity, b.RepositoryPath, s.config.ScratchDirectory, c.Binary, s.config.Binary})
		if err != nil {
			return nil, ErrUnavailable
		}
		if description.Fingerprint() != b.SourceProfileSHA256 {
			return nil, ErrIdentity
		}
		profile := description.Profile()
		if profile.Root != b.SourcePath || len(profile.Paths) != 1 || profile.Paths[0] != "." {
			return nil, ErrIdentity
		}
		s.descriptions[b.PolicyID] = description
		// Keep healthy roots pinned as before. Source loss/replacement blocks
		// backup capability, but not read-only recovery of the existing runtime.
		handle, err := description.Open()
		if err != nil {
			if create || checkSourceDigest(b) != nil {
				return nil, ErrUnavailable
			}
		} else {
			s.profiles[b.PolicyID] = handle
		}
	}
	return s, nil
}
func checkSourceDigest(b Binding) error {
	files, err := privatefs.ReadBundle(b.SourceProfileDirectory, "agent-source-profile-v1", []string{"profile.json"})
	if err != nil {
		return ErrIdentity
	}
	sum := sha256.Sum256(files["profile.json"])
	if hex.EncodeToString(sum[:]) != b.SourceProfileSHA256 {
		return ErrIdentity
	}
	return nil
}
func (s *sourceProcess) close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var result error
	for _, h := range s.profiles {
		result = errors.Join(result, h.Close())
	}
	for _, f := range []*os.File{s.binary, s.guard, s.scratch} {
		if f != nil {
			result = errors.Join(result, f.Close())
		}
	}
	if s.root != nil {
		result = errors.Join(result, s.root.Close())
	}
	return result
}

func (s *sourceProcess) profile(b Binding) (*sourceprofile.Handle, error) {
	if s == nil || checkSourceDigest(b) != nil {
		return nil, ErrUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if h := s.profiles[b.PolicyID]; h != nil {
		if h.Check() != nil {
			return nil, ErrUnavailable
		}
		return h, nil
	}
	d := s.descriptions[b.PolicyID]
	if d == nil {
		return nil, ErrUnavailable
	}
	h, err := d.Open()
	if err != nil {
		return nil, ErrUnavailable
	}
	s.profiles[b.PolicyID] = h
	return h, nil
}
func (s *sourceProcess) invoke(ctx context.Context, e *engine, store *state.Store, b Binding, c state.Claim, instance string, password []byte) (nativeResult, error) {
	failed := nativeResult{Exit: -1, Quiet: true}
	if nativeexec.VerifyBinary(s.binary, s.config.SHA256) != nil || !c.StartBeforeKnown || len(password) < 1 || len(password) > 1024 || bytes.ContainsAny(password, "\r\n\x00") || checkSourceDigest(b) != nil || verifyConfig(b) != nil {
		return failed, ErrUnavailable
	}
	profile, err := s.profile(b)
	if err != nil {
		return failed, ErrUnavailable
	}
	selected, err := profile.Profile()
	if err != nil {
		return failed, ErrUnavailable
	}
	source, err := profile.DuplicateRootForExec()
	if err != nil {
		return failed, ErrUnavailable
	}
	defer source.Close()
	plan := sourceexec.Plan{Format: 1, Instance: instance, Profile: selected, Binding: agentwire.Binding{SourceID: b.SourceID, RepositoryID: b.RepositoryID, PolicyIDs: []string{b.PolicyID}}, MaximumMillis: s.config.MaximumMillis, StartBefore: c.StartBefore}
	return s.invokeOwned(ctx, e, store, b, c, password, source, ownedLaunch{backup: &plan})
}

type ownedLaunch struct {
	backup  *sourceexec.Plan
	restore *sourceexec.RestorePlan
	creds   *s3Credentials
}

func (s *sourceProcess) invokeOwned(ctx context.Context, e *engine, store *state.Store, b Binding, c state.Claim, password []byte, root *os.File, launch ownedLaunch) (nativeResult, error) {
	failed := nativeResult{Exit: -1, Quiet: true}
	if s == nil || root == nil || (launch.backup == nil) == (launch.restore == nil) || nativeexec.VerifyBinary(s.binary, s.config.SHA256) != nil || nativeexec.VerifyBinary(e.binary, LinuxAMD64Digest) != nil || !c.StartBeforeKnown || len(password) < 1 || len(password) > 1024 || bytes.ContainsAny(password, "\r\n\x00") || verifyConfig(b) != nil {
		return failed, ErrUnavailable
	}
	repositoryPath := b.RepositoryPath
	if networkRepository(b) {
		// Only a restore reads a network repository through the owned process:
		// it receives one private read channel instead of a repository copy.
		if launch.restore == nil || !launch.restore.Channel {
			return failed, ErrUnavailable
		}
		channel, err := openRestoreChannel(ctx, e.runtime, b, launch.creds)
		if err != nil {
			return failed, ErrUnavailable
		}
		defer channel.close()
		repositoryPath = channel.directory
	}
	repository, err := os.Open(repositoryPath)
	if err != nil {
		return failed, ErrUnavailable
	}
	defer repository.Close()
	passwordRead, passwordWrite, err := os.Pipe()
	if err != nil {
		return failed, ErrUnavailable
	}
	defer passwordRead.Close()
	secret := append(append([]byte(nil), password...), '\n')
	_, err = passwordWrite.Write(secret)
	clear(secret)
	closed := passwordWrite.Close()
	if err != nil || closed != nil {
		return failed, ErrUnavailable
	}
	controlRead, controlWrite, err := os.Pipe()
	if err != nil {
		return failed, ErrUnavailable
	}
	defer controlRead.Close()
	defer controlWrite.Close()
	receiptRead, receiptWrite, err := os.Pipe()
	if err != nil {
		return failed, ErrUnavailable
	}
	defer receiptRead.Close()
	defer receiptWrite.Close()
	processCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var cmd *exec.Cmd
	if launch.restore != nil {
		cmd, err = sourceexec.CommandRestoreOwned(processCtx, s.binary, e.binary, passwordRead, root, repository, s.scratch, controlRead, s.guard, receiptWrite, s.config.ScratchDirectory)
	} else {
		cmd, err = sourceexec.CommandOwned(processCtx, s.binary, e.binary, passwordRead, root, repository, s.scratch, controlRead, s.guard, receiptWrite, s.config.ScratchDirectory)
	}
	if err != nil {
		return failed, ErrUnavailable
	}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return cmd.Process.Signal(os.Interrupt)
	}
	var progress *progressOutput
	out := &boundedOutput{cancel: cancel}
	stderr := &boundedOutput{cancel: cancel}
	cmd.Stdout, cmd.Stderr = out, stderr
	if launch.backup != nil {
		progress = &progressOutput{cancel: cancel}
		cmd.Stdout = progress
	}
	if ctx.Err() != nil {
		return failed, ErrUnavailable
	}
	if !c.StartBefore.IsZero() && !time.Now().Before(c.StartBefore) {
		return failed, ErrStartWindow
	}
	operation := "backup"
	if launch.restore != nil {
		operation = "restore"
	}
	observe := func() (agentwire.Offer, error) {
		current, err := store.InspectClaim(processCtx, c, time.Now().UTC())
		if err != nil || current.Reconciling || current.Kind != operation || current.PolicyID != b.PolicyID || !current.StartBeforeKnown {
			return agentwire.Offer{}, ErrUnavailable
		}
		return agentwire.Offer{ProtocolVersion: agentwire.OfferVersion, JobID: current.ID, ExecutionID: current.ExecutionID, PolicyID: current.PolicyID, SourceID: b.SourceID, RepositoryID: b.RepositoryID, Operation: operation, LeaseUntil: current.LeaseUntil, StartBefore: current.StartBefore}, nil
	}
	currentOffer, err := observe()
	if err != nil {
		return failed, ErrUnavailable
	}
	if launch.backup != nil {
		launch.backup.Offer = currentOffer
	} else {
		launch.restore.Offer = currentOffer
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err = cmd.Start(); err != nil {
		return failed, ErrUnavailable
	}
	controlRead.Close()
	receiptWrite.Close()
	feedCtx, stopFeed := context.WithCancel(processCtx)
	feedDone := make(chan error, 1)
	go func() {
		if launch.restore != nil {
			feedDone <- sourceexec.FeedRestore(feedCtx, controlWrite, *launch.restore, observe)
		} else {
			feedDone <- sourceexec.Feed(feedCtx, controlWrite, *launch.backup, observe)
		}
	}()
	waitErr := cmd.Wait()
	stopFeed()
	<-feedDone
	result := nativeResult{Exit: exitCode(waitErr), Started: true}
	if receiptRead.SetReadDeadline(time.Now().Add(time.Second)) != nil {
		return result, ErrUncertain
	}
	data, readErr := io.ReadAll(io.LimitReader(receiptRead, sourceexec.MaxReceiptBytes+1))
	receipt, receiptErr := sourceexec.DecodeReceipt(data, c.ExecutionID, result.Exit)
	if readErr != nil || receiptErr != nil || !platformQuiet(cmd.Process.Pid) {
		return result, ErrUncertain
	}
	result = nativeReceiptResult(receipt)
	if !result.Started {
		if result.Quiet && !c.StartBefore.IsZero() && !time.Now().Before(c.StartBefore) {
			return result, ErrStartWindow
		}
		return result, ErrEngine
	}
	if progress != nil {
		if progress.finish() != nil {
			return result, ErrProtocol
		}
		out.Buffer.Write(progress.summary)
	}
	if bytes.Contains(out.Bytes(), password) || bytes.Contains(stderr.Bytes(), password) {
		return result, ErrProtocol
	}
	result.Stdout = append([]byte(nil), out.Bytes()...)
	if waitErr != nil || processCtx.Err() != nil || !result.Quiet {
		return result, ErrEngine
	}
	return result, nil
}

func nativeReceiptResult(receipt sourceexec.Receipt) nativeResult {
	exit := receipt.Exit
	if !receipt.Started {
		exit = -1
	}
	return nativeResult{Exit: exit, Started: receipt.Started, Quiet: receipt.Quiescent}
}
