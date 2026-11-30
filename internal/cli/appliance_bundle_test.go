package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

const applianceBundleInput = `{
  "format": 1,
  "profile": "usb",
  "rocky_release": "10.1",
  "schema_span": {"min": 1, "max": 17},
  "slot_payload_bytes": 5000000000,
  "packages": [
    {"name": "kernel-core", "version": "5.14.0-503.22.1.el10_0", "arch": "x86_64", "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bytes": 12445184},
    {"name": "rocky-release", "version": "10.1", "arch": "noarch", "sha256": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "bytes": 32112}
  ],
  "components": [
    {"name": "urbackupos-server", "version": "0.1.0", "sha256": "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc", "bytes": 28311552},
    {"name": "urbackupos-agent", "version": "0.1.0", "sha256": "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd", "bytes": 18874368}
  ]
}`

// reversedBundleInput contains the same entries in reversed order; the
// canonical manifest must stay byte-identical (reproducible bundling).
const reversedBundleInput = `{
  "format": 1,
  "profile": "usb",
  "rocky_release": "10.1",
  "schema_span": {"min": 1, "max": 17},
  "slot_payload_bytes": 5000000000,
  "packages": [
    {"name": "rocky-release", "version": "10.1", "arch": "noarch", "sha256": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "bytes": 32112},
    {"name": "kernel-core", "version": "5.14.0-503.22.1.el10_0", "arch": "x86_64", "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bytes": 12445184}
  ],
  "components": [
    {"name": "urbackupos-agent", "version": "0.1.0", "sha256": "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd", "bytes": 18874368},
    {"name": "urbackupos-server", "version": "0.1.0", "sha256": "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc", "bytes": 28311552}
  ]
}`

func TestApplianceBundleIsReproducibleAndCanonical(t *testing.T) {
	path := inputFile(t, applianceBundleInput)
	var first, second, diagnostics bytes.Buffer
	if code := Run([]string{"appliance-bundle", path}, &first, &diagnostics); code != 0 || diagnostics.Len() != 0 {
		t.Fatalf("bundle manifest was not returned: exit=%d, %s", code, diagnostics.String())
	}
	if code := Run([]string{"appliance-bundle", path}, &second, &diagnostics); code != 0 {
		t.Fatalf("second run failed: exit=%d, %s", code, diagnostics.String())
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Fatal("repeated runs of the same input are not byte-identical")
	}
	reversedPath := inputFile(t, reversedBundleInput)
	var reordered bytes.Buffer
	if code := Run([]string{"appliance-bundle", reversedPath}, &reordered, &diagnostics); code != 0 {
		t.Fatalf("reordered input failed: exit=%d, %s", code, diagnostics.String())
	}
	if !bytes.Equal(first.Bytes(), reordered.Bytes()) {
		t.Fatal("reordered input does not produce the canonical manifest")
	}
	var got struct {
		Format       int                    `json:"format"`
		Profile      string                 `json:"profile"`
		RockyRelease string                 `json:"rocky_release"`
		SchemaSpan   struct{ Min, Max int } `json:"schema_span"`
		Packages     []struct {
			Name    string `json:"name"`
			Version string `json:"version"`
			Arch    string `json:"arch"`
		} `json:"packages"`
		Components []struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"components"`
		PackageBytes     uint64 `json:"package_bytes"`
		ComponentBytes   uint64 `json:"component_bytes"`
		PayloadBytes     uint64 `json:"payload_bytes"`
		SlotPayloadBytes uint64 `json:"slot_payload_bytes"`
		PayloadFitsSlot  bool   `json:"payload_fits_slot"`
	}
	if err := json.Unmarshal(first.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Format != 1 || got.Profile != "usb" || got.RockyRelease != "10.1" || got.SchemaSpan.Min != 1 || got.SchemaSpan.Max != 17 {
		t.Fatalf("wrong manifest header: %+v", got)
	}
	if len(got.Packages) != 2 || got.Packages[0].Name != "kernel-core" || got.Packages[1].Name != "rocky-release" {
		t.Fatalf("packages are not canonically sorted: %+v", got.Packages)
	}
	if got.Packages[0].Arch != "x86_64" {
		t.Fatalf("package arch was dropped: %+v", got.Packages[0])
	}
	if len(got.Components) != 2 || got.Components[0].Name != "urbackupos-agent" || got.Components[1].Name != "urbackupos-server" {
		t.Fatalf("components are not canonically sorted: %+v", got.Components)
	}
	const wantPayload = uint64(12445184 + 32112 + 28311552 + 18874368)
	if got.PackageBytes != 12445184+32112 || got.ComponentBytes != 28311552+18874368 || got.PayloadBytes != wantPayload || !got.PayloadFitsSlot || got.SlotPayloadBytes != 5000000000 {
		t.Fatalf("wrong payload accounting: %+v", got)
	}
}

func TestApplianceBundleRejectsInvalidOrUnsafeInput(t *testing.T) {
	const packagesBlock = `  "packages": [
    {"name": "kernel-core", "version": "5.14.0-503.22.1.el10_0", "arch": "x86_64", "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bytes": 12445184},
    {"name": "rocky-release", "version": "10.1", "arch": "noarch", "sha256": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "bytes": 32112}
  ],`
	const componentsBlock = `  "components": [
    {"name": "urbackupos-server", "version": "0.1.0", "sha256": "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc", "bytes": 28311552},
    {"name": "urbackupos-agent", "version": "0.1.0", "sha256": "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd", "bytes": 18874368}
  ]`
	duplicate := strings.Replace(applianceBundleInput, `{"name": "rocky-release", "version": "10.1", "arch": "noarch", "sha256": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "bytes": 32112}`,
		`{"name": "rocky-release", "version": "10.1", "arch": "noarch", "sha256": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "bytes": 32112},
     {"name": "rocky-release", "version": "10.1.1", "arch": "noarch", "sha256": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "bytes": 32113}`, 1)
	for _, tc := range []struct{ name, from, to string }{
		{"budget-exceeded", `5000000000`, `59600000`},
		{"zero-budget", `5000000000`, `0`},
		{"short-digest", `aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa`, `aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa`},
		{"uppercase-digest", `aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa`, `AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA`},
		{"zero-bytes", `12445184`, `0`},
		{"duplicate-name", applianceBundleInput, duplicate},
		{"empty-packages", packagesBlock, `  "packages": [],`},
		{"empty-components", componentsBlock, `  "components": []`},
		{"traversal-name", `kernel-core`, `../kernel-core`},
		{"path-version", `5.14.0-503.22.1.el10_0`, `5.14.0/503`},
		{"bad-format", `"format": 1`, `"format": 2`},
		{"bad-profile", `"usb"`, `"sd-card"`},
		{"empty-release", `"rocky_release": "10.1"`, `"rocky_release": ""`},
		{"span-min-over-max", `"schema_span": {"min": 1, "max": 17}`, `"schema_span": {"min": 18, "max": 17}`},
		{"span-zero", `"schema_span": {"min": 1, "max": 17}`, `"schema_span": {"min": 0, "max": 17}`},
		{"missing-arch", `"arch": "x86_64", `, ``},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mutated := strings.Replace(applianceBundleInput, tc.from, tc.to, 1)
			var out, errOut bytes.Buffer
			code := Run([]string{"appliance-bundle", inputFile(t, mutated)}, &out, &errOut)
			if code == 0 || out.Len() != 0 || errOut.Len() == 0 {
				t.Fatalf("invalid input was not rejected: exit=%d, stdout=%q, stderr=%q", code, out.String(), errOut.String())
			}
		})
	}
}
