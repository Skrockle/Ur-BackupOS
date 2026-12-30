package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"ur-backupos/internal/sysupdate"
	"ur-backupos/internal/updatesource"
)

// prune deletes old development builds. Only a preview under the exact tag of
// such a build counts; stable versions, the former dev-* and everything else
// stay whatever they say about themselves.
func (p *publisher) prune(ctx context.Context, keep int, out io.Writer) error {
	list, err := p.all(ctx)
	if err != nil {
		return err
	}
	builds := slices.DeleteFunc(list, func(r release) bool {
		name := buildName(r.Tag)
		return name == "" || !r.Prerelease || r.ID < 1
	})
	slices.SortFunc(builds, func(a, b release) int {
		if updatesource.Newer(buildName(a.Tag), buildName(b.Tag)) {
			return -1
		}
		return 1
	})
	for _, r := range builds[min(keep, len(builds)):] {
		if _, err := p.call(ctx, "DELETE", fmt.Sprintf("/releases/%d", r.ID), nil, nil); err != nil {
			return err
		}
		// A draft has no tag yet.
		if status, err := p.call(ctx, "DELETE", "/tags/"+r.Tag, nil, nil); err != nil && status != http.StatusNotFound {
			return errors.Join(errors.New("tag "+r.Tag), err)
		}
		fmt.Fprintln(out, "Removed", r.Tag)
	}
	return nil
}

// nextBuild numbers a build on the way to the stable version next.
func (p *publisher) nextBuild(ctx context.Context, next string, out io.Writer) error {
	if !sysupdate.ValidName(next) || sysupdate.ChannelOf(next) != sysupdate.Stable {
		return errors.New(usage)
	}
	list, err := p.all(ctx)
	if err != nil {
		return err
	}
	last := 0
	for _, r := range list {
		if r.Tag == sysupdate.Tag(next) {
			return errors.New("version " + next + " is published; raise deploy/appliance/release.json first")
		}
		if name, n, _ := strings.Cut(buildName(r.Tag), "-dev."); name == next {
			if n, err := strconv.Atoi(n); err == nil {
				last = max(last, n)
			}
		}
	}
	_, err = fmt.Fprintln(out, last+1)
	return err
}

// add brings further packages to a published build. The lists come last: until
// then no system looks for the parts.
func (p *publisher) add(ctx context.Context, dir string, out io.Writer) error {
	if buildName(p.tag) == "" {
		return errors.New("a stable version is published at once")
	}
	files, err := allFiles(dir, p.name)
	if err != nil {
		return err
	}
	list, err := p.all(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(r release) bool { return r.Tag == p.tag && r.Prerelease && !r.Draft && r.ID > 0 })
	if i < 0 {
		return errors.New(p.tag + " is not published")
	}
	if err = p.tagIsOurs(ctx, false); err != nil {
		return err
	}
	names := sortedNames(files)
	slices.SortStableFunc(names, func(a, b string) int {
		return cmp.Compare(strings.Count(a, ".parts.json"), strings.Count(b, ".parts.json"))
	})
	for _, name := range names {
		if err = p.upload(ctx, list[i].ID, dir, name, files[name]); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		fmt.Fprintln(out, "Sent and read back", name)
	}
	return nil
}

// fetchBase gives the build the complete package of the newest version. The
// one from the last run spares the transfer; its signature is checked as well.
func fetchBase(ctx context.Context, address, path, cache string, out io.Writer) error {
	source, err := updatesource.Parse(address, false)
	if err != nil {
		return err
	}
	client, err := updatesource.Open(source)
	if err != nil {
		return err
	}
	defer client.Close()
	name, err := client.Newest(ctx)
	if err != nil {
		return err
	}
	if name != "" && os.Link(filepath.Join(cache, name+".ubos"), path) == nil {
		_, err = fmt.Fprintln(out, "Kept", name)
		return err
	}
	return fetchLatest(ctx, address, path, sysupdate.Dev, out)
}

func buildName(tag string) string {
	name, ok := strings.CutPrefix(tag, "appliance-")
	if !ok || !sysupdate.ValidName(name) || sysupdate.ChannelOf(name) != sysupdate.Dev {
		return ""
	}
	return name
}
