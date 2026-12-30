// urbackupos-publish puts a signed update package on the release page of the
// repository. It runs in the release workflow, after signing and in another
// job: it never sees a signing key.
//
// The parts arrive in a draft first. The draft is published only after every
// file was read back and is the one that was sent.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"ur-backupos/internal/sysupdate"
	"ur-backupos/internal/updatesource"
)

const usage = `usage: urbackupos-publish --api URL --repo OWNER/NAME --commit SHA --name VERSION [--parts DIR [--add]]
       urbackupos-publish --source ADDRESS --latest FILE [--dev --cache DIR]
       urbackupos-publish --api URL --repo OWNER/NAME --next-build VERSION
       urbackupos-publish --api URL --repo OWNER/NAME --prune-dev KEEP
The token comes from UBOS_PUBLISH_TOKEN. Without --parts it only checks that the
version is not published yet. --latest fetches the newest published package from
the release page like an appliance, without a token; without one it writes nothing.
With --dev that may be a development build, which is taken from DIR if it lies
there. --next-build prints the number of the next build before VERSION. --add
brings further packages to a development build that is published already. --prune-dev removes all development
builds but the newest KEEP, with their tags, and touches nothing else.`

var (
	errPublished = errors.New("this version is already published or being prepared")
	repoPattern  = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)
	shaPattern   = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func main() {
	if err := run(context.Background(), os.Args[1:], os.Getenv("UBOS_PUBLISH_TOKEN"), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "publish:", err)
		os.Exit(1)
	}
}

// fetchLatest gives the newest published package to the build of a small one.
// Its signature is checked there.
func fetchLatest(ctx context.Context, address, path, channel string, out io.Writer) error {
	source, err := updatesource.Parse(address, false)
	if err != nil {
		return err
	}
	client, err := updatesource.Open(source)
	if err != nil {
		return err
	}
	defer client.Close()
	offer, found, err := client.Latest(ctx, "", channel)
	if err != nil {
		return err
	}
	if !found {
		_, err = fmt.Fprintln(out, "Nothing is published yet.")
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	for i := range offer.List.Parts {
		if err = client.Fetch(ctx, offer, i, f); err != nil {
			break
		}
	}
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(path)
		return err
	}
	_, err = fmt.Fprintln(out, "Fetched", offer.Tag)
	return err
}

type publisher struct {
	base, token, commit, tag, name string
	client                         *http.Client
	pause                          time.Duration
}

type release struct {
	ID         int64  `json:"id"`
	Tag        string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

type asset struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
	URL  string `json:"browser_download_url"`
}

var retryPause = 5 * time.Second

func run(ctx context.Context, args []string, token string, out io.Writer) error {
	flags := flag.NewFlagSet("publish", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	api, repo := flags.String("api", "", ""), flags.String("repo", "", "")
	add, next, cache := flags.Bool("add", false, ""), flags.String("next-build", "", ""), flags.String("cache", "", "")
	source, latest := flags.String("source", "", ""), flags.String("latest", "", "")
	commit, name, parts := flags.String("commit", "", ""), flags.String("name", "", ""), flags.String("parts", "", "")
	dev, keep := flags.Bool("dev", false, ""), flags.Int("prune-dev", 0, "")
	err := flags.Parse(args)
	if err == nil && flags.NArg() == 0 && *source != "" && *latest != "" && (flags.NFlag() == 2 || flags.NFlag() == 4 && *dev && *cache != "") {
		if *dev {
			return fetchBase(ctx, *source, *latest, *cache, out)
		}
		return fetchLatest(ctx, *source, *latest, sysupdate.Stable, out)
	}
	prune := *keep > 0 && flags.NFlag() == 3 || *keep == 0 && *next != "" && flags.NFlag() == 3
	if err != nil || flags.NArg() != 0 || !repoPattern.MatchString(*repo) || !prune && (*keep != 0 || *next != "" || *dev || *cache != "" || *add && *parts == "" || !shaPattern.MatchString(*commit) || !sysupdate.ValidName(*name)) || token == "" {
		return errors.New(usage)
	}
	base, err := url.Parse(*api)
	if err != nil || base.Host == "" || base.User != nil || base.RawQuery != "" || base.Scheme != "https" && base.Hostname() != "127.0.0.1" {
		return errors.New("the API address must be https")
	}
	p := &publisher{base: strings.TrimSuffix(base.String(), "/") + "/repos/" + *repo, token: token, commit: *commit, tag: sysupdate.Tag(*name), name: *name, pause: retryPause}
	// The token must not follow a redirect to another host.
	p.client = &http.Client{Timeout: 30 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Host != base.Host || r.URL.Scheme != base.Scheme || len(via) > 5 {
			return errors.New("redirect to another host")
		}
		return nil
	}}
	if *next != "" {
		return p.nextBuild(ctx, *next, out)
	}
	if prune {
		return p.prune(ctx, *keep, out)
	}
	if *add {
		return p.add(ctx, *parts, out)
	}
	if err = p.free(ctx); err != nil {
		return err
	}
	if *parts == "" {
		_, err = fmt.Fprintln(out, p.tag, "is free.")
		return err
	}
	files, err := allFiles(*parts, *name)
	if err != nil {
		return err
	}
	if err = p.publish(ctx, *parts, files, out); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, "Published", p.tag)
	return err
}

