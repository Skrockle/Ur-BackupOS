package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/theupdateframework/go-tuf/v2/metadata"
)

const repositoryAPI = "https://api.github.com/repos/Skrockle/Ur-BackupOS"

var developmentTag = regexp.MustCompile(`^dev-[1-9][0-9]{0,9}-[0-9a-f]{12}$`)
var assetNamePattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,128}$`)

type githubAsset struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}
type githubRelease struct {
	ID         int64         `json:"id"`
	Tag        string        `json:"tag_name"`
	Draft      bool          `json:"draft"`
	Prerelease bool          `json:"prerelease"`
	Assets     []githubAsset `json:"assets"`
}

// GitHubSource is per-update, not shared between concurrent jobs. It freezes the
// asset inventory for one release before TUF requests any metadata or programs.
type GitHubSource struct {
	ctx      context.Context
	token    string
	client   *http.Client
	assets   map[string]githubAsset
	sequence int64
}

func (g *GitHubSource) expectedVersion() int64 { return g.sequence }

func NewGitHubSource(ctx context.Context, token string) (*GitHubSource, error) {
	if ctx == nil || len(token) == 0 || len(token) > 512 {
		return nil, errors.New("private development feed requires a bounded GitHub read token")
	}
	for _, ch := range token {
		if ch < 33 || ch > 126 {
			return nil, errors.New("invalid GitHub credential")
		}
	}
	source := &GitHubSource{ctx: ctx, token: token}
	source.client = &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || req.URL.Scheme != "https" || req.URL.User != nil {
			return errors.New("update redirect rejected")
		}
		switch req.URL.Host {
		case "api.github.com":
		case "release-assets.githubusercontent.com", "objects.githubusercontent.com", "github.com":
			req.Header.Del("Authorization")
		default:
			return errors.New("update redirect destination rejected")
		}
		return nil
	}}
	return source, nil
}

func (g *GitHubSource) DownloadFile(raw string, max int64, _ time.Duration) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "updates.invalid" || u.RawQuery != "" || u.Fragment != "" || strings.Count(u.Path, "/") != 1 || max < 1 || max > MaxBinaryBytes {
		return nil, errors.New("invalid GitHub feed request")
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
		return nil, errors.New("GitHub asset exceeds download policy")
	}
	return g.get(fmt.Sprintf("%s/releases/assets/%d", repositoryAPI, asset.ID), "application/octet-stream", max)
}

func (g *GitHubSource) loadRelease() error {
	data, err := g.get(repositoryAPI+"/releases?per_page=20", "application/vnd.github+json", 1<<20)
	if err != nil {
		return err
	}
	var releases []githubRelease
	if json.Unmarshal(data, &releases) != nil || len(releases) > 20 {
		return errors.New("invalid bounded release inventory")
	}
	var selected *githubRelease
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
	assets := map[string]githubAsset{}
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
	return nil
}

func (g *GitHubSource) get(raw, accept string, max int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(g.ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, errors.New("create GitHub update request")
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2026-03-10")
	req.Header.Set("User-Agent", "urbackupos-development-updater")
	response, err := g.client.Do(req)
	if err != nil {
		return nil, errors.New("GitHub update request failed")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New("GitHub update response denied or unavailable")
	}
	if response.ContentLength > max {
		return nil, errors.New("GitHub update response exceeds size limit")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, max+1))
	if err != nil || int64(len(data)) > max {
		return nil, errors.New("read bounded GitHub update response")
	}
	return data, nil
}
