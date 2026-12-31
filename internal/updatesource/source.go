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
// Drafts and everything not named like a version do not count. Development
// builds count for that channel only; they are published as previews. If the
// version has a small package for systems with the version have, that is offered.
func (c *Client) Latest(ctx context.Context, have, channel string) (Offer, bool, error) {
	releases, err := c.releases(ctx, false)
	if err == nil && channel == sysupdate.Dev {
		var builds []release
		builds, err = c.releases(ctx, true)
		releases = append(releases, builds...)
	}
	if err != nil {
		return Offer{}, false, err
	}
	name, base := "", ""
	for _, r := range releases {
		found := named(r.Tag)
		dev := sysupdate.ChannelOf(found) == sysupdate.Dev
		if found == "" || r.Draft || r.Prerelease != dev || dev && channel != sysupdate.Dev || name != "" && !Newer(found, name) {
			continue
		}
		files := map[string]bool{}
		for _, a := range r.Assets {
			files[a.Name] = true
		}
		// The complete package of a build may still be on its way.
		small := have != "" && files[sysupdate.PartListName(found, have)]
		if small {
			name, base = found, have
		} else if files[sysupdate.PartListName(found, "")] {
			name, base = found, ""
		}
	}
	if name == "" {
		return Offer{}, false, nil
	}
	tag := sysupdate.Tag(name)
	data, err := c.small(ctx, c.asset(tag, sysupdate.PartListName(name, base)), sysupdate.MaxPartList)
	if err != nil {
		return Offer{}, false, err
	}
	list, err := sysupdate.ParsePartList(data)
	if err != nil || list.Name != name || list.Base != base {
		return Offer{}, false, ErrAnswer
	}
	return Offer{Tag: tag, List: list}, true, nil
}

// Newest names the highest published version, whatever packages it has.
func (c *Client) Newest(ctx context.Context) (name string, err error) {
	for _, previews := range []bool{false, true} {
		list, err := c.releases(ctx, previews)
		if err != nil {
			return "", err
		}
		for _, r := range list {
			if found := named(r.Tag); found != "" && !r.Draft && r.Prerelease == (sysupdate.ChannelOf(found) == sysupdate.Dev) && (name == "" || Newer(found, name)) {
				name = found
			}
		}
	}
	return name, nil
}

type release struct {
	Tag        string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name string `json:"name"`
	} `json:"assets"`
}

func (c *Client) releases(ctx context.Context, previews bool) (list []release, err error) {
	data, err := c.small(ctx, fmt.Sprintf("/api/v1/repos%s/releases?draft=false&pre-release=%t&limit=50", c.base.Path, previews), maxAnswer)
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(data, &list) != nil {
		return nil, ErrAnswer
	}
	return list, nil
}

// named is the version that a tag stands for, or empty.
func named(tag string) string {
	for _, start := range []string{"v", "appliance-"} {
		if name, ok := strings.CutPrefix(tag, start); ok && sysupdate.ValidName(name) && sysupdate.Tag(name) == tag {
			return name
		}
	}
	return ""
}

// Newer compares two valid names. A stable version comes after its builds.
func Newer(a, b string) bool {
	a, buildA, devA := strings.Cut(a, "-dev.")
	b, buildB, devB := strings.Cut(b, "-dev.")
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
	if devA && devB {
		m, _ := strconv.Atoi(buildA)
		n, _ := strconv.Atoi(buildB)
		return m > n
	}
	return devB && !devA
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
