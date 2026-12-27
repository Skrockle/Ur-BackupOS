package restic

import (
	"archive/tar"
	"context"
	"io"
	"path"
	"strings"
	"time"
)

type restoreContentFacts struct {
	Entries, Files int
	Bytes          uint64
	Digest         string
}
type restoreBudgetReader struct {
	ctx              context.Context
	r                io.Reader
	remaining, count int64
	sawEOF           bool
}

func (r *restoreBudgetReader) Read(buf []byte) (int, error) {
	if r.ctx.Err() != nil {
		return 0, ErrUnavailable
	}
	if r.remaining <= 0 {
		return 0, ErrProtocol
	}
	if int64(len(buf)) > r.remaining {
		buf = buf[:r.remaining]
	}
	n, err := r.r.Read(buf)
	if n == 0 && err == io.EOF {
		r.sawEOF = true
	}
	r.remaining -= int64(n)
	r.count += int64(n)
	return n, err
}

func compareRestoreTar(ctx context.Context, input io.Reader, c *restoreCatalog, compare func(string, nativeTreeNode, io.Reader) (string, error)) (restoreContentFacts, error) {
	var facts restoreContentFacts
	if c == nil || len(c.Entries) > maxRestoreEntries || c.Bytes > maxRestoreBytes {
		return facts, ErrProtocol
	}
	budget := &restoreBudgetReader{ctx: ctx, r: input, remaining: int64(c.Bytes) + int64(len(c.Entries)+1)*2048 + 2*maxRestoreMetadata}
	r := tar.NewReader(budget)
	seen := map[string]bool{}
	digests := map[string]string{}
	for {
		if ctx.Err() != nil {
			return facts, ErrUnavailable
		}
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return facts, ErrProtocol
		}
		name := h.Name
		if h.Typeflag == tar.TypeDir {
			name = strings.TrimSuffix(name, "/")
		}
		if name == "" || name == "." || path.IsAbs(name) || path.Clean(name) != name || strings.ContainsRune(name, 0) || name == ".." || strings.HasPrefix(name, "../") || seen[name] {
			return facts, ErrProtocol
		}
		node, exists := c.Entries[name]
		if !exists {
			return facts, ErrIdentity
		}
		// The pinned dumper leaves Header.Format unspecified. Go's writer
		// rounds mtime to seconds and drops atime/ctime in this mode. Required
		// exact times are therefore checked from native Nodes against target FDs.
		if h.Uid < 0 || h.Gid < 0 || uint64(h.Uid) != uint64(*node.UID) || uint64(h.Gid) != uint64(*node.GID) || h.Mode != int64(uint32(node.Mode.Perm())|c.Special[name]) || !h.ModTime.Equal(node.ModTime.Round(time.Second)) || !h.AccessTime.IsZero() {
			return facts, ErrIdentity
		}
		switch node.Type {
		case "file":
			if h.Typeflag != tar.TypeReg || h.Size < 0 || uint64(h.Size) != node.Size || h.Linkname != "" {
				return facts, ErrProtocol
			}
			limited := &io.LimitedReader{R: r, N: h.Size}
			digest, err := compare(name, node, limited)
			if err != nil {
				return facts, err
			}
			if limited.N != 0 || !digestID(digest) {
				return facts, ErrProtocol
			}
			digests[name] = digest
			facts.Files++
			facts.Bytes += node.Size
		case "dir":
			if h.Typeflag != tar.TypeDir || h.Size != 0 || h.Linkname != "" {
				return facts, ErrProtocol
			}
		case "symlink":
			target := node.LinkTarget
			if node.LinkTargetRaw != nil {
				target = string(node.LinkTargetRaw)
			}
			if h.Typeflag != tar.TypeSymlink || h.Size != 0 || h.Linkname != target {
				return facts, ErrProtocol
			}
		default:
			return facts, ErrProtocol
		}
		seen[name] = true
		facts.Entries++
	}
	if len(seen) != len(c.Entries) || facts.Files != c.Files || facts.Bytes != c.Bytes || budget.count < 1024 || budget.count%512 != 0 || budget.sawEOF {
		return facts, ErrProtocol
	}
	var extra [1]byte
	if n, err := budget.Read(extra[:]); n != 0 || err != io.EOF {
		return facts, ErrProtocol
	}
	facts.Digest = objectDigest(digests)
	return facts, nil
}
