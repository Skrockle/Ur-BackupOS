package restic

import (
	"context"
	"io"
	"strings"
)

// compareRestoreSelection accepts only the already projected authenticated
// catalog. fetch must join the native process and require confirmed quiescence.
func compareRestoreSelection(ctx context.Context, c *restoreCatalog, paths []string, fetch func(string, func(io.Reader) error) error, compare func(string, nativeTreeNode, io.Reader) (string, error)) (restoreContentFacts, error) {
	var facts restoreContentFacts
	// Reuse selection validation; this also confirms every requested name and
	// directory ancestor exists. Root projection returns the original catalog.
	checked, err := selectRestoreCatalog(ctx, c, paths)
	if err != nil {
		return facts, err
	}
	if checked != c && objectDigest(checked) != objectDigest(c) {
		return facts, ErrIdentity
	}
	fetchChecked := func(selector string, consume func(io.Reader) error) error {
		called, complete := false, false
		err := fetch(selector, func(r io.Reader) error {
			if called {
				complete = false
				return ErrProtocol
			}
			called = true
			err := consume(r)
			complete = err == nil
			return err
		})
		if err != nil {
			return err
		}
		if !called || !complete {
			return ErrProtocol
		}
		return nil
	}
	digests := make(map[string]string)
	checkFile := func(name string, node nativeTreeNode, r io.Reader) (string, error) {
		if _, duplicate := digests[name]; duplicate {
			return "", ErrProtocol
		}
		digest, err := compare(name, node, r)
		if err != nil {
			return "", err
		}
		if !digestID(digest) {
			return "", ErrProtocol
		}
		digests[name] = digest
		return digest, nil
	}
	for _, name := range paths {
		if ctx.Err() != nil {
			return facts, ErrUnavailable
		}
		if name == "." {
			err = fetchChecked("/", func(r io.Reader) error {
				_, err := compareRestoreTar(ctx, r, c, checkFile)
				return err
			})
		} else {
			node := c.Entries[name]
			switch node.Type {
			case "symlink":
				continue // exact link metadata is checked against target FDs
			case "file":
				err = fetchChecked("/"+name, func(r io.Reader) error {
					limited := &io.LimitedReader{R: r, N: int64(node.Size)}
					if _, err := checkFile(name, node, limited); err != nil {
						return err
					}
					if limited.N != 0 {
						return ErrProtocol
					}
					var extra [1]byte
					if n, err := r.Read(extra[:]); n != 0 || err != io.EOF {
						return ErrProtocol
					}
					return nil
				})
			case "dir":
				subset := &restoreCatalog{Root: node, Entries: make(map[string]nativeTreeNode)}
				for child, entry := range c.Entries {
					if ctx.Err() != nil {
						return facts, ErrUnavailable
					}
					if strings.HasPrefix(child, name+"/") {
						subset.Entries[child] = entry
						if bits := c.Special[child]; bits != 0 {
							subset.addSpecial(child, bits)
						}
						if entry.Type == "file" {
							subset.Files++
							subset.Bytes += entry.Size
						}
					}
				}
				err = fetchChecked("/"+name, func(r io.Reader) error {
					_, err := compareRestoreTar(ctx, r, subset, checkFile)
					return err
				})
			default:
				return facts, ErrProtocol
			}
		}
		if err != nil {
			return facts, err
		}
	}
	if ctx.Err() != nil {
		return facts, ErrUnavailable
	}
	var size uint64
	for name := range digests {
		size += c.Entries[name].Size
	}
	if len(digests) != c.Files || size != c.Bytes {
		return facts, ErrProtocol
	}
	return restoreContentFacts{len(c.Entries), c.Files, c.Bytes, objectDigest(digests)}, nil
}
