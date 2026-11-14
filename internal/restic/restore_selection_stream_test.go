package restic

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

func selectedTestTar(t *testing.T, c *restoreCatalog, prefix string) []byte {
	t.Helper()
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	var names []string
	for name := range c.Entries {
		if prefix == "" || strings.HasPrefix(name, prefix+"/") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		n := c.Entries[name]
		h := &tar.Header{Name: name, Mode: int64(n.Mode.Perm()), Uid: int(*n.UID), Gid: int(*n.GID), ModTime: *n.ModTime}
		switch n.Type {
		case "dir":
			h.Typeflag = tar.TypeDir
		case "symlink":
			h.Typeflag, h.Linkname = tar.TypeSymlink, n.LinkTarget
		case "file":
			h.Typeflag, h.Size = tar.TypeReg, int64(n.Size)
		default:
			t.Fatal("invalid test node")
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if n.Type == "file" && n.Size > 0 {
			if _, err := w.Write([]byte("abc")); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func digestSelectedBytes(_ string, _ nativeTreeNode, r io.Reader) (string, error) {
	h := sha256.New()
	_, err := io.Copy(h, r)
	return hex.EncodeToString(h.Sum(nil)), err
}

func TestRestoreSelectionStreamsUseBoundedTypedDumpsAndKeepWholeRootDigest(t *testing.T) {
	c := selectionCatalog(t)
	c.Entries["empty"] = catalogNode("empty", "dir")
	for _, tc := range []struct{ paths, dumps []string }{
		{[]string{"."}, []string{"/"}},
		{[]string{"parent"}, []string{"/parent"}},
		{[]string{"parent", "parent-like"}, []string{"/parent", "/parent-like"}},
		{[]string{"parent/file[1]*?", "parent/link"}, []string{"/parent/file[1]*?"}},
		{[]string{"parent/link"}, nil},
		{[]string{"parent-like"}, []string{"/parent-like"}},
		{[]string{"empty"}, []string{"/empty"}},
	} {
		t.Run(strings.Join(tc.paths, "+"), func(t *testing.T) {
			selected, err := selectRestoreCatalog(context.Background(), c, tc.paths)
			if err != nil {
				t.Fatal(err)
			}
			var calls []string
			facts, err := compareRestoreSelection(context.Background(), selected, tc.paths, func(selector string, consume func(io.Reader) error) error {
				calls = append(calls, selector)
				name := strings.TrimPrefix(selector, "/")
				if n := selected.Entries[name]; n.Type == "file" {
					body := ""
					if n.Size != 0 {
						body = "abc"
					}
					return consume(strings.NewReader(body))
				}
				return consume(bytes.NewReader(selectedTestTar(t, selected, name)))
			}, digestSelectedBytes)
			if err != nil || !reflect.DeepEqual(calls, tc.dumps) || facts.Entries != len(selected.Entries) || facts.Files != selected.Files || facts.Bytes != selected.Bytes {
				t.Fatal("typed selection stream differs", calls, facts, err)
			}
			digests := map[string]string{}
			for name, node := range selected.Entries {
				if node.Type == "file" {
					body := ""
					if node.Size != 0 {
						body = "abc"
					}
					digests[name], _ = digestSelectedBytes(name, node, strings.NewReader(body))
				}
			}
			if facts.Digest != objectDigest(digests) {
				t.Fatal("aggregate file digest changed")
			}
			if tc.paths[0] == "." {
				previous, err := compareRestoreTar(context.Background(), bytes.NewReader(selectedTestTar(t, c, "")), c, digestSelectedBytes)
				if err != nil || previous != facts {
					t.Fatal("historical whole-root facts changed", err)
				}
			}
		})
	}
}

func TestRestoreSelectionRawStreamsRejectPartialExtraAndUnconfirmedConsumption(t *testing.T) {
	c, err := selectRestoreCatalog(context.Background(), selectionCatalog(t), []string{"parent/file[1]*?"})
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"short", "trailing", "unread", "invalid-digest", "not-called", "twice", "ignored-consumer-error", "native-error", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			compare := digestSelectedBytes
			if mode == "unread" {
				compare = func(string, nativeTreeNode, io.Reader) (string, error) { return strings.Repeat("a", 64), nil }
			}
			if mode == "invalid-digest" {
				compare = func(string, nativeTreeNode, io.Reader) (string, error) { return "invalid", nil }
			}
			_, err := compareRestoreSelection(ctx, c, []string{"parent/file[1]*?"}, func(_ string, consume func(io.Reader) error) error {
				if mode == "not-called" {
					return nil
				}
				body := "abc"
				if mode == "short" || mode == "ignored-consumer-error" {
					body = "ab"
				}
				if mode == "trailing" {
					body = "abcd"
				}
				if err := consume(strings.NewReader(body)); err != nil && mode != "ignored-consumer-error" {
					return err
				}
				if mode == "twice" {
					_ = consume(strings.NewReader(body))
				}
				if mode == "native-error" {
					return ErrUncertain
				}
				if mode == "cancel" {
					cancel()
				}
				return nil
			}, compare)
			if err == nil {
				t.Fatal("unqualified raw stream accepted")
			}
		})
	}
}

func TestRestoreSelectionDirectoryUsesOneStreamForManyFiles(t *testing.T) {
	c := &restoreCatalog{Root: catalogNode("root", "dir"), Entries: map[string]nativeTreeNode{"directory": catalogNode("directory", "dir")}, Files: 1000}
	for i := 0; i < c.Files; i++ {
		name := fmt.Sprintf("file-%04d", i)
		node := catalogNode(name, "file")
		node.Inode = uint64(i + 1)
		c.Entries["directory/"+name] = node
	}
	calls := 0
	facts, err := compareRestoreSelection(context.Background(), c, []string{"directory"}, func(selector string, consume func(io.Reader) error) error {
		calls++
		if selector != "/directory" {
			t.Fatal("directory selection changed")
		}
		return consume(bytes.NewReader(selectedTestTar(t, c, "directory")))
	}, digestSelectedBytes)
	if err != nil || calls != 1 || facts.Files != 1000 || facts.Entries != 1001 || facts.Bytes != 0 {
		t.Fatal("directory created per-file streams", facts, calls, err)
	}
}

func TestNativeDumpStreamArgumentsStayLiteralAndCommandBound(t *testing.T) {
	base := []string{"dump", "--archive", "tar", strings.Repeat("a", 64) + ":/source", "/"}
	for _, selector := range []string{"/", "/file[1]*?", "/!name", "/parent/child"} {
		args := append([]string(nil), base...)
		args[4] = selector
		if !validNativeDump(args) {
			t.Fatal("literal selector rejected", selector)
		}
	}
	for _, selector := range []string{"", ".", "--help", "/.", "//file", "/../file", "/parent/../file", "/parent//file", "/parent/", "/file\\name", "/line\nname", "/" + strings.Repeat("x", 4097)} {
		args := append([]string(nil), base...)
		args[4] = selector
		if validNativeDump(args) {
			t.Fatal("unsafe selector accepted", selector)
		}
		result, err := (&engine{}).invokeOutput(context.Background(), Binding{}, nil, nil, time.Time{}, &bytes.Buffer{}, args...)
		if err == nil || result.Started || !result.Quiet {
			t.Fatal("invalid selector reached native execution")
		}
	}
	for _, at := range []int{0, 1, 2, 3} {
		args := append([]string(nil), base...)
		args[at] = "untrusted"
		if validNativeDump(args) {
			t.Fatal("command or point changed")
		}
	}
	if validNativeDump(append(base, "--extra")) {
		t.Fatal("extra option accepted")
	}
	for _, point := range []string{"latest:/source", strings.Repeat("a", 64) + ":relative", strings.Repeat("a", 64) + ":/source/..", strings.Repeat("a", 64) + ":/line\nroot", strings.Repeat("a", 64) + ":/invalid\xff"} {
		args := append([]string(nil), base...)
		args[3] = point
		if validNativeDump(args) {
			t.Fatal("invalid snapshot/root accepted")
		}
	}
}
