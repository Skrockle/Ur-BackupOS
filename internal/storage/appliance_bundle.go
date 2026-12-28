package storage

import (
	"errors"
	"sort"
)

// ApplianceBundleEntry pins one artifact by exact name, version and digest.
// The digest is an operator-provided requirement, never a check of a real
// file at this stage.
type ApplianceBundleEntry struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Arch    string `json:"arch,omitempty"`
	SHA256  string `json:"sha256"`
	Bytes   uint64 `json:"bytes"`
}

// ApplianceSchemaSpan records the state schema versions the bundle accepts.
type ApplianceSchemaSpan struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

// ApplianceBundleRequest is a synthetic, strict composition input. It names
// no repositories, devices or files and grants no installation authority.
type ApplianceBundleRequest struct {
	Format           int                    `json:"format"`
	Profile          string                 `json:"profile"`
	RockyRelease     string                 `json:"rocky_release"`
	SchemaSpan       ApplianceSchemaSpan    `json:"schema_span"`
	SlotPayloadBytes uint64                 `json:"slot_payload_bytes"`
	Packages         []ApplianceBundleEntry `json:"packages"`
	Components       []ApplianceBundleEntry `json:"components"`
}

// ApplianceBundle is the canonical, reproducible manifest of one slot
// payload. It is not a signature and not an integrity proof of real files.
type ApplianceBundle struct {
	Format           int                    `json:"format"`
	Profile          string                 `json:"profile"`
	RockyRelease     string                 `json:"rocky_release"`
	SchemaSpan       ApplianceSchemaSpan    `json:"schema_span"`
	SlotPayloadBytes uint64                 `json:"slot_payload_bytes"`
	Packages         []ApplianceBundleEntry `json:"packages"`
	Components       []ApplianceBundleEntry `json:"components"`
	PackageBytes     uint64                 `json:"package_bytes"`
	ComponentBytes   uint64                 `json:"component_bytes"`
	PayloadBytes     uint64                 `json:"payload_bytes"`
	PayloadFitsSlot  bool                   `json:"payload_fits_slot"`
}

const maxApplianceBundleEntries = 4096

// BundleAppliance validates one synthetic bundle composition and returns the
// canonical manifest. Identical or merely reordered inputs yield byte-identical
// output; every invalid input is rejected without a manifest.
func BundleAppliance(request ApplianceBundleRequest) (ApplianceBundle, error) {
	if request.Format != 1 || (request.Profile != "usb" && request.Profile != "ssd") {
		return ApplianceBundle{}, errors.New("unsupported appliance bundle format or profile")
	}
	if !validApplianceRelease(request.RockyRelease) {
		return ApplianceBundle{}, errors.New("invalid rocky release identifier")
	}
	if request.SchemaSpan.Min < 1 || request.SchemaSpan.Max < request.SchemaSpan.Min {
		return ApplianceBundle{}, errors.New("invalid appliance schema span")
	}
	if request.SlotPayloadBytes == 0 {
		return ApplianceBundle{}, errors.New("appliance slot payload budget must be positive")
	}
	packages, packageBytes, err := canonicalBundleEntries(request.Packages, true)
	if err != nil {
		return ApplianceBundle{}, err
	}
	components, componentBytes, err := canonicalBundleEntries(request.Components, false)
	if err != nil {
		return ApplianceBundle{}, err
	}
	if packageBytes > request.SlotPayloadBytes-componentBytes {
		return ApplianceBundle{}, errors.New("appliance bundle payload exceeds the slot budget")
	}
	payloadBytes := packageBytes + componentBytes
	return ApplianceBundle{
		Format:           1,
		Profile:          request.Profile,
		RockyRelease:     request.RockyRelease,
		SchemaSpan:       request.SchemaSpan,
		SlotPayloadBytes: request.SlotPayloadBytes,
		Packages:         packages,
		Components:       components,
		PackageBytes:     packageBytes,
		ComponentBytes:   componentBytes,
		PayloadBytes:     payloadBytes,
		PayloadFitsSlot:  payloadBytes <= request.SlotPayloadBytes,
	}, nil
}

// canonicalBundleEntries validates, copies and sorts one section. It never
// mutates the caller's slice and bounds the sum by the slot budget so no
// intermediate total can overflow.
func canonicalBundleEntries(entries []ApplianceBundleEntry, requireArch bool) ([]ApplianceBundleEntry, uint64, error) {
	if len(entries) == 0 {
		return nil, 0, errors.New("appliance bundle section must not be empty")
	}
	if len(entries) > maxApplianceBundleEntries {
		return nil, 0, errors.New("appliance bundle section has too many entries")
	}
	sorted := make([]ApplianceBundleEntry, len(entries))
	copy(sorted, entries)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	seen := make(map[string]struct{}, len(sorted))
	var sum uint64
	for _, entry := range sorted {
		if !validApplianceName(entry.Name) {
			return nil, 0, errors.New("appliance bundle entry has an invalid name")
		}
		if _, duplicate := seen[entry.Name]; duplicate {
			return nil, 0, errors.New("appliance bundle entries must have unique names")
		}
		seen[entry.Name] = struct{}{}
		if !validApplianceVersion(entry.Version) {
			return nil, 0, errors.New("appliance bundle entry has an invalid version")
		}
		if requireArch && !validApplianceArch(entry.Arch) {
			return nil, 0, errors.New("appliance bundle package has an invalid architecture")
		}
		if !validApplianceDigest(entry.SHA256) {
			return nil, 0, errors.New("appliance bundle entry has an invalid sha256 digest")
		}
		if entry.Bytes == 0 {
			return nil, 0, errors.New("appliance bundle entry must have a positive size")
		}
		// Bound the running sum before adding; callers reject budgets that
		// any prefix already exceeds, so no total can wrap around.
		if entry.Bytes > (1<<62)-sum {
			return nil, 0, errors.New("appliance bundle entry size is unreasonably large")
		}
		sum += entry.Bytes
	}
	return sorted, sum, nil
}

func validApplianceName(name string) bool {
	if len(name) == 0 || len(name) > 128 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == '_', c == '+', c == '-':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func validApplianceVersion(version string) bool {
	if len(version) == 0 || len(version) > 128 {
		return false
	}
	for i := 0; i < len(version); i++ {
		c := version[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == '_', c == '+', c == '~', c == ':', c == '-':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func validApplianceArch(arch string) bool {
	if len(arch) == 0 || len(arch) > 32 {
		return false
	}
	for i := 0; i < len(arch); i++ {
		c := arch[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

func validApplianceDigest(digest string) bool {
	if len(digest) != 64 {
		return false
	}
	for i := 0; i < len(digest); i++ {
		c := digest[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func validApplianceRelease(release string) bool {
	if len(release) == 0 || len(release) > 32 {
		return false
	}
	for i := 0; i < len(release); i++ {
		c := release[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.') {
			return false
		}
	}
	return true
}
