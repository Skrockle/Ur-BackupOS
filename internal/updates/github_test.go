package updates

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func reply(code int, data string) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(data)), Header: make(http.Header)}
}

func TestGitHubUsesFixedRepositoryAndBoundedAsset(t *testing.T) {
	source, err := NewGitHubSource(context.Background(), "synthetic-token")
	if err != nil {
		t.Fatal(err)
	}
	source.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.github.com" || r.Header.Get("Authorization") != "Bearer synthetic-token" {
			t.Fatal("wrong credential destination")
		}
		if strings.HasSuffix(r.URL.Path, "/releases") {
			data, _ := json.Marshal([]any{map[string]any{"id": int64(2), "tag_name": "dev-1-aaaaaaaaaaaa", "prerelease": true, "draft": false, "assets": []any{map[string]any{"id": 9, "name": "timestamp.json", "size": 4}}}})
			return reply(200, string(data)), nil
		}
		if r.URL.Path != "/repos/Skrockle/Ur-BackupOS/releases/assets/9" {
			t.Fatal(r.URL.Path)
		}
		return reply(200, "data"), nil
	})
	data, err := source.DownloadFile(feedBase+"timestamp.json", 4, 0)
	if err != nil || string(data) != "data" {
		t.Fatal(err)
	}
	if _, err = source.DownloadFile("https://evil.invalid/timestamp.json", 4, time.Second); err == nil {
		t.Fatal("foreign source accepted")
	}
	if _, err = source.DownloadFile(feedBase+"timestamp.json", 3, 0); err == nil {
		t.Fatal("oversized asset accepted")
	}
}

func TestGitHubErrorsDoNotExposeSecretURLs(t *testing.T) {
	source, _ := NewGitHubSource(context.Background(), "synthetic-token")
	source.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("secret-marker-should-not-be-logged")
	})
	_, err := source.DownloadFile(feedBase+"timestamp.json", 100, 0)
	if err == nil || strings.Contains(err.Error(), "secret-marker") {
		t.Fatal("unsanitized transport error", err)
	}
}

func TestGitHubRedirectStripsCredentialsAndRejectsForeignHosts(t *testing.T) {
	for _, host := range []string{"release-assets.githubusercontent.com", "evil.invalid"} {
		t.Run(host, func(t *testing.T) {
			source, _ := NewGitHubSource(context.Background(), "synthetic-token")
			reached := false
			source.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "api.github.com" {
					res := reply(302, "")
					res.Header.Set("Location", "https://"+host+"/asset?secret-marker=temporary")
					return res, nil
				}
				reached = true
				if r.Header.Get("Authorization") != "" {
					t.Fatal("credential forwarded")
				}
				return reply(200, "ok"), nil
			})
			_, err := source.get(repositoryAPI+"/releases/assets/1", "application/octet-stream", 100)
			if host == "evil.invalid" {
				if err == nil || reached {
					t.Fatal("foreign redirect followed")
				}
				if strings.Contains(err.Error(), "secret-marker") {
					t.Fatal("signed URL leaked")
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGitHubSelectsHighestSequenceNotPublicationOrder(t *testing.T) {
	source, _ := NewGitHubSource(context.Background(), "synthetic-token")
	source.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/releases") {
			release := func(id, seq, asset int64, draft bool) any {
				return map[string]any{"id": id, "tag_name": fmt.Sprintf("dev-%d-aaaaaaaaaaaa", seq), "prerelease": true, "draft": draft, "assets": []any{map[string]any{"id": asset, "name": "timestamp.json", "size": 2}}}
			}
			data, _ := json.Marshal([]any{release(100, 1, 10, false), release(99, 2, 20, false), release(101, 3, 30, true)})
			return reply(200, string(data)), nil
		}
		if !strings.HasSuffix(r.URL.Path, "/20") {
			t.Fatal("out of order or draft release selected", r.URL.Path)
		}
		return reply(200, "ok"), nil
	})
	if _, err := source.DownloadFile(feedBase+"timestamp.json", 2, 0); err != nil {
		t.Fatal(err)
	}
}