// free refuses a version that exists, also as a draft of an earlier attempt.
// A tag is fine if it names exactly this commit: it may have started the run.
func (p *publisher) free(ctx context.Context) error {
	list, err := p.all(ctx)
	if err != nil {
		return err
	}
	for _, r := range list {
		if r.Tag != p.tag {
			continue
		}
		// What a failed build left behind stands in nobody's way.
		if !r.Draft || !r.Prerelease || buildName(r.Tag) == "" {
			return errPublished
		}
		if _, err = p.call(ctx, "DELETE", fmt.Sprintf("/releases/%d", r.ID), nil, nil); err != nil {
			return err
		}
	}
	return p.tagIsOurs(ctx, true)
}

func (p *publisher) all(ctx context.Context) (out []release, err error) {
	for page := 1; page <= 200; page++ {
		var list []release
		if _, err = p.call(ctx, "GET", fmt.Sprintf("/releases?limit=50&page=%d", page), nil, &list); err != nil {
			return nil, err
		}
		if len(list) == 0 {
			return out, nil
		}
		out = append(out, list...)
	}
	return nil, errors.New("too many releases")
}

func (p *publisher) tagIsOurs(ctx context.Context, missing bool) error {
	var tag struct {
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	status, err := p.call(ctx, "GET", "/tags/"+p.tag, nil, &tag)
	if status == http.StatusNotFound && missing {
		return nil
	}
	if err != nil {
		return err
	}
	if tag.Commit.SHA != p.commit {
		return errors.New("the tag " + p.tag + " names another commit")
	}
	return nil
}

// allFiles returns the complete package and the small ones beside it. A
// development build may come with its small one first.
func allFiles(dir, name string) (map[string]string, error) {
	files, err := partFiles(dir, name, "")
	if errors.Is(err, os.ErrNotExist) && sysupdate.ChannelOf(name) == sysupdate.Dev {
		files, err = map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	head, tail, _ := strings.Cut(sysupdate.PartListName(name, "?"), "?")
	small, err := filepath.Glob(filepath.Join(dir, head+"*"+tail))
	if err != nil {
		return nil, err
	}
	for _, path := range small {
		more, err := partFiles(dir, name, strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), head), tail))
		if err != nil {
			return nil, err
		}
		maps.Copy(files, more)
	}
	if len(files) == 0 {
		return nil, errors.New("there is no package")
	}
	return files, nil
}

// partFiles returns one list and every part it names, checked once more.
func partFiles(dir, name, base string) (map[string]string, error) {
	listName := sysupdate.PartListName(name, base)
	data, err := os.ReadFile(filepath.Join(dir, listName))
	if err != nil {
		return nil, err
	}
	list, err := sysupdate.ParsePartList(data)
	if err != nil || list.Name != name || list.Base != base {
		return nil, errors.New("the list of parts is invalid")
	}
	sum := sha256.Sum256(data)
	files := map[string]string{listName: hex.EncodeToString(sum[:])}
	for _, part := range list.Parts {
		f, err := os.Open(filepath.Join(dir, part.Name))
		if err != nil {
			return nil, err
		}
		err = errors.Join(part.Check(io.Discard, f), f.Close())
		if err != nil {
			return nil, fmt.Errorf("%s: %w", part.Name, err)
		}
		files[part.Name] = part.SHA256
	}
	return files, nil
}

func (p *publisher) publish(ctx context.Context, dir string, files map[string]string, out io.Writer) error {
	body, _ := json.Marshal(map[string]any{"tag_name": p.tag, "target_commitish": p.commit, "name": "Ur-BackupOS " + p.name, "draft": true, "prerelease": sysupdate.ChannelOf(p.name) == sysupdate.Dev})
	var r release
	if _, err := p.call(ctx, "POST", "/releases", body, &r); err != nil {
		return err
	}
	if r.ID < 1 || !r.Draft {
		return errors.New("the server did not create a draft")
	}
	// A failure leaves the draft for a look; nothing is deleted here.
	for _, name := range sortedNames(files) {
		if err := p.upload(ctx, r.ID, dir, name, files[name]); err != nil {
			return fmt.Errorf("draft %d, %s: %w", r.ID, name, err)
		}
		fmt.Fprintln(out, "Sent and read back", name)
	}
	var assets []asset
	if _, err := p.call(ctx, "GET", fmt.Sprintf("/releases/%d/assets", r.ID), nil, &assets); err != nil {
		return err
	}
	if len(assets) != len(files) {
		return fmt.Errorf("draft %d holds %d files instead of %d", r.ID, len(assets), len(files))
	}
	for _, a := range assets {
		if files[a.Name] == "" {
			return fmt.Errorf("draft %d holds a foreign file", r.ID)
		}
	}
	if _, err := p.call(ctx, "PATCH", fmt.Sprintf("/releases/%d", r.ID), []byte(`{"draft":false}`), &r); err != nil {
		return err
	}
	return p.tagIsOurs(ctx, false)
}

