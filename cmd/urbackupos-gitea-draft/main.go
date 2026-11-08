// urbackupos-gitea-draft creates an immutable development draft, never a published release.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"ur-backupos/internal/updates"
)

const api = "https://git.gozdzik.online/api/v1/repos/Justus/Ur-BackupOS"

var versionPattern = regexp.MustCompile(`^v0\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)
var commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
var namePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "gitea draft:", err)
		os.Exit(1)
	}
}

func run() error {
	version := flag.String("version", "", "development tag")
	commit := flag.String("commit", "", "tested full commit")
	dir := flag.String("dist", "", "verified artifacts directory")
	flag.Parse()
	if flag.NArg() != 0 || *dir == "" {
		return errors.New("invalid arguments")
	}
	entries, err := os.ReadDir(*dir)
	expected := map[string]bool{"SHA256SUMS": true, "BUILDINFO.txt": true}
	for _, platform := range updates.Platforms() {
		for _, component := range updates.Components() {
			name, err := updates.TargetName(component, platform)
			if err != nil {
				return errors.New("invalid expected artifact")
			}
			expected[name] = true
		}
	}
	if err != nil || len(entries) != len(expected) {
		return errors.New("invalid artifact inventory")
	}
	files := make(map[string][]byte, len(entries))
	var total int64
	for _, entry := range entries {
		if !namePattern.MatchString(entry.Name()) || !expected[entry.Name()] {
			return errors.New("invalid artifact name")
		}
		data, err := updates.ReadLocal(filepath.Join(*dir, entry.Name()), updates.MaxBinaryBytes, false)
		if err != nil || len(data) == 0 {
			return errors.New("invalid artifact")
		}
		total += int64(len(data))
		if total > 512<<20 {
			return errors.New("artifacts exceed limit")
		}
		files[entry.Name()] = data
	}
	if _, ok := files["SHA256SUMS"]; !ok {
		return errors.New("checksum file missing")
	}
	if err := verifyChecksums(files); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	client := &http.Client{Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect rejected") }}
	return createDraft(ctx, client, os.Getenv("GITEA_RELEASE_TOKEN"), *version, *commit, files)
}

func verifyChecksums(files map[string][]byte) error {
	contents, ok := files["SHA256SUMS"]
	if !ok || len(contents) > 16<<10 {
		return errors.New("invalid checksums")
	}
	seen := make(map[string]bool)
	for _, line := range strings.Split(strings.TrimSuffix(string(contents), "\n"), "\n") {
		parts := strings.SplitN(line, "  ", 2)
		if len(parts) != 2 || !namePattern.MatchString(parts[1]) || parts[1] == "SHA256SUMS" || seen[parts[1]] {
			return errors.New("invalid checksum entry")
		}
		data, found := files[parts[1]]
		if !found {
			return errors.New("checksum references unknown artifact")
		}
		sum := sha256.Sum256(data)
		if fmt.Sprintf("%x", sum) != parts[0] {
			return errors.New("artifact checksum mismatch")
		}
		seen[parts[1]] = true
	}
	if len(seen) != len(files)-1 {
		return errors.New("artifact checksum missing")
	}
	return nil
}

func createDraft(ctx context.Context, client *http.Client, token, version, commit string, files map[string][]byte) error {
	if ctx == nil || client == nil || len(token) == 0 || len(token) > 512 || !versionPattern.MatchString(version) || !commitPattern.MatchString(commit) || len(files) == 0 || len(files) > 32 {
		return errors.New("invalid draft parameters")
	}
	for _, c := range token {
		if c < 33 || c > 126 {
			return errors.New("invalid token")
		}
	}
	for name, data := range files {
		if !namePattern.MatchString(name) || len(data) == 0 || int64(len(data)) > updates.MaxBinaryBytes {
			return errors.New("invalid artifact inventory")
		}
	}
	request := func(path, contentType string, body []byte) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, api+path, bytes.NewReader(body))
		if err != nil {
			return nil, errors.New("invalid request")
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", contentType)
		resp, err := client.Do(req)
		if err != nil {
			return nil, errors.New("Gitea request failed")
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, errors.New("Gitea request rejected")
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10+1))
		if err != nil || len(data) > 64<<10 {
			return nil, errors.New("invalid Gitea response")
		}
		return data, nil
	}
	tag, _ := json.Marshal(map[string]string{"tag_name": version, "target": commit})
	if _, err := request("/tags", "application/json", tag); err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]any{"tag_name": version, "target_commitish": commit, "name": version + " – development", "draft": true, "prerelease": true, "body": "Development artifacts only; no product or backup/restore qualification."})
	data, err := request("/releases", "application/json", body)
	if err != nil {
		return err
	}
	var release struct {
		ID    int64  `json:"id"`
		Tag   string `json:"tag_name"`
		Draft bool   `json:"draft"`
	}
	if json.Unmarshal(data, &release) != nil || release.ID < 1 || !release.Draft || release.Tag != version {
		return errors.New("invalid draft response")
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if _, err := request(fmt.Sprintf("/releases/%d/assets?name=%s", release.ID, url.QueryEscape(name)), "application/octet-stream", files[name]); err != nil {
			return err
		}
	}
	return nil
}
