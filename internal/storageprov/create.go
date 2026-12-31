package storageprov

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
)

// CreateRequest asks to build the first pool on eight empty disks. Targets
// are s0..s7 in this order; Digest is the plan digest the operator approved.
type CreateRequest struct {
	Targets   []Target `json:"targets"`
	Digest    string   `json:"digest"`
	Service   string   `json:"service"`
	MountRoot string   `json:"mount_root"`
	KeyDir    string   `json:"key_dir"`
	Crypttab  string   `json:"crypttab"`
	Fstab     string   `json:"fstab"`
	// PoolFile replaces Crypttab/Fstab when set (appliance, services partition).
	PoolFile string `json:"pool_file,omitempty"`
	// Recipient and BundleOut as in ResetRequest.
	Recipient string `json:"recipient,omitempty"`
	BundleOut string `json:"bundle_out,omitempty"`
	// Progress as in ResetRequest.
	Progress Progress `json:"-"`
	// Ready as in ResetRequest.
	Ready func(context.Context) error `json:"-"`
}

// Create provisions a new pool. Unlike Reset it never destroys anything: an
// existing pool member or a disk with an old LUKS volume refuses the whole
// request. Order: validate, observe, plan and compare with the approved
// digest, apply, persist boot files, start the storage service, rescue
// bundle. The result names the last finished step; after a failure the
// storage service is not started.
func Create(ctx context.Context, r Runner, req CreateRequest) (ResetResult, error) {
	res := ResetResult{Step: "none"}
	req.Progress.tell(StepCheck, 0, 0)
	if !serviceName.MatchString(req.Service) {
		return res, errors.New("service name is invalid")
	}
	if (req.Recipient == "") != (req.BundleOut == "") || (req.BundleOut != "" && (!filepath.IsAbs(req.BundleOut) || filepath.Clean(req.BundleOut) != req.BundleOut)) {
		return res, errors.New("recipient and bundle path must be given together as a clean absolute path")
	}
	if len(req.Targets) != PoolSlots {
		return res, fmt.Errorf("a pool needs exactly %d disks", PoolSlots)
	}
	for i, t := range req.Targets {
		if t.Slot != fmt.Sprintf("s%d", i) {
			return res, errors.New("pool slots must be s0 to s7 in order")
		}
	}
	devices, err := Observe(ctx, r)
	if err != nil {
		return res, err
	}
	members, err := PoolMembers(devices, req.MountRoot)
	if err != nil {
		return res, err
	}
	if len(members) != 0 {
		return res, errors.New("a pool already exists; use the rebuild instead")
	}
	plan, err := BuildPlan(devices, req.Targets)
	if err != nil {
		return res, err
	}
	if plan.Digest != req.Digest {
		return res, errors.New("observed disks differ from the approved plan")
	}
	for _, sp := range plan.Slots {
		if sp.Disposition != Blank {
			return res, fmt.Errorf("slot %s holds an old LUKS volume; creating a pool never overwrites one", sp.Slot)
		}
	}
	// Apply observes again before every slot and stops at any change.
	if _, err := Apply(ctx, r, req.Targets, Confirmation{Digest: plan.Digest, MountRoot: req.MountRoot, KeyDir: req.KeyDir, Progress: req.Progress}); err != nil {
		return res, err
	}
	res.Step, res.Slots = "provisioned", plan.Slots
	req.Progress.tell(StepBoot, 0, 0)
	if err := PersistBoot(ctx, r, req.Targets, BootConfig{Crypttab: req.Crypttab, Fstab: req.Fstab, MountRoot: req.MountRoot, KeyDir: req.KeyDir, PoolFile: req.PoolFile}); err != nil {
		return res, err
	}
	res.Step = "persisted"
	req.Progress.tell(StepService, 0, 0)
	if _, err := r.Run(ctx, nil, "systemctl", "start", req.Service); err != nil {
		return res, errors.New("storage service did not start")
	}
	res.Step, res.BundleRequired = "done", true
	if req.Recipient != "" {
		req.Progress.tell(StepBundle, 0, 0)
		if _, err := CreateBundle(ctx, r, req.Targets, req.KeyDir, req.Recipient, req.BundleOut); err != nil {
			res.Step = "done-without-bundle"
			return res, fmt.Errorf("pool is ready but the rescue bundle failed: %w", err)
		}
		res.BundleRequired = false
	}
	if req.Ready != nil {
		req.Progress.tell(StepReady, 0, 0)
		if err := req.Ready(ctx); err != nil {
			return res, err
		}
	}
	return res, nil
}
