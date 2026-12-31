package rustfsiam

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"ur-backupos/internal/poolusage"
	"ur-backupos/internal/restic"
	"ur-backupos/internal/s3sign"
)

// SourceBuckets reads what the engine knows about the buckets of the computers.
// It changes nothing. Size and number of objects come from the last scan of the
// engine; a new bucket has none yet.
func (a *Admin) SourceBuckets(ctx context.Context) ([]poolusage.Bucket, error) {
	var list struct {
		Names []string `xml:"Buckets>Bucket>Name"`
	}
	if err := a.readXML(ctx, "list-buckets", "/", "", &list); err != nil {
		return nil, err
	}
	status, body, err := a.do(ctx, http.MethodGet, "datausageinfo", nil, nil)
	if err = expectOK("datausageinfo", status, body, err); err != nil {
		return nil, err
	}
	var usage struct {
		Buckets map[string]struct {
			Size    *uint64 `json:"size"`
			Objects *uint64 `json:"objects_count"`
		} `json:"buckets_usage"`
	}
	if json.Unmarshal(body, &usage) != nil {
		return nil, fmt.Errorf("%w: datausageinfo: unreadable answer", ErrAdmin)
	}
	out := []poolusage.Bucket{}
	slices.Sort(list.Names)
	for _, name := range list.Names {
		if !restic.S3BucketValid(name) || !strings.HasPrefix(name, "ubos-s-") && !strings.HasPrefix(name, "ubos-h-") {
			continue
		}
		b := poolusage.Bucket{Name: name, SizeBytes: usage.Buckets[name].Size, Objects: usage.Buckets[name].Objects}
		quota, err := a.BucketQuota(ctx, name)
		if err != nil {
			return nil, err
		}
		b.QuotaBytes = &quota
		var lock struct {
			Mode string `xml:"Rule>DefaultRetention>Mode"`
			Days *int   `xml:"Rule>DefaultRetention>Days"`
		}
		if err = a.readXML(ctx, "get-object-lock", "/"+name, "object-lock", &lock); err != nil {
			return nil, err
		}
		b.LockMode, b.LockDays = lock.Mode, lock.Days
		var versioning struct {
			Status string `xml:"Status"`
		}
		if err = a.readXML(ctx, "get-versioning", "/"+name, "versioning", &versioning); err != nil {
			return nil, err
		}
		b.Versioning = versioning.Status
		if out = append(out, b); len(out) == poolusage.MaxBuckets {
			break
		}
	}
	if !poolusage.Valid(out) {
		return nil, fmt.Errorf("%w: unexpected bucket facts", ErrAdmin)
	}
	return out, nil
}

// readXML reads one S3 answer about a bucket. A bucket without the setting
// answers 404 and leaves out as it is.
func (a *Admin) readXML(ctx context.Context, op, path, setting string, out any) error {
	var query []s3sign.Pair
	if setting != "" {
		query = []s3sign.Pair{{Key: setting}}
	}
	status, body, err := a.request(ctx, http.MethodGet, path, query, nil)
	err = expectOK(op, status, body, err)
	var answer *StatusError
	if setting != "" && errors.As(err, &answer) && answer.Status == http.StatusNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	if xml.Unmarshal(body, out) != nil {
		return fmt.Errorf("%w: %s: unreadable answer", ErrAdmin, op)
	}
	return nil
}
