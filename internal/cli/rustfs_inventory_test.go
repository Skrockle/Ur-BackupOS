package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
)

func TestRustFSInventoryShowsOnlyPinnedEC2Slots(t *testing.T) {
	input := rustFSFixture()
	var out, errs bytes.Buffer
	if code := Run([]string{"rustfs-inventory", inputFile(t, rustFSJSON(t, input))}, &out, &errs); code != 0 {
		t.Fatalf("valid eight-slot inventory rejected: exit=%d %s", code, errs.String())
	}
	var got struct {
		Format        int    `json:"format"`
		Parity        int    `json:"parity"`
		MappedCeiling uint64 `json:"ec2_mapped_ceiling_bytes"`
		Slots         []struct {
			ID     string `json:"id"`
			Disk   string `json:"disk_device"`
			Mapped uint64 `json:"mapped_bytes"`
		} `json:"slots"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Format != 1 || got.Parity != 2 || got.MappedCeiling != 6*900 || len(got.Slots) != 8 || got.Slots[0].ID != "s0" || got.Slots[0].Disk != "252:16" || got.Slots[0].Mapped != 900 {
		t.Fatalf("wrong preview: %s (%v)", out.Bytes(), err)
	}
	if bytes.Contains(out.Bytes(), []byte("unrelated")) || bytes.Contains(out.Bytes(), []byte("ready")) {
		t.Fatal("preview leaked unrelated inventory or claimed readiness")
	}
}

func TestRustFSInventoryRejectsMismatchedOrAmbiguousSlots(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(rustFSInput)
	}{
		{"wrong pinned XFS", func(x rustFSInput) { x.slots[0]["xfs_uuid"] = rustFSUUID(701) }},
		{"LUKS1", func(x rustFSInput) { x.disks[0]["fsver"] = "1" }},
		{"missing mapper", func(x rustFSInput) { x.disks[0]["children"] = nil }},
		{"shared physical kernel disk", func(x rustFSInput) { x.disks[1]["device_number"] = x.disks[0]["device_number"] }},
		{"WWN alias", func(x rustFSInput) { x.disks[1]["wwn"] = x.disks[0]["wwn"] }},
		{"duplicate mapper across trees", func(x rustFSInput) { x.children[1]["device_number"] = x.children[0]["device_number"] }},
		{"mount alias", func(x rustFSInput) { x.children[0]["mountpoints"] = []string{"/mnt/test/s0", "/mnt/alias"} }},
		{"shadowed mount", func(x rustFSInput) { x.disks[8]["mountpoints"] = []string{"/mnt/test/s0"} }},
		{"not XFS", func(x rustFSInput) { x.children[0]["fstype"] = "ext4" }},
		{"duplicate LUKS UUID outside requested slots", func(x rustFSInput) { x.disks[8]["uuid"] = x.disks[0]["uuid"] }},
		{"too deep", func(x rustFSInput) {
			leaf := x.disks[8]
			for i := 0; i < 17; i++ {
				leaf = map[string]any{"device_number": fmt.Sprintf("254:%d", i), "children": []any{leaf}}
			}
			x.disks[8] = leaf
		}},
		{"too large", func(x rustFSInput) {
			many := make([]map[string]any, 513)
			for i := range many {
				many[i] = map[string]any{"device_number": fmt.Sprintf("254:%d", i)}
			}
			x.payload["lsblk"] = map[string]any{"blockdevices": many}
		}},
		{"coverage not eight", func(x rustFSInput) { x.payload["slots"] = x.slots[:7] }},
		{"overflow", func(x rustFSInput) {
			for i := range x.slots {
				x.disks[i]["size"] = uint64(1 << 63)
				x.children[i]["size"] = uint64(1<<63) - 1
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := rustFSFixture()
			tc.edit(input)
			var out, errs bytes.Buffer
			if code := Run([]string{"rustfs-inventory", inputFile(t, rustFSJSON(t, input))}, &out, &errs); code != 1 || out.Len() != 0 {
				t.Fatalf("wanted refusal without preview, got exit=%d %s %s", code, out.Bytes(), errs.Bytes())
			}
		})
	}
}

type rustFSInput struct {
	payload                map[string]any
	slots, disks, children []map[string]any
}

func rustFSFixture() rustFSInput {
	x := rustFSInput{slots: make([]map[string]any, 8), disks: make([]map[string]any, 9), children: make([]map[string]any, 8)}
	for i := range x.slots {
		id := fmt.Sprintf("s%d", i)
		mount := "/mnt/test/" + id
		x.slots[i] = map[string]any{"id": id, "mount": mount, "luks_uuid": rustFSUUID(i + 1), "xfs_uuid": rustFSUUID(i + 51)}
		x.children[i] = map[string]any{"type": "crypt", "device_number": fmt.Sprintf("253:%d", i), "size": 900 + i, "fstype": "xfs", "fsver": nil, "uuid": rustFSUUID(i + 51), "mountpoints": []string{mount}, "wwn": nil}
		x.disks[i] = map[string]any{"type": "disk", "device_number": fmt.Sprintf("252:%d", 16+i*16), "size": 1000 + i, "fstype": "crypto_LUKS", "fsver": "2", "uuid": rustFSUUID(i + 1), "mountpoints": []any{nil}, "wwn": fmt.Sprintf("0x%016x", i+1), "children": []map[string]any{x.children[i]}}
	}
	x.disks[8] = map[string]any{"type": "disk", "device_number": "252:0", "size": 1000, "mountpoints": []string{"/unrelated"}}
	x.payload = map[string]any{"format": 1, "slots": x.slots, "lsblk": map[string]any{"blockdevices": x.disks}}
	return x
}

func rustFSUUID(i int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012d", i) }

func rustFSJSON(t *testing.T, x rustFSInput) string {
	t.Helper()
	b, err := json.Marshal(x.payload)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
