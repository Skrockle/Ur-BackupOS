package storageprov

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Member is one provisioned data slot of the running pool, observed from the
// open mapper, never from a name the caller supplies.
type Member struct {
	Slot   string `json:"slot"`
	Serial string `json:"serial"`
	UUID   string `json:"uuid"`
}

var serviceName = regexp.MustCompile(`^[a-zA-Z0-9_.@-]{1,64}\.service$`)

// PoolMembers lists the provisioned slots: an open LUKS disk whose mapper
// ubos-<slot> is mounted at mountRoot/<slot>. It refuses anything unusual.
func PoolMembers(devices []Device, mountRoot string) ([]Member, error) {
	var out []Member
	for _, d := range devices {
		if d.Type != "disk" || d.FSType != "crypto_LUKS" || len(d.Children) != 1 {
			continue
		}
		c := d.Children[0]
		slot := strings.TrimPrefix(c.Name, "ubos-")
		if c.Type != "crypt" || !strings.HasPrefix(c.Name, "ubos-") || !slotName.MatchString(slot) {
			continue
		}
		if len(c.Mounts) != 1 || c.Mounts[0] != filepath.Join(mountRoot, slot) || !uuidName.MatchString(d.UUID) || !serialName.MatchString(d.Serial) {
			return nil, fmt.Errorf("slot %s is not mounted as expected", slot)
		}
		out = append(out, Member{Slot: slot, Serial: d.Serial, UUID: d.UUID})
	}
	slices.SortFunc(out, func(a, b Member) int { return compareSlots(a.Slot, b.Slot) })
	return out, nil
}

// ResetDigest binds an approval to exactly these members, their serials and
// the LUKS volumes that will be destroyed.
func ResetDigest(members []Member) string {
	raw, _ := json.Marshal(members)
	sum := sha256.Sum256(append([]byte("pool-reset:"), raw...))
	return hex.EncodeToString(sum[:])
}

// PoolResetDigest is ResetDigest for a pool of any shape; for the standard
// pool both are the same.
func PoolResetDigest(members []Member, shape Shape) string {
	if shape = shape.orStandard(); shape.standard() {
		return ResetDigest(members)
	}
	return shapeDigest("pool-reset:", members, shape)
}

// recordedShape reads the shape of the pool to rebuild. Without a pool file
// (crypttab, or not written yet) it is the standard pool; a pool file that
// cannot be trusted is an error, because the shape is then unknown.
func recordedShape(path string) (Shape, error) {
	if path == "" {
		return Shape{Layout: StandardLayout()}, nil
	}
	pool, err := ReadPool(path)
	if errors.Is(err, os.ErrNotExist) {
		return Shape{Layout: StandardLayout()}, nil
	}
	return pool.Shape, err
}

// ResetRequest asks to rebuild the running pool on its current disks.
type ResetRequest struct {
	Digest    string `json:"digest"`
	Service   string `json:"service"`
	MountRoot string `json:"mount_root"`
	KeyDir    string `json:"key_dir"`
	Crypttab  string `json:"crypttab"`
	Fstab     string `json:"fstab"`
	// PoolFile replaces Crypttab/Fstab when set (appliance, services partition).
	PoolFile string `json:"pool_file,omitempty"`
	// Recipient (age public key) and BundleOut, both optional and only
	// together: a rescue bundle for the new keys is written when the pool is
	// ready, so the operator is not left with a pool nobody can recover.
	Recipient string `json:"recipient,omitempty"`
	BundleOut string `json:"bundle_out,omitempty"`
	// Progress is told every step as it begins; nil is fine.
	Progress Progress `json:"-"`
	// Ready waits, as the last step, until the started service answers; nil
	// takes the start itself for it.
	Ready func(context.Context) error `json:"-"`
}

// ResetResult says how far the reset got. Step is the last finished step.
type ResetResult struct {
	Step           string     `json:"step"`
	Slots          []SlotPlan `json:"slots,omitempty"`
	BundleRequired bool       `json:"bundle_required"`
}

// Reset destroys all data of the running pool and provisions the same
// disks again in the recorded shape. Reserve disks stay untouched. It stops at the first problem and reports the finished step;
// it never starts the storage service after a failure. Order: observe and
// compare with the approved digest, stop the service, release every slot,
// plan and apply with the observed old LUKS uuids, persist boot files, start
// the service. The caller must hold an explicit approval of this digest.
func Reset(ctx context.Context, r Runner, req ResetRequest) (ResetResult, error) {
	res := ResetResult{Step: "none"}
	req.Progress.tell(StepCheck, 0, 0)
	if !serviceName.MatchString(req.Service) {
		return res, errors.New("service name is invalid")
	}
	if (req.Recipient == "") != (req.BundleOut == "") || (req.BundleOut != "" && (!filepath.IsAbs(req.BundleOut) || filepath.Clean(req.BundleOut) != req.BundleOut)) {
		return res, errors.New("recipient and bundle path must be given together as a clean absolute path")
	}
	devices, err := Observe(ctx, r)
	if err != nil {
		return res, err
	}
	members, err := PoolMembers(devices, req.MountRoot)
	if err != nil {
		return res, err
	}
	shape, err := recordedShape(req.PoolFile)
	if err != nil {
		return res, err
	}
	names := shape.Layout.SlotNames()
	if len(members) != len(names) {
		return res, fmt.Errorf("expected %d pool members, observed %d", len(names), len(members))
	}
	for i, m := range members {
		if m.Slot != names[i] {
			return res, errors.New("pool slots do not match the recorded layout")
		}
	}
	if PoolResetDigest(members, shape) != req.Digest {
		return res, errors.New("observed pool differs from the approved plan")
	}
	targets := make([]Target, len(members))
	for i, m := range members {
		targets[i] = Target{Slot: m.Slot, Serial: m.Serial}
	}
	req.Progress.tell(StepStop, 0, 0)
	if _, err := r.Run(ctx, nil, "systemctl", "stop", req.Service); err != nil {
		return res, errors.New("storage service could not be stopped")
	}
	res.Step = "service-stopped"
	req.Progress.tell(StepRelease, 0, 0)
	if err := Release(ctx, r, targets, req.MountRoot); err != nil {
		return res, err
	}
	res.Step = "released"
	devices, err = Observe(ctx, r)
	if err != nil {
		return res, err
	}
	plan, err := BuildPlan(devices, targets)
	if err != nil {
		return res, err
	}
	// Only the volumes that were just released may be overwritten.
	old := map[string]string{}
	for i, sp := range plan.Slots {
		if sp.Disposition == OldLUKS {
			if sp.OldUUID != members[i].UUID {
				return res, fmt.Errorf("slot %s holds a different LUKS volume than approved", sp.Slot)
			}
			old[sp.Slot] = sp.OldUUID
		}
	}
	if _, err := Apply(ctx, r, targets, Confirmation{Digest: plan.Digest, OldLUKS: old, MountRoot: req.MountRoot, KeyDir: req.KeyDir, Progress: req.Progress}); err != nil {
		return res, err
	}
	res.Step, res.Slots = "provisioned", plan.Slots
	req.Progress.tell(StepBoot, 0, 0)
	if err := PersistBoot(ctx, r, targets, BootConfig{Crypttab: req.Crypttab, Fstab: req.Fstab, MountRoot: req.MountRoot, KeyDir: req.KeyDir, PoolFile: req.PoolFile, Shape: shape}); err != nil {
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
		if _, err := CreateBundle(ctx, r, targets, shape, req.KeyDir, req.Recipient, req.BundleOut); err != nil {
			// The pool itself is fine; the status keeps bundle_required.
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
