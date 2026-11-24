package storage

import (
	"errors"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// RustFSInventory binds explicitly expected slots to an offline observation.
// Neither its caller nor the input can acquire operational storage authority.
type RustFSInventory struct {
	Format int          `json:"format"`
	Slots  []RustFSSlot `json:"slots"`
	Lsblk  struct {
		BlockDevices []LinuxBlockDevice `json:"blockdevices"`
	} `json:"lsblk"`
}

type RustFSSlot struct {
	ID       string `json:"id"`
	Mount    string `json:"mount"`
	LUKSUUID string `json:"luks_uuid"`
	XFSUUID  string `json:"xfs_uuid"`
}

type LinuxBlockDevice struct {
	Type      string             `json:"type"`
	Device    string             `json:"device_number"`
	Size      uint64             `json:"size"`
	FSType    string             `json:"fstype"`
	FSVersion string             `json:"fsver"`
	UUID      string             `json:"uuid"`
	Mounts    []string           `json:"mountpoints"`
	WWN       string             `json:"wwn"`
	Children  []LinuxBlockDevice `json:"children"`
}

type RustFSSlotPreview struct {
	ID           string `json:"id"`
	DiskDevice   string `json:"disk_device"`
	MapperDevice string `json:"mapper_device"`
	RawBytes     uint64 `json:"raw_bytes"`
	MappedBytes  uint64 `json:"mapped_bytes"`
}

type RustFSPreview struct {
	Format                int                 `json:"format"`
	Parity                int                 `json:"parity"`
	Slots                 []RustFSSlotPreview `json:"slots"`
	EC2MappedCeilingBytes uint64              `json:"ec2_mapped_ceiling_bytes"`
}

var (
	rustFSID          = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	rustFSPath        = regexp.MustCompile(`^/[A-Za-z0-9._/-]{1,255}$`)
	rustFSUUID        = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
	errRustFSBinding  = errors.New("invalid or ambiguous RustFS slot binding")
	errRustFSTopology = errors.New("expected a distinct whole disk with a direct mounted LUKS2/XFS mapping")
)

// PreviewRustFS validates the eight-disk Linux development profile. An output
// device number is scoped to the capture and never an input for device writes.
func PreviewRustFS(in RustFSInventory) (RustFSPreview, error) {
	const slots, parity = 8, 2
	if in.Format != 1 || len(in.Slots) != slots {
		return RustFSPreview{}, errors.New("expected the format-1 eight-slot RustFS profile")
	}
	observed := blockObservation{
		devices: map[string]int{}, uuids: map[string]int{}, mounts: map[string]int{}, wwns: map[string]int{},
		top: map[string]LinuxBlockDevice{},
	}
	if !observed.collect(in.Lsblk.BlockDevices, 1) {
		return RustFSPreview{}, errors.New("invalid or oversized lsblk observation")
	}
	ids, mounts, uuids := map[string]bool{}, map[string]bool{}, map[string]bool{}
	smallest := uint64(math.MaxUint64)
	result := RustFSPreview{Format: 1, Parity: parity, Slots: make([]RustFSSlotPreview, 0, slots)}
	for _, slot := range in.Slots {
		if !rustFSID.MatchString(slot.ID) || !rustFSPath.MatchString(slot.Mount) || path.Clean(slot.Mount) != slot.Mount ||
			!rustFSUUID.MatchString(slot.LUKSUUID) || !rustFSUUID.MatchString(slot.XFSUUID) || slot.LUKSUUID == slot.XFSUUID ||
			ids[slot.ID] || mounts[slot.Mount] || uuids[slot.LUKSUUID] || uuids[slot.XFSUUID] {
			return RustFSPreview{}, errRustFSBinding
		}
		for mount := range mounts {
			if strings.HasPrefix(mount, slot.Mount+"/") || strings.HasPrefix(slot.Mount, mount+"/") {
				return RustFSPreview{}, errRustFSBinding
			}
		}
		ids[slot.ID], mounts[slot.Mount], uuids[slot.LUKSUUID], uuids[slot.XFSUUID] = true, true, true, true
		disk, exists := observed.top[slot.LUKSUUID]
		if !exists || observed.uuids[slot.LUKSUUID] != 1 || observed.devices[disk.Device] != 1 || disk.Type != "disk" || disk.FSType != "crypto_LUKS" || disk.FSVersion != "2" || disk.Size == 0 || len(disk.Children) != 1 || slices.ContainsFunc(disk.Mounts, func(m string) bool { return m != "" }) ||
			(disk.WWN != "" && observed.wwns[wwnKey(disk.WWN)] != 1) {
			return RustFSPreview{}, errRustFSTopology
		}
		mapper := disk.Children[0]
		if observed.devices[mapper.Device] != 1 || observed.uuids[slot.XFSUUID] != 1 || observed.mounts[slot.Mount] != 1 || mapper.Type != "crypt" || mapper.FSType != "xfs" || mapper.UUID != slot.XFSUUID || mapper.Size == 0 || mapper.Size >= disk.Size || len(mapper.Children) != 0 || len(mapper.Mounts) != 1 || mapper.Mounts[0] != slot.Mount {
			return RustFSPreview{}, errRustFSTopology
		}
		smallest = min(smallest, mapper.Size)
		result.Slots = append(result.Slots, RustFSSlotPreview{ID: slot.ID, DiskDevice: disk.Device, MapperDevice: mapper.Device, RawBytes: disk.Size, MappedBytes: mapper.Size})
	}
	if smallest > math.MaxUint64/(slots-parity) {
		return RustFSPreview{}, ErrCapacityOverflow
	}
	result.EC2MappedCeilingBytes = smallest * (slots - parity)
	slices.SortFunc(result.Slots, func(a, b RustFSSlotPreview) int { return strings.Compare(a.ID, b.ID) })
	return result, nil
}

type blockObservation struct {
	devices, uuids, mounts, wwns map[string]int
	top                          map[string]LinuxBlockDevice
	count                        int
}

func (o *blockObservation) collect(devices []LinuxBlockDevice, depth int) bool {
	if len(devices) == 0 {
		return true
	}
	if depth > 16 || len(devices) > 512-o.count {
		return false
	}
	o.count += len(devices)
	for _, node := range devices {
		if !validLinuxDevice(node.Device) || len(node.Mounts) > 64 {
			return false
		}
		o.devices[node.Device]++
		if node.UUID != "" {
			o.uuids[strings.ToLower(node.UUID)]++
			if depth == 1 {
				o.top[node.UUID] = node
			}
		}
		if node.WWN != "" && node.Type == "disk" {
			o.wwns[wwnKey(node.WWN)]++
		}
		for _, mount := range node.Mounts {
			if path.IsAbs(mount) {
				o.mounts[path.Clean(mount)]++
			}
		}
		if !o.collect(node.Children, depth+1) {
			return false
		}
	}
	return true
}

func validLinuxDevice(s string) bool {
	major, minor, ok := strings.Cut(s, ":")
	if !ok {
		return false
	}
	a, errA := strconv.ParseUint(major, 10, 32)
	b, errB := strconv.ParseUint(minor, 10, 32)
	return errA == nil && errB == nil && a != 0 && strconv.FormatUint(a, 10) == major && strconv.FormatUint(b, 10) == minor
}

func wwnKey(s string) string { return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "0x") }
