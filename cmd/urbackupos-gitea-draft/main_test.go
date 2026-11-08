package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func TestVerifyChecksumsRequiresEveryArtifact(t *testing.T) {
	data := []byte("payload")
	sum := sha256.Sum256(data)
	files := map[string][]byte{"file": data, "SHA256SUMS": []byte(fmt.Sprintf("%x  file\n", sum))}
	if err := verifyChecksums(files); err != nil {
		t.Fatal(err)
	}
	files["other"] = []byte("unlisted")
	if verifyChecksums(files) == nil {
		t.Fatal("accepted unlisted artifact")
	}
	delete(files, "other")
	files["file"] = []byte("changed")
	if verifyChecksums(files) == nil {
		t.Fatal("accepted changed artifact")
	}
}

func TestDraftCreatesTagThenDraftAndUploads(t *testing.T) {
	var paths []string
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "git.gozdzik.online" || r.Header.Get("Authorization") != "Bearer synthetic-token" {
			t.Fatal("credential destination")
		}
		paths = append(paths, r.URL.Path)
		if len(paths) == 2 {
			var body struct {
				Draft      bool   `json:"draft"`
				Prerelease bool   `json:"prerelease"`
				Target     string `json:"target_commitish"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || !body.Draft || !body.Prerelease || body.Target != strings.Repeat("a", 40) {
				t.Fatal("incorrect draft request")
			}
		}
		if len(paths) == 3 {
			data, _ := io.ReadAll(r.Body)
			if r.URL.Query().Get("name") != "SHA256SUMS" || string(data) != "test" || r.Header.Get("Content-Type") != "application/octet-stream" {
				t.Fatal("incorrect attachment")
			}
		}
		switch len(paths) {
		case 1:
			return response(201, `{}`), nil
		case 2:
			return response(201, `{"id":7,"draft":true,"tag_name":"v0.1.0-dev.1"}`), nil
		default:
			return response(201, `{}`), nil
		}
	})}
	err := createDraft(context.Background(), client, "synthetic-token", "v0.1.0-dev.1", strings.Repeat("a", 40), map[string][]byte{"SHA256SUMS": []byte("test")})
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 3 || !strings.HasSuffix(paths[0], "/tags") || !strings.HasSuffix(paths[1], "/releases") || !strings.HasSuffix(paths[2], "/releases/7/assets") {
		t.Fatal(paths)
	}
}

func TestDraftRejectsInvalidInputBeforeAnyRequest(t *testing.T) {
	count := 0
	client := &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) { count++; return response(200, `{}`), nil })}
	for _, version := range []string{"v1.0.0", "v0.1.0/other", ""} {
		if createDraft(context.Background(), client, "synthetic-token", version, strings.Repeat("a", 40), map[string][]byte{"SHA256SUMS": []byte("test")}) == nil {
			t.Fatalf("accepted %q", version)
		}
	}
	if count != 0 {
		t.Fatal("invalid request reached server")
	}
}

func TestDraftDoesNotReuseExistingTag(t *testing.T) {
	count := 0
	client := &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) { count++; return response(409, `{}`), nil })}
	if err := createDraft(context.Background(), client, "synthetic-token", "v0.1.0-dev.1", strings.Repeat("a", 40), map[string][]byte{"SHA256SUMS": []byte("test")}); err == nil || count != 1 {
		t.Fatal("existing tag was reused")
	}
}

func TestDraftStopsOnUploadFailure(t *testing.T) {
	var count int
	client := &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
		count++
		switch count {
		case 1:
			return response(201, `{}`), nil
		case 2:
			return response(201, `{"id":7,"draft":true,"tag_name":"v0.1.0-dev.1"}`), nil
		default:
			return response(500, `sensitive server detail`), nil
		}
	})}
	err := createDraft(context.Background(), client, "synthetic-token", "v0.1.0-dev.1", strings.Repeat("a", 40), map[string][]byte{"one": []byte("1"), "two": []byte("2")})
	if err == nil || count != 3 || strings.Contains(err.Error(), "sensitive") {
		t.Fatal("upload failure did not stop safely", err, count)
	}
}
