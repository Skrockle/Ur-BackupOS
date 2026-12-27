package restic

import (
	"bytes"
	"encoding/json"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
	"ur-backupos/internal/strictjson"
)

// This is the pinned restic cat-tree CLI schema, not a repository decoder.
// The native engine owns authentication, decryption and tree resolution.
type nativeTreeNode struct {
	Name              string                     `json:"name"`
	Type              string                     `json:"type"`
	Mode              *os.FileMode               `json:"mode,omitempty"`
	ModTime           *time.Time                 `json:"mtime,omitempty"`
	AccessTime        *time.Time                 `json:"atime,omitempty"`
	ChangeTime        *time.Time                 `json:"ctime,omitempty"`
	UID               *uint32                    `json:"uid"`
	GID               *uint32                    `json:"gid"`
	User              string                     `json:"user,omitempty"`
	Group             string                     `json:"group,omitempty"`
	Inode             uint64                     `json:"inode,omitempty"`
	DeviceID          uint64                     `json:"device_id,omitempty"`
	Size              uint64                     `json:"size,omitempty"`
	Links             uint64                     `json:"links,omitempty"`
	LinkTarget        string                     `json:"linktarget,omitempty"`
	LinkTargetRaw     []byte                     `json:"linktarget_raw,omitempty"`
	Attributes        []rootAttribute            `json:"extended_attributes,omitempty"`
	GenericAttributes map[string]json.RawMessage `json:"generic_attributes,omitempty"`
	Device            uint64                     `json:"device,omitempty"`
	Content           json.RawMessage            `json:"content"`
	Subtree           *string                    `json:"subtree,omitempty"`
	Error             string                     `json:"error,omitempty"`
}
type rootAttribute struct {
	Name  string `json:"name"`
	Value []byte `json:"value"`
}
type rootMetadata struct {
	UID, GID            uint32
	Mode                os.FileMode
	ModTime, AccessTime time.Time
	Attributes          []rootAttribute
}

func treeComponent(name string) bool {
	return len(name) > 0 && len(name) <= 255 && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00")
}

// Parent trees are bounded like the other native metadata responses. A larger
// or unsupported tree is refused, never truncated into an apparent success.
func parseRootMetadata(raw []byte, name string) (rootMetadata, error) {
	return parseOwnedRootMetadata(raw, name, false)
}

func parseOwnedRootMetadata(raw []byte, name string, serviceOwner bool) (rootMetadata, error) {
	var empty rootMetadata
	nodes, err := parseNativeTree(raw)
	if err != nil || !treeComponent(name) {
		return empty, ErrProtocol
	}
	var selected *nativeTreeNode
	for i := range nodes {
		if nodes[i].Name == name {
			selected = &nodes[i]
		}
	}
	if selected == nil {
		return empty, ErrIdentity
	}
	if serviceOwner {
		takeSpecialMode(selected)
	}
	return directoryMetadata(*selected)
}

func parseNativeTree(raw []byte) ([]nativeTreeNode, error) {
	var tree struct {
		Nodes []nativeTreeNode `json:"nodes"`
	}
	if len(raw) > maxOutput || !utf8.Valid(raw) || strictjson.Decode(raw, &tree) != nil || tree.Nodes == nil || len(tree.Nodes) > 4096 {
		return nil, ErrProtocol
	}
	seen := make(map[string]bool, len(tree.Nodes))
	for i := range tree.Nodes {
		n := &tree.Nodes[i]
		decoded, err := strconv.Unquote(`"` + n.Name + `"`)
		if err != nil || !treeComponent(decoded) || seen[decoded] {
			return nil, ErrProtocol
		}
		seen[decoded] = true
		n.Name = decoded
	}
	return tree.Nodes, nil
}

func directoryMetadata(node nativeTreeNode) (rootMetadata, error) {
	var empty rootMetadata
	n := &node
	if n.Type != "dir" || n.Mode == nil || *n.Mode & ^(os.ModeDir|os.ModePerm) != 0 || *n.Mode&os.ModeDir == 0 || n.Subtree == nil || !digestID(*n.Subtree) || !bytes.Equal(bytes.TrimSpace(n.Content), []byte("null")) || n.LinkTarget != "" || len(n.LinkTargetRaw) != 0 || n.Device != 0 {
		return empty, ErrProtocol
	}
	return requiredNodeMetadata(node)
}

func requiredNodeMetadata(node nativeTreeNode) (rootMetadata, error) {
	var empty rootMetadata
	n := &node
	if n.Mode == nil || n.UID == nil || n.GID == nil || n.ModTime == nil || n.AccessTime == nil || n.ModTime.IsZero() || n.AccessTime.IsZero() || n.Error != "" || len(n.GenericAttributes) != 0 || len(n.Attributes) > 256 {
		return empty, ErrProtocol
	}
	attrs := make(map[string]bool, len(n.Attributes))
	total := 0
	for _, attr := range n.Attributes {
		total += len(attr.Value)
		if len(attr.Name) < 1 || len(attr.Name) > 255 || strings.ContainsRune(attr.Name, 0) || attr.Value == nil || len(attr.Value) > 64<<10 || total > 256<<10 || attrs[attr.Name] {
			return empty, ErrProtocol
		}
		attrs[attr.Name] = true
	}
	sort.Slice(n.Attributes, func(i, j int) bool { return n.Attributes[i].Name < n.Attributes[j].Name })
	return rootMetadata{*n.UID, *n.GID, *n.Mode, *n.ModTime, *n.AccessTime, n.Attributes}, nil
}
