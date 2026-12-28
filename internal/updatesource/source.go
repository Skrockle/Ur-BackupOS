// Package updatesource looks for new versions on the release page of a Gitea
// repository and fetches them. Everything it receives is untrusted: it decides
// what is offered, never what may be installed. That is decided by the root
// helper from the signature of the finished package.
package updatesource

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ur-backupos/internal/sysupdate"
)

// Default is where the versions of the product are published.
const Default = "https://git.gozdzik.online/Justus/Ur-BackupOS"

const (
	maxAnswer    = 4 << 20
	maxRedirects = 3
	headerWait   = 30 * time.Second
	// stall ends a transfer that has stopped; a slow one may go on.
	stall = 60 * time.Second
)

// Reasons that the page can explain. An answer itself is never shown.
var (
	ErrAddress = errors.New("invalid update source")
	ErrConnect = errors.New("update source not reachable")
	ErrTLS     = errors.New("certificate of the update source refused")
	ErrAnswer  = errors.New("update source gave no usable answer")
	ErrDamaged = errors.New("part of the update arrived damaged")
)

var (
	pathPattern = regexp.MustCompile(`^/[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)
	tagPattern  = regexp.MustCompile(`^v([0-9]{1,4}(?:\.[0-9]{1,4}){1,2})$`)
)

// Source is one repository. Insecure accepts any certificate: whoever can read
// along may then hide versions, but not bring in foreign ones.
type Source struct {
	Address  string `json:"address"`
	Insecure bool   `json:"insecure,omitempty"`
}

// Parse accepts https, and plain http for a private address only.
func Parse(address string, insecure bool) (Source, error) {
	u, err := url.Parse(strings.TrimSuffix(strings.TrimSpace(address), "/"))
	if err != nil || len(address) > 512 || u.Host == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || !pathPattern.MatchString(u.EscapedPath()) || strings.Contains(u.Path, "/..") || strings.Contains(u.Path, "/./") {
		return Source{}, ErrAddress
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return Source{}, ErrAddress
		}
	}
	switch u.Scheme {
	case "https":
	case "http":
		ip, err := netip.ParseAddr(u.Hostname())
		if err != nil || !private(ip) || insecure {
			return Source{}, ErrAddress
		}
	default:
		return Source{}, ErrAddress
	}
	return Source{Address: u.Scheme + "://" + strings.ToLower(u.Host) + u.Path, Insecure: insecure}, nil
}

func private(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsPrivate() || ip.IsLoopback()
}

// Offer is one published version.
type Offer struct {
	Tag  string
	List sysupdate.PartList
}

// Client reads one source.
type Client struct {
	base   *url.URL
	client *http.Client
	stall  time.Duration
}

func Open(s Source) (*Client, error) {
	checked, err := Parse(s.Address, s.Insecure)
	if err != nil {
		return nil, err
	}
	base, err := url.Parse(checked.Address)
	if err != nil {
		return nil, ErrAddress
	}
	dialer := &net.Dialer{Timeout: headerWait}
	if base.Scheme == "http" {
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			to, err := netip.ParseAddrPort(address)
			if err != nil || !private(to.Addr()) {
				return ErrAddress
			}
			return nil
		}
	}
	return &Client{base: base, stall: stall, client: &http.Client{
		Transport: &http.Transport{
			DialContext:            dialer.DialContext,
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: checked.Insecure},
			TLSHandshakeTimeout:    headerWait,
			ResponseHeaderTimeout:  headerWait,
			MaxResponseHeaderBytes: 64 << 10,
			DisableCompression:     true,
			ForceAttemptHTTP2:      true,
			MaxIdleConns:           1,
			IdleConnTimeout:        headerWait,
		},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects || r.URL.Scheme != base.Scheme || r.URL.Host != base.Host || r.URL.User != nil {
				return ErrAnswer
			}
			return nil
		},
	}}, nil
}

// Close drops idle connections.
func (c *Client) Close() { c.client.CloseIdleConnections() }

// Latest returns the highest published version, or false if there is none.
// Drafts, previews and everything not named like a version do not count. If it
// has a small package for systems with the version have, that one is offered.
func (c *Client) Latest(ctx context.Context, have string) (Offer, bool, error) {
	data, err := c.small(ctx, "/api/v1/repos"+c.base.Path+"/releases?draft=false&pre-release=false&limit=50", maxAnswer)
	if err != nil {
		return Offer{}, false, err
	}
	var releases []struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name string `json:"name"`
		} `json:"assets"`
	}
	if json.Unmarshal(data, &releases) != nil {
		return Offer{}, false, ErrAnswer
	}
	name, base := "", ""
	for _, r := range releases {
		m := tagPattern.FindStringSubmatch(r.Tag)
		if m == nil || r.Draft || r.Prerelease || name != "" && !newer(m[1], name) {
			continue
		}
		files := map[string]bool{}
		for _, a := range r.Assets {
			files[a.Name] = true
		}
		if files[sysupdate.PartListName(m[1], "")] {
			name, base = m[1], ""
			if have != "" && files[sysupdate.PartListName(name, have)] {
				base = have
			}
		}
	}
	if name == "" {
		return Offer{}, false, nil
	}
	tag := "v" + name
	if data, err = c.small(ctx, c.asset(tag, sysupdate.PartListName(name, base)), sysupdate.MaxPartList); err != nil {
		return Offer{}, false, err
	}
	list, err := sysupdate.ParsePartList(data)
	if err != nil || list.Name != name || list.Base != base {
		return Offer{}, false, ErrAnswer
	}
	return Offer{Tag: tag, List: list}, true, nil
}

// newer compares two names that match the pattern.
func newer(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range 3 {
		var m, n int
		if i < len(x) {
			m, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			n, _ = strconv.Atoi(y[i])
		}
		if m != n {
			return m > n
		}
	}
	return false
}

// asset builds the address itself: the one in the answer is not trusted.
func (c *Client) asset(tag, name string) string {
	return c.base.Path + "/releases/download/" + tag + "/" + name
}

// Fetch writes one part. ErrDamaged asks for a new attempt with this part.
func (c *Client) Fetch(ctx context.Context, o Offer, i int, w io.Writer) error {
	if i < 0 || i >= len(o.List.Parts) {
		return ErrAnswer
	}
	part := o.List.Parts[i]
	body, err := c.get(ctx, c.asset(o.Tag, part.Name))
	if err != nil {
		return err
	}
	defer body.Close()
	sink := &writer{w: w}
	if err = part.Check(sink, body); sink.err != nil {
		return sink.err
	}
	if errors.Is(err, sysupdate.ErrPackage) {
		return ErrDamaged
	}
	if err != nil {
		return reason(err)
	}
	return nil
}

// writer keeps a local failure apart from one of the network.
type writer struct {
	w   io.Writer
	err error
}

func (w *writer) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	w.err = err
	return n, err
}

func (c *Client) small(ctx context.Context, path string, limit int64) ([]byte, error) {
	body, err := c.get(ctx, path)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, reason(err)
	}
	if int64(len(data)) > limit {
		return nil, ErrAnswer
	}
	return data, nil
}

func (c *Client) get(ctx context.Context, path string) (io.ReadCloser, error) {
	ctx, cancel := context.WithCancel(ctx)
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base.Scheme+"://"+c.base.Host+path, nil)
	if err != nil {
		cancel()
		return nil, ErrAddress
	}
	r.Header.Set("User-Agent", "ur-backupos")
	response, err := c.client.Do(r)
	if err != nil {
		cancel()
		return nil, reason(err)
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		cancel()
		return nil, fmt.Errorf("%w (%d)", ErrAnswer, response.StatusCode)
	}
	return &body{ReadCloser: response.Body, cancel: cancel, stall: c.stall, timer: time.AfterFunc(c.stall, cancel)}, nil
}

// body cancels its request when nothing arrives for a while.
type body struct {
	io.ReadCloser
	cancel context.CancelFunc
	timer  *time.Timer
	stall  time.Duration
}

func (b *body) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.timer.Reset(b.stall)
	}
	return n, err
}

func (b *body) Close() error {
	b.timer.Stop()
	defer b.cancel()
	return b.ReadCloser.Close()
}

func reason(err error) error {
	var verify *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	switch {
	case errors.Is(err, ErrAnswer):
		return ErrAnswer
	case errors.As(err, &verify), errors.As(err, &record):
		return ErrTLS
	}
	return ErrConnect
}
