//go:build linux && amd64

package sourceexec

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/repochannel"
)

type channelObject struct {
	path, digest string
	maximum      int64
}

// channelMatches reads pinned objects through the same channel the engine
// will use. A native object name is the SHA-256 of its content.
func channelMatches(f inherited, objects ...channelObject) bool {
	path := fmt.Sprintf("/proc/self/fd/%d/%s", f.at(7).Fd(), repochannel.Name)
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSocket == 0 || !privatefs.PrivateOwned(info) {
		return false
	}
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, DisableCompression: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return ErrPlan }}
	for _, object := range objects {
		response, err := client.Get("http://native.invalid/" + object.path)
		if err != nil {
			return false
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, object.maximum+1))
		response.Body.Close()
		sum := sha256.Sum256(data)
		if err != nil || response.StatusCode != http.StatusOK || int64(len(data)) > object.maximum || hex.EncodeToString(sum[:]) != object.digest {
			return false
		}
	}
	return true
}

// repositoryMatches binds a channel to the configured repository before any
// source content is read. A local repository keeps its existing owner checks.
func repositoryMatches(p Plan, f inherited) bool {
	return p.ChannelConfigSHA256 == "" || channelMatches(f, channelObject{"config", p.ChannelConfigSHA256, 64 << 10})
}
