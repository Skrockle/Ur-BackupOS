package storageprov

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
)

// CreateRequest asks to build the first pool on empty disks. Targets are all
// slots of the layout in order; Digest is the PlanPool digest the operator
// approved. Without a layout it is the standard pool.
type CreateRequest struct {
	Targets   []Target `json:"targets"`
	Digest    string   `json:"digest"`
	Shape     Shape    `json:"shape,omitzero"`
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

// PoolPlan is what building a pool would do. Digest covers the disks, the
// layout and the reserve disks.
type PoolPlan struct {
	Plan
	Shape  Shape  `json:"shape"`
	Usable uint64 `json:"usable"` // before file system overhead
	disks  string // digest of the slots alone, as Apply compares it
}

// PlanPool checks everything about a new pool without changing anything. For
// the standard pool the digest is the one of BuildPlan.
func PlanPool(devices []Device, targets []Target, shape Shape) (PoolPlan, error) {
	shape = shape.orStandard()
	if err := shape.check(); err != nil {
		return PoolPlan{}, err
	}
	names := shape.Layout.SlotNames()
	if len(targets) != len(names) {
		return PoolPlan{}, fmt.Errorf("this layout needs exactly %d disks", len(names))
	}
	for i, t := range targets {
		if t.Slot != names[i] {
			return PoolPlan{}, fmt.Errorf("pool slots must be s0 to s%d in order", len(names)-1)
		}
	}
	plan, err := BuildPlan(devices, targets)
	if err != nil {
		return PoolPlan{}, err
	}
	smallest := plan.Slots[0].Size
	for _, sp := range plan.Slots {
		if sp.Disposition != Blank {
			return PoolPlan{}, fmt.Errorf("slot %s holds an old LUKS volume; creating a pool never overwrites one", sp.Slot)
		}
		smallest = min(smallest, sp.Size)
	}
	reserve := make([]SlotPlan, 0, len(shape.Reserve))
	for _, serial := range shape.Reserve {
		sp, err := classify(devices, serial)
		switch {
		case err != nil:
			return PoolPlan{}, err
		case sp.Disposition != Blank:
			return PoolPlan{}, fmt.Errorf("reserve disk %s holds an old LUKS volume", serial)
		case sp.Size < smallest:
			return PoolPlan{}, fmt.Errorf("reserve disk %s is smaller than every disk of the pool and could replace none", serial)
		case slices.ContainsFunc(targets, func(t Target) bool { return t.Serial == serial }):
			return PoolPlan{}, fmt.Errorf("disk %s is a slot and a reserve disk", serial)
		}
		reserve = append(reserve, sp)
	}
	disks := plan.Digest
	if !shape.standard() {
		plan.Digest = shapeDigest("pool-create:", plan.Digest, shape.Layout, reserve)
	}
	return PoolPlan{Plan: plan, Shape: shape, Usable: shape.Layout.Usable(smallest), disks: disks}, nil
}

func shapeDigest(purpose string, parts ...any) string {
	raw, _ := json.Marshal(parts)
	sum := sha256.Sum256(append([]byte(purpose), raw...))
	return hex.EncodeToString(sum[:])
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
	if req.PoolFile == "" && !req.Shape.orStandard().standard() {
		return res, errNeedsPoolFile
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
	plan, err := PlanPool(devices, req.Targets, req.Shape)
	if err != nil {
		return res, err
	}
	if plan.Digest != req.Digest {
		return res, errors.New("observed disks differ from the approved plan")
	}
	// Apply observes again before every slot and stops at any change.
	if _, err := Apply(ctx, r, req.Targets, Confirmation{Digest: plan.disks, MountRoot: req.MountRoot, KeyDir: req.KeyDir, Progress: req.Progress}); err != nil {
		return res, err
	}
	res.Step, res.Slots = "provisioned", plan.Slots
	req.Progress.tell(StepBoot, 0, 0)
	if err := PersistBoot(ctx, r, req.Targets, BootConfig{Crypttab: req.Crypttab, Fstab: req.Fstab, MountRoot: req.MountRoot, KeyDir: req.KeyDir, PoolFile: req.PoolFile, Shape: plan.Shape}); err != nil {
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
		if _, err := CreateBundle(ctx, r, req.Targets, plan.Shape, req.KeyDir, req.Recipient, req.BundleOut); err != nil {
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
