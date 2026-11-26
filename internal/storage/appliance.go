package storage

import (
	"errors"
	"math"
)

// ApplianceRequest describes one synthetic capacity model, not a device or
// authorization to use one. ServiceBytes includes all partition overhead.
type ApplianceRequest struct {
	Format           int    `json:"format"`
	Profile          string `json:"profile"`
	MediumBytes      uint64 `json:"medium_bytes"`
	EFIBytes         uint64 `json:"efi_bytes"`
	SlotBytes        uint64 `json:"slot_bytes"`
	SlotPayloadBytes uint64 `json:"slot_payload_bytes"`
	ServiceBytes     uint64 `json:"service_bytes"`
}

type AppliancePartition struct {
	ID          string `json:"id"`
	OffsetBytes uint64 `json:"offset_bytes"`
	Bytes       uint64 `json:"bytes"`
}

type ApplianceLayout struct {
	Format           int                  `json:"format"`
	Profile          string               `json:"profile"`
	MediumBytes      uint64               `json:"medium_bytes"`
	RequiredBytes    uint64               `json:"required_bytes"`
	UnallocatedBytes uint64               `json:"unallocated_bytes"`
	Partitions       []AppliancePartition `json:"partitions"`
}

// PlanAppliance computes a read-only layout with reserved areas before the
// first and after the last partition. It cannot certify an actual image.
func PlanAppliance(request ApplianceRequest) (ApplianceLayout, error) {
	const alignment = 1 << 20
	if request.Format != 1 || (request.Profile != "usb" && request.Profile != "ssd") {
		return ApplianceLayout{}, errors.New("unsupported appliance layout format or profile")
	}
	if request.MediumBytes == 0 || request.MediumBytes > math.MaxInt64 {
		return ApplianceLayout{}, errors.New("invalid appliance medium capacity")
	}
	if request.SlotPayloadBytes == 0 || request.SlotPayloadBytes > request.SlotBytes {
		return ApplianceLayout{}, errors.New("slot payload does not fit the system slots")
	}
	partitions := []AppliancePartition{
		{ID: "efi", Bytes: request.EFIBytes},
		{ID: "slot-a", Bytes: request.SlotBytes},
		{ID: "slot-b", Bytes: request.SlotBytes},
		{ID: "services", Bytes: request.ServiceBytes},
	}
	// Reserve the trailing alignment budget from the start, so subtraction
	// bounds all checked additions (including untrusted uint64 fields).
	if request.MediumBytes < alignment*2 {
		return ApplianceLayout{}, errors.New("appliance medium has no partition capacity")
	}
	limit := request.MediumBytes - alignment
	offset := uint64(alignment)
	for i := range partitions {
		part := &partitions[i]
		if part.Bytes == 0 || part.Bytes%alignment != 0 {
			return ApplianceLayout{}, errors.New("appliance partition size must be a positive whole MiB")
		}
		if part.Bytes > limit-offset {
			return ApplianceLayout{}, errors.New("appliance partitions do not fit the selected medium")
		}
		part.OffsetBytes = offset
		offset += part.Bytes
	}
	required := offset + alignment
	return ApplianceLayout{Format: 1, Profile: request.Profile, MediumBytes: request.MediumBytes, RequiredBytes: required, UnallocatedBytes: request.MediumBytes - required, Partitions: partitions}, nil
}
