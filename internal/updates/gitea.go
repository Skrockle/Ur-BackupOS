package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/theupdateframework/go-tuf/v2/metadata"
)

const giteaRepositoryAPI = "https://git.gozdzik.online/api/v1/repos/Justus/Ur-BackupOS"

type giteaAsset struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}
type giteaRelease struct {
	ID         int64        `json:"id"`
	Tag        string       `json:"tag_name"`
	Draft      bool         `json:"draft"`
	Prerelease bool         `json:"prerelease"`
	Assets     []giteaAsset `json:"assets"`
}

// GiteaSource is per-update, not shared between concurrent jobs. It freezes the
// asset inventory for one release before TUF requests any metadata or programs.
type GiteaSource struct {
	ctx      context.Context
	token    string
	client   *http.Client
	assets   map[string]giteaAsset
	sequence int64
	tag      string
}

func (g *GiteaSource) expectedVersion() int64 { return g.sequence }

func NewGiteaSource(ctx context.Context, token string) (*GiteaSource, error) {
	if ctx == nil || len(token) == 0 || len(token) > 512 {
		return nil, errors.New("private development feed requires a bounded Gitea read token")
	}
	for _, ch := range token {
		if ch < 33 || ch > 126 {
			return nil, errors.New("invalid Gitea credential")
		}
	}
	source := &GiteaSource{ctx: ctx, token: token}
	source.client = &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || req.URL.Scheme != "https" || req.URL.User != nil {
			return errors.New("update redirect rejected")
		}
		if req.URL.Host != "git.gozdzik.online" {
			return errors.New("update redirect destination rejected")
		}
		return nil
	}}
	return source, nil
}

func (g *GiteaSource) DownloadFile(raw string, max int64, _ time.Duration) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "updates.invalid" || u.RawQuery != "" || u.Fragment != "" || strings.Count(u.Path, "/") != 1 || max < 1 || max > MaxBinaryBytes {
		return nil, errors.New("invalid Gitea feed request")
	}
	name := strings.TrimPrefix(u.Path, "/")
	if !assetNamePattern.MatchString(name) {
		return nil, errors.New("invalid update asset name")
	}
	if g.assets == nil {
		if err = g.loadRelease(); err != nil {
			return nil, err
		}
	}
	asset, ok := g.assets[name]
	if !ok {
		return nil, &metadata.ErrDownloadHTTP{StatusCode: 404, URL: raw}
	}
	if asset.Size < 1 || asset.Size > max {
		return nil, errors.New("Gitea asset exceeds download policy")
	}
	return g.get(fmt.Sprintf("https://git.gozdzik.online/Justus/Ur-BackupOS/releases/download/%s/%s", g.tag, name), "application/octet-stream", max)
}

func (g *GiteaSource) loadRelease() error {
	data, err := g.get(giteaRepositoryAPI+"/releases?limit=20", "application/json", 1<<20)
	if err != nil {
		return err
	}
	var releases []giteaRelease
	if json.Unmarshal(data, &releases) != nil || len(releases) > 20 {
		return errors.New("invalid bounded release inventory")
	}
	var selected *giteaRelease
	var highest int64
	for index := range releases {
		r := &releases[index]
		if !r.Draft && r.Prerelease && developmentTag.MatchString(r.Tag) && r.ID > 0 {
			sequence, err := strconv.ParseInt(strings.Split(r.Tag, "-")[1], 10, 64)
			if err != nil {
				return errors.New("invalid development release sequence")
			}
			if sequence == highest {
				return errors.New("ambiguous development release sequence")
			}
			if sequence > highest {
				selected = r
				highest = sequence
			}
		}
	}
	if selected == nil {
		return errors.New("no published development update feed")
	}
	if len(selected.Assets) < 1 || len(selected.Assets) > 32 {
		return errors.New("invalid release asset count")
	}
	assets := map[string]giteaAsset{}
	for _, asset := range selected.Assets {
		if asset.ID < 1 || !assetNamePattern.MatchString(asset.Name) || asset.Size < 1 || asset.Size > MaxBinaryBytes {
			return errors.New("invalid release asset inventory")
		}
		if _, exists := assets[asset.Name]; exists {
			return errors.New("ambiguous release asset name")
		}
		assets[asset.Name] = asset
	}
	g.assets = assets
	g.sequence = highest
	g.tag = selected.Tag
	return nil
}

func (g *GiteaSource) get(raw, accept string, max int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(g.ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, errors.New("create Gitea update request")
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "urbackupos-development-updater")
	response, err := g.client.Do(req)
	if err != nil {
		return nil, errors.New("Gitea update request failed")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New("Gitea update response denied or unavailable")
	}
	if response.ContentLength > max {
		return nil, errors.New("Gitea update response exceeds size limit")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, max+1))
	if err != nil || int64(len(data)) > max {
		return nil, errors.New("read bounded Gitea update response")
	}
	return data, nil
}
