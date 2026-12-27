// Package objectrepo serves the bounded native REST object routes of exactly
// one restic repository from S3 objects. It is a transport translation only:
// restic keeps the format, encryption and deduplication, and the object layout
// stays the one restic itself uses, so the repository remains readable with
// restic directly over S3. It never authenticates a caller, grants a claim or
// proves a backup.
package objectrepo

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"hash"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"ur-backupos/internal/s3sign"
)

var ErrUnavailable = errors.New("object repository unavailable")

// MaxObjectBytes matches the native object bound of the REST gateway.
const MaxObjectBytes int64 = 64 << 20

const (
	contentTypeV2 = "application/vnd.x.restic.rest.v2"
	emptyDigest   = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	maxListed     = 1 << 20
	maxPageBytes  = 8 << 20
	requestWindow = 5 * time.Minute
)

// Config names one repository. Endpoint, bucket and prefix come from a
// validated immutable binding, never from a request.
type Config struct {
	Endpoint, CACertPath, Bucket, Prefix string
	Access, Secret                       []byte
}

// Repository owns the pinned S3 connection of one repository.
type Repository struct {
	endpoint, host, bucket, prefix string
	access, secret                 string
	client                         *http.Client
	// Full is called when the storage refused an object because the limit of
	// the bucket is reached. Set it before serving; nil ignores it.
	Full      func()
	transport *http.Transport
	ctx       context.Context
	cancel    context.CancelFunc
	inflight  chan struct{}
	mu        sync.Mutex
	writing   map[string]bool
}

func Open(c Config) (*Repository, error) {
	address, err := url.Parse(c.Endpoint)
	if err != nil || address.Scheme != "https" || address.Host == "" || "https://"+address.Host != c.Endpoint || !cleanName(c.Bucket) || strings.Contains(c.Bucket, "/") || c.Prefix != "" && !cleanName(c.Prefix) || len(c.Access) < 1 || len(c.Secret) < 1 {
		return nil, ErrUnavailable
	}
	pem, err := os.ReadFile(c.CACertPath)
	if err != nil {
		return nil, ErrUnavailable
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, ErrUnavailable
	}
	r := &Repository{endpoint: c.Endpoint, host: address.Host, bucket: c.Bucket, prefix: c.Prefix, access: string(c.Access), secret: string(c.Secret), inflight: make(chan struct{}, 16), writing: map[string]bool{}}
	r.transport = &http.Transport{Proxy: nil, DisableCompression: true, TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}, DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext, TLSHandshakeTimeout: 10 * time.Second, MaxConnsPerHost: 16, MaxIdleConnsPerHost: 16, IdleConnTimeout: 30 * time.Second, ResponseHeaderTimeout: 2 * time.Minute, MaxResponseHeaderBytes: 16 << 10}
	r.client = &http.Client{Transport: r.transport, CheckRedirect: func(*http.Request, []*http.Request) error { return ErrUnavailable }}
	r.ctx, r.cancel = context.WithCancel(context.Background())
	return r, nil
}

// Close cancels every running request. The repository cannot be reused.
func (r *Repository) Close() {
	r.cancel()
	r.transport.CloseIdleConnections()
}

