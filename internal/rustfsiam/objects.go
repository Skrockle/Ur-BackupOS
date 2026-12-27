package rustfsiam

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"time"

	"ur-backupos/internal/s3sign"
)

// Objects stores a few files of the appliance itself in one bucket of its own
// pool. Backups never go this way.
type Objects struct {
	admin  *Admin
	bucket string
}

// Object is one stored file.
type Object struct {
	Key  string
	Size int64
}

// ErrNoBucket: nothing was stored yet.
var ErrNoBucket = errors.New("bucket does not exist")

var (
	ownBucket = regexp.MustCompile(`^ubos-[a-z]{3,20}$`)
	objectKey = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.-]{0,99}$`)
)

// Objects opens a bucket of the appliance. The names of source buckets are not
// accepted.
func (a *Admin) Objects(bucket string) (Objects, error) {
	if !ownBucket.MatchString(bucket) {
		return Objects{}, ErrAdmin
	}
	// The context limits a transfer, not the 30 seconds of an admin call.
	client := *a.client
	client.Timeout = 0
	own := *a
	own.client = &client
	return Objects{&own, bucket}, nil
}

// send returns the answer only for a 2xx status.
func (o Objects) send(ctx context.Context, op, method, key string, query []s3sign.Pair, body io.Reader, size int64, sum string) (*http.Response, error) {
	path := "/" + o.bucket
	if key != "" {
		if !objectKey.MatchString(key) {
			return nil, ErrAdmin
		}
		path += "/" + key
	}
	if sum == "" {
		sum = digestHex("")
	}
	signed := s3sign.SignDigest(method, o.admin.host, path, query, nil, sum, o.admin.access, o.admin.secret, time.Now().UTC())
	target := o.admin.endpoint + path
	if signed.CanonicalQuery != "" {
		target += "?" + signed.CanonicalQuery
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	req.Host, req.ContentLength = o.admin.host, size
	for k, v := range signed.Headers {
		req.Header.Set(http.CanonicalHeaderKey(k), v)
	}
	resp, err := o.admin.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrAdmin, op, err)
	}
	if resp.StatusCode/100 != 2 {
		text, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		resp.Body.Close()
		return nil, &StatusError{Op: op, Status: resp.StatusCode, reason: reason(text)}
	}
	return resp, nil
}

func (o Objects) call(ctx context.Context, op, method, key string, query []s3sign.Pair, body io.Reader, size int64, sum string) error {
	resp, err := o.send(ctx, op, method, key, query, body, size, sum)
	if err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return errors.Join(err, resp.Body.Close())
}

// Create makes the bucket. The engine refuses that while a disk is missing,
// and what it keeps of the attempt makes the name unusable for good.
func (o Objects) Create(ctx context.Context) error {
	complete, err := o.admin.DisksComplete(ctx)
	if err != nil {
		return err
	}
	if !complete {
		return errors.New("a new bucket needs all disks of the pool; a disk is missing")
	}
	return o.call(ctx, "create-bucket", http.MethodPut, "", nil, nil, 0, "")
}

// List returns the stored files, at most a thousand.
func (o Objects) List(ctx context.Context) ([]Object, error) {
	resp, err := o.send(ctx, "list-objects", http.MethodGet, "", []s3sign.Pair{{Key: "list-type", Value: "2"}}, nil, 0, "")
	var status *StatusError
	if errors.As(err, &status) && status.Status == http.StatusNotFound {
		return nil, ErrNoBucket
	}
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var answer struct {
		XMLName   xml.Name `xml:"ListBucketResult"`
		Truncated bool     `xml:"IsTruncated"`
		Contents  []struct {
			Key  string `xml:"Key"`
			Size int64  `xml:"Size"`
		} `xml:"Contents"`
	}
	if xml.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&answer) != nil || answer.Truncated {
		return nil, fmt.Errorf("%w: list-objects: unreadable answer", ErrAdmin)
	}
	out := []Object{}
	for _, c := range answer.Contents {
		out = append(out, Object{c.Key, c.Size})
	}
	return out, nil
}

// Put stores a file whose size and SHA-256 are known.
func (o Objects) Put(ctx context.Context, key string, body io.Reader, size int64, sum string) error {
	if key == "" {
		return ErrAdmin
	}
	return o.call(ctx, "put-object", http.MethodPut, key, nil, io.NopCloser(body), size, sum)
}

// Get copies a stored file of at most limit bytes to w.
func (o Objects) Get(ctx context.Context, key string, w io.Writer, limit int64) error {
	if key == "" {
		return ErrAdmin
	}
	resp, err := o.send(ctx, "get-object", http.MethodGet, key, nil, nil, 0, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if err == nil && (n > limit || resp.ContentLength >= 0 && n != resp.ContentLength) {
		err = errors.New("stored file is incomplete or too large")
	}
	return err
}

// Delete removes a stored file.
func (o Objects) Delete(ctx context.Context, key string) error {
	if key == "" {
		return ErrAdmin
	}
	return o.call(ctx, "delete-object", http.MethodDelete, key, nil, nil, 0, "")
}
