package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

const applianceInput = `{"format":1,"profile":"usb","medium_bytes":32000000000,"efi_bytes":536870912,"slot_bytes":6442450944,"slot_payload_bytes":5000000000,"service_bytes":8589934592}`

func TestAppliancePlanFitsBothSystemSlotsOnSingleMedium(t *testing.T) {
	for _, profile := range []string{"usb", "ssd"} {
		t.Run(profile, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := Run([]string{"appliance-plan", inputFile(t, strings.Replace(applianceInput, `"usb"`, `"`+profile+`"`, 1))}, &out, &errOut)
			if code != 0 || errOut.Len() != 0 {
				t.Fatalf("single-medium plan was not returned: exit=%d, %s", code, errOut.String())
			}
			var got struct {
				Format        int    `json:"format"`
				Profile       string `json:"profile"`
				RequiredBytes uint64 `json:"required_bytes"`
				Partitions    []struct {
					ID     string `json:"id"`
					Offset uint64 `json:"offset_bytes"`
					Bytes  uint64 `json:"bytes"`
				} `json:"partitions"`
			}
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.Format != 1 || got.Profile != profile || len(got.Partitions) != 4 {
				t.Fatalf("wrong plan shape: %+v", got)
			}
			const MiB = 1 << 20
			want := []struct {
				id   string
				size uint64
			}{{"efi", 512 * MiB}, {"slot-a", 6144 * MiB}, {"slot-b", 6144 * MiB}, {"services", 8192 * MiB}}
			var offset uint64 = MiB
			for i, part := range got.Partitions {
				if part.ID != want[i].id || part.Offset != offset || part.Bytes != want[i].size {
					t.Fatalf("wrong partition %d: %+v", i, part)
				}
				offset += part.Bytes
			}
			if got.RequiredBytes != offset+MiB || got.RequiredBytes > 32000000000 {
				t.Fatalf("wrong medium requirement: %d", got.RequiredBytes)
			}
		})
	}
}

func TestAppliancePlanRejectsInsufficientOrInvalidCapacity(t *testing.T) {
	for _, tc := range []struct{ name, from, to string }{
		{"short-medium", `32000000000`, `22013804543`},
		{"oversize-image", `5000000000`, `6442450945`},
		{"zero-services", `8589934592`, `0`},
		{"unaligned-services", `8589934592`, `8589934593`},
		{"overflow-partitions", `6442450944`, `18446744073708503040`},
		{"unknown-profile", `"usb"`, `"network"`},
		{"unknown-format", `"format":1`, `"format":2`},
		{"ambiguous-capacity", `"medium_bytes":32000000000`, `"medium_bytes":1,"MEDIUM_BYTES":32000000000`},
		{"device-injection", `"medium_bytes":32000000000`, `"medium_bytes":32000000000,"device":"/dev/fake"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := Run([]string{"appliance-plan", inputFile(t, strings.Replace(applianceInput, tc.from, tc.to, 1))}, &out, &errOut)
			if code != 1 || out.Len() != 0 || errOut.Len() == 0 {
				t.Fatalf("invalid layout accepted: exit=%d, %s", code, out.String())
			}
		})
	}
}

func TestAppliancePlanExactCapacityIncludesBothGPTBudgets(t *testing.T) {
	var out, errOut bytes.Buffer
	// 512 + 2*6144 + 8192 + 2 = 20994 MiB.
	const exact = 22013804544
	code := Run([]string{"appliance-plan", inputFile(t, strings.Replace(applianceInput, "32000000000", "22013804544", 1))}, &out, &errOut)
	if code != 0 || errOut.Len() != 0 {
		t.Fatalf("exact fit refused: exit=%d, %s", code, errOut.String())
	}
	var got struct {
		Required    uint64 `json:"required_bytes"`
		Unallocated uint64 `json:"unallocated_bytes"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Required != exact || got.Unallocated != 0 {
		t.Fatalf("exact layout mismatch: %+v %v", got, err)
	}
}