func cleanName(value string) bool {
	if value == "" || len(value) > 512 {
		return false
	}
	for _, c := range value {
		if c < 32 || c == 127 || c == '\\' {
			return false
		}
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func objectID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func (r *Repository) root() string {
	if r.prefix == "" {
		return ""
	}
	return r.prefix + "/"
}

// key is restic's own S3 layout: packs are sharded by their first two digits.
func (r *Repository) key(kind, name string) string {
	switch kind {
	case "config":
		return r.root() + "config"
	case "data":
		return r.root() + "data/" + name[:2] + "/" + name
	default:
		return r.root() + kind + "/" + name
	}
}

func escapePath(value string) string {
	segments := strings.Split(value, "/")
	for i := range segments {
		segments[i] = s3sign.URIEncode(segments[i])
	}
	return strings.Join(segments, "/")
}

func (r *Repository) do(ctx context.Context, method, key string, query []s3sign.Pair, headers map[string]string, body io.Reader, length int64, digest string) (*http.Response, error) {
	path := "/" + r.bucket
	if key != "" {
		path += "/" + escapePath(key)
	}
	// Host is part of the signature (SigV4), although it is sent separately.
	signedHeaders := map[string]string{"host": r.host}
	for name, value := range headers {
		signedHeaders[name] = value
	}
	signed := s3sign.SignDigest(method, r.host, path, query, signedHeaders, digest, r.access, r.secret, time.Now())
	target := r.endpoint + path
	if signed.CanonicalQuery != "" {
		target += "?" + signed.CanonicalQuery
	}
	request, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, ErrUnavailable
	}
	request.ContentLength = length
	if length == 0 {
		request.Body = http.NoBody
	}
	for name, value := range signed.Headers {
		if name != "host" {
			request.Header.Set(name, value)
		}
	}
	response, err := r.client.Do(request)
	if err != nil {
		// The transport error can name the endpoint; callers only learn the class.
		return nil, ErrUnavailable
	}
	return response, nil
}

func discard(response *http.Response) {
	io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	response.Body.Close()
}

// Access selects one fixed route set; it is never derived from a request.
type Access int

const (
	// Restore reads the repository and manages only the locks this handler
	// created itself.
	Restore Access = iota
	// Append adds data, index, snapshot and lock objects and removes locks.
	// It never replaces an object and never writes a key or the configuration.
	Append
)

type handler struct {
	repository *Repository
	access     Access
	mu         sync.Mutex
	locks      map[string]bool
}

// Handler serves "/config", "/<kind>/" and "/<kind>/<id>". The caller has
// already authenticated the peer and bound it to this repository.
func (r *Repository) Handler(access Access) http.Handler {
	return &handler{repository: r, access: access, locks: map[string]bool{}}
}

func (h *handler) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	r := h.repository
	deny := func() { http.Error(w, "repository route unavailable", http.StatusNotFound) }
	if request.URL.RawQuery != "" || request.URL.ForceQuery || request.URL.RawPath != "" {
		deny()
		return
	}
	parts := strings.Split(strings.TrimPrefix(request.URL.Path, "/"), "/")
	kind, name := parts[0], ""
	switch {
	case len(parts) == 1 && kind == "config":
	case len(parts) == 2 && (kind == "data" || kind == "keys" || kind == "locks" || kind == "snapshots" || kind == "index"):
		name = parts[1]
		if name != "" && !objectID(name) {
			deny()
			return
		}
	default:
		deny()
		return
	}
	if request.Method != http.MethodPost && (request.ContentLength != 0 || len(request.TransferEncoding) != 0) {
		deny()
		return
	}
	select {
	case r.inflight <- struct{}{}:
		defer func() { <-r.inflight }()
	case <-request.Context().Done():
		return
	case <-r.ctx.Done():
		http.Error(w, "repository closed", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), requestWindow)
	defer cancel()
	stop := context.AfterFunc(r.ctx, cancel)
	defer stop()
	listing := kind != "config" && name == ""
	switch request.Method {
	case http.MethodGet:
		if listing {
			h.list(ctx, w, request, kind)
			return
		}
		h.read(ctx, w, request, r.key(kind, name))
	case http.MethodHead:
		if listing {
			deny()
			return
		}
		h.read(ctx, w, request, r.key(kind, name))
	case http.MethodPost:
		writable := kind == "locks" || h.access == Append && (kind == "data" || kind == "index" || kind == "snapshots")
		if listing || !writable {
			http.Error(w, "repository object protected", http.StatusForbidden)
			return
		}
		h.write(ctx, w, request, kind, name)
	case http.MethodDelete:
		if listing || kind != "locks" || h.access == Restore && !h.ownLock(name) {
			http.Error(w, "repository object protected", http.StatusForbidden)
			return
		}
		h.unlock(ctx, w, name)
	default:
		deny()
	}
}

