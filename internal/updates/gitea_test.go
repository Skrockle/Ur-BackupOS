package updates

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"testing"
	"time"
)

func TestGiteaSourceUsesFixedReleaseAndRejectsForeignRedirect(t *testing.T) {
	s, err := NewGiteaSource(context.Background(), "synthetic-token")
	if err != nil {
		t.Fatal(err)
	}
	s.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "git.gozdzik.online" || r.Header.Get("Authorization") != "Bearer synthetic-token" {
			t.Fatal("unexpected credential destination")
		}
		if strings.HasSuffix(r.URL.Path, "/releases") {
			data, _ := json.Marshal([]any{map[string]any{"id": 1, "tag_name": "dev-18-aaaaaaaaaaaa", "draft": false, "prerelease": true, "assets": []any{map[string]any{"id": 1, "name": "timestamp.json", "size": 4}}}})
			return reply(200, string(data)), nil
		}
		if r.URL.Path != "/Justus/Ur-BackupOS/releases/download/dev-18-aaaaaaaaaaaa/timestamp.json" {
			t.Fatal(r.URL.Path)
		}
		return reply(200, "data"), nil
	})
	data, err := s.DownloadFile(feedBase+"timestamp.json", 4, 0)
	if err != nil || string(data) != "data" {
		t.Fatalf("download: %q %v", data, err)
	}
	if _, err := s.DownloadFile(feedBase+"timestamp.json", 3, 0); err == nil {
		t.Fatal("oversized asset accepted")
	}
	foreign, _ := url.Parse("https://evil.invalid/asset")
	redirect := &http.Request{URL: foreign}
	if err := s.client.CheckRedirect(redirect, []*http.Request{{}}); err == nil {
		t.Fatal("foreign redirect accepted")
	}
}

func TestGiteaSourceFeedsTUFAndRejectsWrongVersion(t *testing.T) {
	now := time.Now().UTC()
	trust, err := Initialize(now)
	if err != nil {
		t.Fatal(err)
	}
	feed, err := BuildFeed(trust.Root, trust.OnlineKeys, 18, strings.Repeat("a", 40), fixtureFiles(), now)
	if err != nil {
		t.Fatal(err)
	}
	for _, sequence := range []int{18, 19} {
		t.Run(fmt.Sprint(sequence), func(t *testing.T) {
			s, err := NewGiteaSource(context.Background(), "synthetic-token")
			if err != nil {
				t.Fatal(err)
			}
			s.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/releases") {
					assets := make([]any, 0, len(feed))
					for name, data := range feed {
						assets = append(assets, map[string]any{"id": len(assets) + 1, "name": name, "size": len(data)})
					}
					data, _ := json.Marshal([]any{map[string]any{"id": 1, "tag_name": fmt.Sprintf("dev-%d-aaaaaaaaaaaa", sequence), "draft": false, "prerelease": true, "assets": assets}})
					return reply(200, string(data)), nil
				}
				return reply(200, string(feed[path.Base(r.URL.Path)])), nil
			})
			result, err := Prepare(privateTemp(t), trust.Root, "linux-amd64", s)
			if sequence == 18 && (err != nil || result.Identity.Version != 18) {
				t.Fatalf("valid feed: %v", err)
			}
			if sequence == 19 && err == nil {
				t.Fatal("tag and signed metadata mismatch accepted")
			}
		})
	}
}

func TestGiteaSelectsHighestPublishedSequence(t *testing.T) {
	s, err := NewGiteaSource(context.Background(), "synthetic-token")
	if err != nil {
		t.Fatal(err)
	}
	s.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/releases") {
			makeRelease := func(seq int, draft bool) any {
				return map[string]any{"id": seq, "tag_name": fmt.Sprintf("dev-%d-aaaaaaaaaaaa", seq), "draft": draft, "prerelease": true, "assets": []any{map[string]any{"id": seq, "name": "timestamp.json", "size": 2}}}
			}
			data, _ := json.Marshal([]any{makeRelease(18, false), makeRelease(20, true), makeRelease(19, false)})
			return reply(200, string(data)), nil
		}
		if r.URL.Path != "/Justus/Ur-BackupOS/releases/download/dev-19-aaaaaaaaaaaa/timestamp.json" {
			t.Fatal("wrong release", r.URL.Path)
		}
		return reply(200, "ok"), nil
	})
	if _, err := s.DownloadFile(feedBase+"timestamp.json", 2, 0); err != nil {
		t.Fatal(err)
	}
}

func TestGiteaRejectsAmbiguousAssetsAndInvalidCredentials(t *testing.T) {
	for _, token := range []string{"", "bad\ntoken"} {
		if _, err := NewGiteaSource(context.Background(), token); err == nil {
			t.Fatal("invalid token accepted")
		}
	}
	s, err := NewGiteaSource(context.Background(), "synthetic-token")
	if err != nil {
		t.Fatal(err)
	}
	s.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return reply(200, `[{"id":1,"tag_name":"dev-18-aaaaaaaaaaaa","draft":false,"prerelease":true,"assets":[{"id":1,"name":"timestamp.json","size":1},{"id":2,"name":"timestamp.json","size":1}]}]`), nil
	})
	if _, err := s.DownloadFile(feedBase+"timestamp.json", 2, 0); err == nil {
		t.Fatal("ambiguous assets accepted")
	}
}
