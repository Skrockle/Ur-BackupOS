package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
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

func buildName(tag string) string {
	name, ok := strings.CutPrefix(tag, "appliance-")
	if !ok || !sysupdate.ValidName(name) || sysupdate.ChannelOf(name) != sysupdate.Dev {
		return ""
	}
	return name
}
