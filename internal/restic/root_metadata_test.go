package restic

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func rootTreeJSON(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"nodes": []any{map[string]any{"name": name, "type": "dir", "mode": uint32(1<<31 | 0755), "mtime": time.Unix(1700000000, 123).UTC(), "atime": time.Unix(1700000000, 456).UTC(), "uid": 1000, "gid": 1000, "content": nil, "subtree": strings.Repeat("a", 64), "extended_attributes": []any{map[string]any{"name": "user.test", "value": []byte("synthetic")}}}}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func TestNativeRootMetadataDecodesNamesAndRequiredAttributes(t *testing.T) {
	data := rootTreeJSON(t, `root\x5bone\x5d`)
	node, err := parseRootMetadata(data, "root[one]")
	if err != nil {
		t.Fatal(err)
	}
	if node.UID != 1000 || node.GID != 1000 || node.Mode.Perm() != 0755 || len(node.Attributes) != 1 {
		t.Fatal("native metadata lost")
	}
	for _, name := range []string{"..", "a/b", `bad\x00name`, "foreign"} {
		if _, err := parseRootMetadata(rootTreeJSON(t, name), "root[one]"); err == nil {
			t.Fatal("unsafe or wrong root accepted", name)
		}
	}
	if _, err := parseRootMetadata([]byte(`{"nodes":[],"unknown":true}`), "root"); err == nil {
		t.Fatal("unknown schema accepted")
	}
}

func TestNativeRootMetadataRejectsIncompleteAmbiguousAndUnbounded(t *testing.T) {
	valid := rootTreeJSON(t, "root")
	for _, kind := range []string{"uid-missing", "uid-null", "gid-null", "mode-missing", "mtime-null", "atime-missing", "subtree-invalid", "content-missing", "type-file", "special-mode", "generic-attributes", "native-error", "duplicate-node", "duplicate-attribute", "missing-attribute-value", "invalid-utf8", "oversize", "unknown-field", "duplicate-field", "aliased-name", "attribute-size", "attribute-total", "attribute-count", "node-count"} {
		t.Run(kind, func(t *testing.T) {
			var tree map[string]any
			if json.Unmarshal(valid, &tree) != nil {
				t.Fatal("fixture")
			}
			nodes := tree["nodes"].([]any)
			n := nodes[0].(map[string]any)
			switch kind {
			case "uid-missing":
				delete(n, "uid")
			case "uid-null":
				n["uid"] = nil
			case "gid-null":
				n["gid"] = nil
			case "mode-missing":
				delete(n, "mode")
			case "mtime-null":
				n["mtime"] = nil
			case "atime-missing":
				delete(n, "atime")
			case "subtree-invalid":
				n["subtree"] = "not-a-tree"
			case "content-missing":
				delete(n, "content")
			case "type-file":
				n["type"] = "file"
			case "special-mode":
				n["mode"] = uint32(1<<31 | 1<<23 | 0755)
			case "generic-attributes":
				n["generic_attributes"] = map[string]any{"windows.creation_time": "unsupported"}
			case "native-error":
				n["error"] = "incomplete"
			case "duplicate-node":
				tree["nodes"] = append(nodes, n)
			case "duplicate-attribute":
				n["extended_attributes"] = []any{map[string]any{"name": "user.x", "value": ""}, map[string]any{"name": "user.x", "value": ""}}
			case "missing-attribute-value":
				n["extended_attributes"] = []any{map[string]any{"name": "user.x"}}
			case "unknown-field":
				n["future_field"] = true
			case "attribute-size":
				n["extended_attributes"] = []any{map[string]any{"name": "user.x", "value": make([]byte, (64<<10)+1)}}
			case "attribute-total", "attribute-count":
				count, size := 5, 64<<10
				if kind == "attribute-count" {
					count, size = 257, 1
				}
				attrs := make([]any, count)
				for i := range attrs {
					attrs[i] = map[string]any{"name": fmt.Sprintf("user.x%d", i), "value": make([]byte, size)}
				}
				n["extended_attributes"] = attrs
			case "node-count":
				tree["nodes"] = make([]any, 4097)
			case "aliased-name":
				clone := make(map[string]any)
				for k, v := range n {
					clone[k] = v
				}
				clone["name"] = `\x72oot`
				tree["nodes"] = append(nodes, clone)
			}
			raw, err := json.Marshal(tree)
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "invalid-utf8":
				raw = append(raw, 0xff)
			case "oversize":
				raw = append(raw, []byte(strings.Repeat(" ", maxOutput))...)
			case "duplicate-field":
				raw = []byte(strings.Replace(string(raw), `"uid":1000`, `"uid":1000,"uid":1000`, 1))
			}
			if _, err := parseRootMetadata(raw, "root"); err == nil {
				t.Fatal("invalid metadata accepted")
			}
		})
	}
}

func FuzzNativeRootMetadata(f *testing.F) {
	f.Add([]byte(`{"nodes":[]}`))
	f.Add([]byte(`{"nodes":null}`))
	f.Add([]byte(`{"nodes":[{"name":"root","type":"dir","mode":2147484141,"mtime":"2023-11-14T22:13:20.000000123Z","atime":"2023-11-14T22:13:20.000000456Z","uid":0,"gid":0,"content":null,"subtree":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","extended_attributes":[{"name":"user.empty","value":""}]}]}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > maxOutput {
			return
		}
		n, err := parseRootMetadata(raw, "root")
		if err == nil && (n.Mode.IsDir() == false || len(n.Attributes) > 256) {
			t.Fatal("parser escaped profile")
		}
	})
}