func sortedNames(files map[string]string) []string {
	// The list ends in .parts.json and sorts before the parts (.ubos.NN).
	return slices.Sorted(maps.Keys(files))
}

// upload sends one file and reads it back, three times at most. Before each
// new attempt it removes what the last one left in the own draft.
func (p *publisher) upload(ctx context.Context, id int64, dir, name, digest string) error {
	var last error
	for try := 0; try < 3; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(p.pause):
			}
			if err := p.discard(ctx, id, name); err != nil {
				last = err
				continue
			}
		}
		a, err := p.send(ctx, id, filepath.Join(dir, name))
		if err == nil {
			err = p.readBack(ctx, a, name, digest)
		}
		if err == nil {
			return nil
		}
		last = err
	}
	return last
}

func (p *publisher) discard(ctx context.Context, id int64, name string) error {
	var assets []asset
	if _, err := p.call(ctx, "GET", fmt.Sprintf("/releases/%d/assets", id), nil, &assets); err != nil {
		return err
	}
	for _, a := range assets {
		if a.Name == name {
			if _, err := p.call(ctx, "DELETE", fmt.Sprintf("/releases/%d/assets/%d", id, a.ID), nil, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *publisher) send(ctx context.Context, id int64, path string) (asset, error) {
	var a asset
	f, err := os.Open(path)
	if err != nil {
		return a, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return a, err
	}
	// The length is known in advance: some proxies refuse a body without it.
	var frame bytes.Buffer
	form := multipart.NewWriter(&frame)
	if _, err = form.CreateFormFile("attachment", filepath.Base(path)); err != nil {
		return a, err
	}
	head := bytes.Clone(frame.Bytes())
	if err = form.Close(); err != nil {
		return a, err
	}
	tail := frame.Bytes()[len(head):]
	body := io.MultiReader(bytes.NewReader(head), f, bytes.NewReader(tail))
	r, err := http.NewRequestWithContext(ctx, "POST", fmt.Sprintf("%s/releases/%d/assets?name=%s", p.base, id, url.QueryEscape(filepath.Base(path))), body)
	if err != nil {
		return a, err
	}
	r.ContentLength = int64(len(head)) + info.Size() + int64(len(tail))
	r.Header.Set("Content-Type", form.FormDataContentType())
	_, err = p.do(r, &a)
	return a, err
}

func (p *publisher) readBack(ctx context.Context, a asset, name, digest string) error {
	address, err := url.Parse(a.URL)
	base, _ := url.Parse(p.base)
	if err != nil || a.Name != name || address.Host != base.Host || address.Scheme != base.Scheme {
		return errors.New("unexpected answer to an upload")
	}
	r, err := http.NewRequestWithContext(ctx, "GET", a.URL, nil)
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", "token "+p.token)
	response, err := p.client.Do(r)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	sum := sha256.New()
	if _, err = io.Copy(sum, io.LimitReader(response.Body, sysupdate.MaxPackage)); err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK || hex.EncodeToString(sum.Sum(nil)) != digest {
		return fmt.Errorf("the server returns another file (status %d)", response.StatusCode)
	}
	return nil
}

func (p *publisher) call(ctx context.Context, method, path string, body []byte, to any) (int, error) {
	r, err := http.NewRequestWithContext(ctx, method, p.base+path, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	return p.do(r, to)
}

func (p *publisher) do(r *http.Request, to any) (int, error) {
	r.Header.Set("Authorization", "token "+p.token)
	r.Header.Set("User-Agent", "urbackupos-publish")
	response, err := p.client.Do(r)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return response.StatusCode, err
	}
	if response.StatusCode/100 != 2 {
		// The answer itself may quote the request; the status is enough.
		return response.StatusCode, fmt.Errorf("%s %s: status %d", r.Method, r.URL.Path, response.StatusCode)
	}
	if to == nil {
		return response.StatusCode, nil
	}
	if err = json.Unmarshal(data, to); err != nil {
		return response.StatusCode, errors.New("the server gave no valid answer")
	}
	return response.StatusCode, nil
}