func (h *handler) ownLock(name string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.locks[name]
}

func unavailable(w http.ResponseWriter) {
	http.Error(w, "repository storage unavailable", http.StatusBadGateway)
}

func validRange(value string) bool {
	bounds, ok := strings.CutPrefix(value, "bytes=")
	first, last, dash := strings.Cut(bounds, "-")
	if !ok || !dash || len(value) > 64 {
		return false
	}
	start, err := strconv.ParseUint(first, 10, 62)
	if err != nil {
		return false
	}
	if last == "" {
		return true
	}
	end, err := strconv.ParseUint(last, 10, 62)
	return err == nil && end >= start
}

func (h *handler) read(ctx context.Context, w http.ResponseWriter, request *http.Request, key string) {
	headers := map[string]string{}
	if value := request.Header.Get("Range"); value != "" && request.Method == http.MethodGet {
		if !validRange(value) {
			http.Error(w, "invalid range", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		headers["range"] = value
	}
	response, err := h.repository.do(ctx, request.Method, key, nil, headers, nil, 0, emptyDigest)
	if err != nil {
		unavailable(w)
		return
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
	case http.StatusRequestedRangeNotSatisfiable:
		http.Error(w, "invalid range", http.StatusRequestedRangeNotSatisfiable)
		return
	case http.StatusNotFound:
		// A missing bucket must not look like a missing object. HEAD carries no
		// error body; its 404 stays an absence hint, never a proof.
		if request.Method == http.MethodGet && errorCode(response.Body) != "NoSuchKey" {
			unavailable(w)
			return
		}
		http.Error(w, "repository object missing", http.StatusNotFound)
		return
	default:
		unavailable(w)
		return
	}
	if response.ContentLength < 0 || response.ContentLength > MaxObjectBytes || headers["range"] != "" && response.StatusCode != http.StatusPartialContent {
		unavailable(w)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(response.ContentLength, 10))
	if value := response.Header.Get("Content-Range"); value != "" {
		w.Header().Set("Content-Range", value)
	}
	w.WriteHeader(response.StatusCode)
	if request.Method == http.MethodHead {
		return
	}
	if n, err := io.Copy(w, response.Body); err != nil || n != response.ContentLength {
		// Never let a truncated object end as a complete response.
		panic(http.ErrAbortHandler)
	}
}

func errorCode(body io.Reader) string {
	var reply struct {
		Code string `xml:"Code"`
	}
	data, err := io.ReadAll(io.LimitReader(body, 64<<10))
	if err != nil || xml.Unmarshal(data, &reply) != nil {
		return ""
	}
	return reply.Code
}

type listed struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type page struct {
	XMLName   xml.Name `xml:"ListBucketResult"`
	Truncated *bool    `xml:"IsTruncated"`
	Next      string   `xml:"NextContinuationToken"`
	Contents  []struct {
		Key  string `xml:"Key"`
		Size int64  `xml:"Size"`
	} `xml:"Contents"`
}

func (r *Repository) page(ctx context.Context, prefix, token string) (page, error) {
	query := []s3sign.Pair{{Key: "list-type", Value: "2"}, {Key: "max-keys", Value: "1000"}, {Key: "prefix", Value: prefix}}
	if token != "" {
		query = append(query, s3sign.Pair{Key: "continuation-token", Value: token})
	}
	response, err := r.do(ctx, http.MethodGet, "", query, nil, nil, 0, emptyDigest)
	if err != nil {
		return page{}, err
	}
	defer discard(response)
	data, err := io.ReadAll(io.LimitReader(response.Body, maxPageBytes+1))
	var p page
	if err != nil || response.StatusCode != http.StatusOK || len(data) > maxPageBytes || xml.Unmarshal(data, &p) != nil || p.Truncated == nil || *p.Truncated && p.Next == "" || *p.Truncated && p.Next == token {
		return page{}, ErrUnavailable
	}
	return p, nil
}

// list streams every object of one kind. An unknown object, a failed page or a
// missing bucket never ends as a shorter but valid listing: restic treats a
// 404 listing as empty, so those cases answer 502 or abort the connection.
func (h *handler) list(ctx context.Context, w http.ResponseWriter, request *http.Request, kind string) {
	if request.Header.Get("Accept") != contentTypeV2 {
		http.Error(w, "repository listing version unsupported", http.StatusNotAcceptable)
		return
	}
	r := h.repository
	prefix := r.root() + kind + "/"
	token, count := "", 0
	for first := true; ; first = false {
		p, err := r.page(ctx, prefix, token)
		var chunk bytes.Buffer
		if err == nil {
			for _, object := range p.Contents {
				name := object.Key[strings.LastIndexByte(object.Key, '/')+1:]
				if count++; count > maxListed || !objectID(name) || object.Key != r.key(kind, name) || object.Size < 0 {
					err = ErrUnavailable
					break
				}
				entry, _ := json.Marshal(listed{name, object.Size})
				if count > 1 {
					chunk.WriteByte(',')
				}
				chunk.Write(entry)
			}
		}
		if err != nil {
			if first {
				unavailable(w)
				return
			}
			panic(http.ErrAbortHandler)
		}
		if first {
			w.Header().Set("Content-Type", contentTypeV2)
			io.WriteString(w, "[")
		}
		if _, err := w.Write(chunk.Bytes()); err != nil {
			panic(http.ErrAbortHandler)
		}
		if !*p.Truncated {
			io.WriteString(w, "]")
			return
		}
		token = p.Next
	}
}

// verified releases the last byte only after the whole body matched its name,
// so a wrong or short upload can never complete on the storage side.
type verified struct {
	body      io.Reader
	digest    hash.Hash
	want      string
	remaining int64
	failed    bool
}

func (v *verified) Read(p []byte) (int, error) {
	if v.failed {
		return 0, ErrUnavailable
	}
	if v.remaining == 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > v.remaining {
		p = p[:v.remaining]
	}
	n, err := v.body.Read(p)
	v.digest.Write(p[:n])
	v.remaining -= int64(n)
	if v.remaining == 0 {
		if hex.EncodeToString(v.digest.Sum(nil)) != v.want {
			v.failed = true
			return 0, ErrUnavailable
		}
		return n, nil
	}
	if err != nil {
		v.failed = true
		return 0, ErrUnavailable
	}
	return n, nil
}

func (r *Repository) reserve(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.writing[key] {
		return false
	}
	r.writing[key] = true
	return true
}

func (r *Repository) release(key string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.writing, key)
}

// write stores one object whose name is the SHA-256 of its content. An
// existing object is never replaced: a repeated upload of the same verified
// content succeeds without a write, anything else is refused.
func (h *handler) write(ctx context.Context, w http.ResponseWriter, request *http.Request, kind, name string) {
	r := h.repository
	length := request.ContentLength
	if length < 1 {
		http.Error(w, "object length required", http.StatusLengthRequired)
		return
	}
	if length > MaxObjectBytes {
		http.Error(w, "object too large", http.StatusRequestEntityTooLarge)
		return
	}
	key := r.key(kind, name)
	if !r.reserve(key) {
		http.Error(w, "object upload already running", http.StatusConflict)
		return
	}
	defer r.release(key)
	body := &verified{body: request.Body, digest: sha256.New(), want: name, remaining: length}
	exists, size, err := r.stat(ctx, key)
	if err != nil {
		unavailable(w)
		return
	}
	if exists {
		if _, err := io.Copy(io.Discard, body); err != nil {
			http.Error(w, "object content mismatch", http.StatusBadRequest)
			return
		}
		if size != length {
			http.Error(w, "repository object protected", http.StatusForbidden)
			return
		}
		h.stored(w, kind, name)
		return
	}
	raw, _ := hex.DecodeString(name)
	response, err := r.do(ctx, http.MethodPut, key, nil, map[string]string{"content-type": "application/octet-stream", "if-none-match": "*", "x-amz-checksum-sha256": base64.StdEncoding.EncodeToString(raw)}, io.NopCloser(body), length, name)
	if err != nil {
		if body.failed {
			http.Error(w, "object content mismatch", http.StatusBadRequest)
			return
		}
		unavailable(w)
		return
	}
	defer discard(response)
	switch response.StatusCode {
	case http.StatusOK:
		h.stored(w, kind, name)
	case http.StatusPreconditionFailed, http.StatusConflict:
		http.Error(w, "repository object protected", http.StatusForbidden)
	default:
		if response.StatusCode == http.StatusBadRequest && limitReached(response.Body) {
			if r.Full != nil {
				r.Full()
			}
			// restic gives up on 507 at once and removes its lock; it repeats
			// a 502 for fifteen minutes.
			http.Error(w, "repository storage limit reached", http.StatusInsufficientStorage)
			return
		}
		unavailable(w)
	}
}

// limitReached recognizes RustFS refusing an object because of the bucket
// quota. RustFS has no code of its own for it, only this fixed message. A full
// pool is a 503 like every other trouble of the storage and is not told apart.
func limitReached(body io.Reader) bool {
	var reply struct {
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
	}
	data, err := io.ReadAll(io.LimitReader(body, 64<<10))
	return err == nil && xml.Unmarshal(data, &reply) == nil && reply.Code == "InvalidRequest" && strings.HasPrefix(reply.Message, "Bucket quota exceeded.")
}

func (h *handler) stored(w http.ResponseWriter, kind, name string) {
	if kind == "locks" {
		h.mu.Lock()
		h.locks[name] = true
		h.mu.Unlock()
	}
	w.WriteHeader(http.StatusOK)
}

func (r *Repository) stat(ctx context.Context, key string) (bool, int64, error) {
	response, err := r.do(ctx, http.MethodHead, key, nil, nil, nil, 0, emptyDigest)
	if err != nil {
		return false, 0, err
	}
	discard(response)
	switch response.StatusCode {
	case http.StatusOK:
		return true, response.ContentLength, nil
	case http.StatusNotFound:
		return false, 0, nil
	}
	return false, 0, ErrUnavailable
}

func (h *handler) unlock(ctx context.Context, w http.ResponseWriter, name string) {
	response, err := h.repository.do(ctx, http.MethodDelete, h.repository.key("locks", name), nil, nil, nil, 0, emptyDigest)
	if err != nil {
		unavailable(w)
		return
	}
	defer discard(response)
	switch response.StatusCode {
	case http.StatusOK, http.StatusNoContent:
		h.mu.Lock()
		delete(h.locks, name)
		h.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	case http.StatusNotFound:
		http.Error(w, "repository object missing", http.StatusNotFound)
	default:
		unavailable(w)
	}
}

// Inspect tells an empty prefix from an initialized or interrupted
// repository: config is nil when none is stored, used reports any object.
func (r *Repository) Inspect(ctx context.Context) (config []byte, used bool, err error) {
	p, err := r.page(ctx, r.root(), "")
	if err != nil {
		return nil, false, err
	}
	if len(p.Contents) == 0 {
		return nil, *p.Truncated, nil
	}
	response, err := r.do(ctx, http.MethodGet, r.key("config", ""), nil, nil, nil, 0, emptyDigest)
	if err != nil {
		return nil, true, err
	}
	defer discard(response)
	if response.StatusCode == http.StatusNotFound && errorCode(response.Body) == "NoSuchKey" {
		return nil, true, nil
	}
	config, err = io.ReadAll(io.LimitReader(response.Body, 64<<10+1))
	if err != nil || response.StatusCode != http.StatusOK || len(config) == 0 || len(config) > 64<<10 {
		return nil, true, ErrUnavailable
	}
	return config, true, nil
}

// CreatedPrefixes are the only places where the console creates a repository
// in the bucket of a source. An interrupted attempt keeps its place because
// object lock protects it; the storage key may release locks below each one.
func CreatedPrefixes() []string { return []string{"r1", "r2", "r3", "r4", "r5"} }
