package updates

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/theupdateframework/go-tuf/v2/metadata"
)

func TestFeedAuthenticatesWholeProgramSet(t *testing.T) {
	now := time.Now().UTC()
	trust, err := Initialize(now)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(trust.OnlineKeys, []byte(`"root"`)) {
		t.Fatal("offline root key exported to online bundle")
	}
	files := fixtureFiles()
	feed, err := BuildFeed(trust.Root, trust.OnlineKeys, 7, strings.Repeat("a", 40), files, now)
	if err != nil {
		t.Fatal(err)
	}
	root, err := metadata.Root().FromBytes(trust.Root)
	if err != nil {
		t.Fatal(err)
	}
	targets, err := metadata.Targets().FromBytes(feed["7.targets.json"])
	if err != nil {
		t.Fatal(err)
	}
	if err = root.VerifyDelegate("targets", targets); err != nil {
		t.Fatal(err)
	}
	if len(targets.Signed.Targets) != 10 {
		t.Fatal("incomplete shared release")
	}
	for name, data := range files {
		target := targets.Signed.Targets[name]
		if target == nil {
			t.Fatal(name)
		}
		if err = target.VerifyLengthHashes(data); err != nil {
			t.Fatal(err)
		}
	}
	other, _ := Initialize(now)
	otherRoot, _ := metadata.Root().FromBytes(other.Root)
	if otherRoot.VerifyDelegate("targets", targets) == nil {
		t.Fatal("foreign signer accepted")
	}
}

func TestPublisherRejectsInvalidRelease(t *testing.T) {
	now := time.Now().UTC()
	trust, _ := Initialize(now)
	for _, test := range []struct {
		name, commit  string
		version       int64
		remove, extra bool
	}{
		{"revision", "bad", 1, false, false}, {"version", strings.Repeat("a", 40), 0, false, false},
		{"missing", strings.Repeat("a", 40), 1, true, false}, {"extra", strings.Repeat("a", 40), 1, false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			files := fixtureFiles()
			if test.remove {
				delete(files, "urbackupos-check-linux-amd64")
			}
			if test.extra {
				files["../escape"] = []byte("x")
			}
			if _, err := BuildFeed(trust.Root, trust.OnlineKeys, test.version, test.commit, files, now); err == nil {
				t.Fatal("invalid release accepted")
			}
		})
	}
	other, _ := Initialize(now)
	if _, err := BuildFeed(trust.Root, other.OnlineKeys, 1, strings.Repeat("a", 40), fixtureFiles(), now); err == nil {
		t.Fatal("wrong publisher keys accepted")
	}
}

func fixtureFiles() map[string][]byte {
	files := map[string][]byte{}
	for _, platform := range []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64"} {
		for _, component := range []string{"urbackupos-check", "urbackupos-update"} {
			name := component + "-" + platform
			if strings.HasPrefix(platform, "windows") {
				name += ".exe"
			}
			files[name] = []byte("synthetic " + name)
		}
	}
	return files
}
