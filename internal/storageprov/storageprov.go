// Package storageprov plans and applies the provisioning of RustFS data
// slots (one LUKS2 container with XFS per whole disk). It is the logic of a
// narrow privileged helper: every command goes through the Runner interface,
// disks are named only by stable serial number, and every write is preceded
// by a fresh observation that must match the operator-approved plan digest.
package storageprov

import (
	"context"
	"crypto/rand"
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
	"time"
)

// Runner executes one fixed command. stdin may carry secrets (never argv).
type Runner interface {
	Run(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error)
}

// Device is one lsblk node. Only fields needed for safety decisions.
type Device struct {
	Name      string   `json:"name"`
	Type      string   `json:"type"`
	Size      uint64   `json:"size"`
	Serial    string   `json:"serial"`
	WWN       string   `json:"wwn"`
	FSType    string   `json:"fstype"`
	PTType    string   `json:"pttype"`
	UUID      string   `json:"uuid"`
	Mounts    []string `json:"mountpoints"`
	Children  []Device `json:"children"`
	ReadOnly  bool     `json:"ro"`
	Removable bool     `json:"rm"`
}

// Observe reads the block device tree.
func Observe(ctx context.Context, r Runner) ([]Device, error) {
	out, err := r.Run(ctx, nil, "lsblk", "--json", "--bytes", "--tree", "-o", "NAME,TYPE,SIZE,SERIAL,WWN,FSTYPE,PTTYPE,UUID,MOUNTPOINTS,RO,RM")
	if err != nil {
		return nil, errors.New("block device observation failed")
	}
	var parsed struct {
		Devices []Device `json:"blockdevices"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, errors.New("block device observation is not valid")
	}
	return parsed.Devices, nil
}

// Disposition says what a planned slot disk contains.
type Disposition string

const (
	Blank   Disposition = "blank"
	OldLUKS Disposition = "old-luks" // overwritten only with a matching confirmation
)

// SlotPlan is the observed state of one target disk.
type SlotPlan struct {
	Slot        string      `json:"slot"`
	Serial      string      `json:"serial"`
	Size        uint64      `json:"size"`
	Disposition Disposition `json:"disposition"`
	OldUUID     string      `json:"old_uuid,omitempty"`
}

// Plan is the read-only result presented to the operator.
type Plan struct {
	Slots  []SlotPlan `json:"slots"`
	Digest string     `json:"digest"`
}

// Target names one slot by stable serial.
type Target struct {
	Slot   string `json:"slot"`
	Serial string `json:"serial"`
}

var (
	slotName   = regexp.MustCompile(`^s(0|[1-9][0-9]{0,3})$`)
	serialName = regexp.MustCompile(`^[A-Za-z0-9._-]{4,64}$`)
	uuidName   = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
)

// BuildPlan classifies every target disk or refuses the whole plan.
func BuildPlan(devices []Device, targets []Target) (Plan, error) {
	if len(targets) == 0 || len(targets) > MaxPoolDisks {
		return Plan{}, fmt.Errorf("between 1 and %d slots are required", MaxPoolDisks)
	}
	slots, serials := map[string]bool{}, map[string]bool{}
	var plan Plan
	for _, t := range targets {
		if !slotName.MatchString(t.Slot) || !serialName.MatchString(t.Serial) || slots[t.Slot] || serials[t.Serial] {
			return Plan{}, errors.New("slot or serial is invalid or duplicated")
		}
		slots[t.Slot], serials[t.Serial] = true, true
		sp, err := classify(devices, t.Serial)
		if err != nil {
			return Plan{}, err
		}
		sp.Slot = t.Slot
		plan.Slots = append(plan.Slots, sp)
	}
	slices.SortFunc(plan.Slots, func(a, b SlotPlan) int { return compareSlots(a.Slot, b.Slot) })
	raw, _ := json.Marshal(plan.Slots)
	sum := sha256.Sum256(raw)
	plan.Digest = hex.EncodeToString(sum[:])
	return plan, nil
}

// classify finds the one disk with this serial and says what it holds, or
// refuses a disk that must not be used.
func classify(devices []Device, serial string) (SlotPlan, error) {
	var found []Device
	for _, d := range devices {
		if d.Serial == serial {
			found = append(found, d)
		}
	}
	if len(found) != 1 {
		return SlotPlan{}, fmt.Errorf("serial %s does not identify exactly one disk", serial)
	}
	d := found[0]
	if d.Type != "disk" || d.Size == 0 || d.ReadOnly || d.Removable {
		return SlotPlan{}, fmt.Errorf("serial %s is not a writable fixed whole disk", serial)
	}
	if inUse(d) {
		return SlotPlan{}, fmt.Errorf("serial %s is mounted or in use", serial)
	}
	sp := SlotPlan{Serial: serial, Size: d.Size}
	switch {
	case len(d.Children) == 0 && d.FSType == "" && d.PTType == "":
		sp.Disposition = Blank
	case d.FSType == "crypto_LUKS" && uuidName.MatchString(d.UUID):
		sp.Disposition, sp.OldUUID = OldLUKS, d.UUID
	default:
		return SlotPlan{}, fmt.Errorf("serial %s carries a signature or partitions that this tool never overwrites", serial)
	}
	return sp, nil
}

// inUse is true if the disk or any descendant is mounted. Open LUKS mappers
// below a disk count as use as well.
func inUse(d Device) bool {
	for _, m := range d.Mounts {
		if m != "" {
			return true
		}
	}
	for _, c := range d.Children {
		if c.Type == "crypt" || c.Type == "lvm" || c.Type == "md" || inUse(c) {
			return true
		}
	}
	return false
}

// Confirmation approves a plan: its digest, plus for each slot with an old
// LUKS signature the exact UUID that may be destroyed.
type Confirmation struct {
	Digest    string            `json:"digest"`
	OldLUKS   map[string]string `json:"old_luks"` // slot -> uuid
	MountRoot string            `json:"mount_root"`
	KeyDir    string            `json:"key_dir"`
	// Progress is told how many slots are finished; it changes nothing.
	Progress Progress `json:"-"`
}

// Apply re-observes, requires the identical plan, and provisions each slot.
func Apply(ctx context.Context, r Runner, targets []Target, c Confirmation) (Plan, error) {
	if !filepath.IsAbs(c.MountRoot) || !filepath.IsAbs(c.KeyDir) || filepath.Clean(c.MountRoot) != c.MountRoot || filepath.Clean(c.KeyDir) != c.KeyDir {
		return Plan{}, errors.New("mount root and key directory must be clean absolute paths")
	}
	devices, err := Observe(ctx, r)
	if err != nil {
		return Plan{}, err
	}
	plan, err := BuildPlan(devices, targets)
	if err != nil {
		return Plan{}, err
	}
	if plan.Digest != c.Digest {
		return Plan{}, errors.New("observed state differs from the approved plan")
	}
	for _, sp := range plan.Slots {
		if sp.Disposition == OldLUKS && c.OldLUKS[sp.Slot] != sp.OldUUID {
			return Plan{}, fmt.Errorf("slot %s holds an old LUKS volume that is not confirmed by uuid", sp.Slot)
		}
	}
	if err := os.MkdirAll(c.KeyDir, 0o700); err != nil {
		return Plan{}, errors.New("key directory is not usable")
	}
	bySlot := map[string]Target{}
	for _, t := range targets {
		bySlot[t.Slot] = t
	}
	for i, sp := range plan.Slots {
		c.Progress.tell(StepDisks, i, len(plan.Slots))
		// A fresh observation before each destructive step. Only slots not yet
		// written are compared with the approved plan; finished slots are
		// legitimately mounted by now.
		current, err := Observe(ctx, r)
		if err != nil {
			return plan, err
		}
		var rest []Target
		for _, later := range plan.Slots[i:] {
			rest = append(rest, bySlot[later.Slot])
		}
		again, err := BuildPlan(current, rest)
		if err != nil || !slices.Equal(again.Slots, plan.Slots[i:]) {
			return plan, errors.New("observed state changed during apply; stopped")
		}
		if err := provision(ctx, r, sp, devicePath(current, sp.Serial), c); err != nil {
			return plan, fmt.Errorf("slot %s: %w", sp.Slot, err)
		}
	}
	c.Progress.tell(StepDisks, len(plan.Slots), len(plan.Slots))
	return plan, nil
}

func devicePath(devices []Device, serial string) string {
	for _, d := range devices {
		if d.Serial == serial {
			return "/dev/" + d.Name
		}
	}
	return ""
}

// Every slot key is 64 random bytes. A slow, memory-hard derivation (Argon2)
// protects guessable passphrases and gains nothing here, but costs seconds per
// disk. slotPBKDF is the minimum cryptsetup accepts.
var slotPBKDF = []string{"--pbkdf", "pbkdf2", "--pbkdf-force-iterations", "1000"}

// luksFormatArgs makes the containers of new disks. The key area shrinks from
// 16 to 4 MiB, which still holds more key slots than rotation and
// re-encryption need and makes the rescue bundle a quarter of its size. The
// data keep starting at 16 MiB (in sectors of 512 bytes).
func luksFormatArgs(dev string) []string {
	args := append([]string{"luksFormat", "--type", "luks2", "--batch-mode"}, slotPBKDF...)
	return append(args, "--luks2-keyslots-size", "4m", "--offset", "32768", "--key-file", "-", dev)
}

func provision(ctx context.Context, r Runner, sp SlotPlan, dev string, c Confirmation) error {
	if dev == "/dev/" || !strings.HasPrefix(dev, "/dev/") {
		return errors.New("disk disappeared")
	}
	key := make([]byte, 64)
	if _, err := rand.Read(key); err != nil {
		return errors.New("no randomness")
	}
	keyHex := []byte(hex.EncodeToString(key))
	keyPath := filepath.Join(c.KeyDir, "ubos-"+sp.Slot+".key")
	if _, err := os.Lstat(keyPath); err == nil {
		// A replaced slot keeps its previous key beside the new one. It only
		// opens the old container if the old disk is kept unchanged; the
		// reformatted disk itself no longer has the old header.
		archived := keyPath + ".old"
		if _, err := os.Lstat(archived); err == nil {
			archived = fmt.Sprintf("%s.old-%d", keyPath, time.Now().Unix())
		}
		if err := os.Rename(keyPath, archived); err != nil {
			return errors.New("previous key file could not be archived")
		}
	}
	f, err := os.OpenFile(keyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errors.New("key file exists or cannot be created")
	}
	_, werr := f.Write(keyHex)
	serr := f.Sync()
	if cerr := f.Close(); werr != nil || serr != nil || cerr != nil || syncDir(c.KeyDir) != nil {
		_ = os.Remove(keyPath)
		return errors.New("key file could not be written")
	}
	mapper := "ubos-" + sp.Slot
	mount := filepath.Join(c.MountRoot, sp.Slot)
	steps := []struct {
		stdin []byte
		args  []string
		name  string
	}{
		{keyHex, luksFormatArgs(dev), "cryptsetup"},
		{keyHex, []string{"open", "--key-file", "-", dev, mapper}, "cryptsetup"},
		{nil, []string{"-f", "-L", "ubos-" + sp.Slot, "/dev/mapper/" + mapper}, "mkfs.xfs"},
		{nil, []string{"-p", mount}, "mkdir"},
		{nil, []string{"/dev/mapper/" + mapper, mount}, "mount"},
	}
	for _, s := range steps {
		if _, err := r.Run(ctx, s.stdin, s.name, s.args...); err != nil {
			return fmt.Errorf("%s failed", s.name)
		}
	}
	return nil
}
