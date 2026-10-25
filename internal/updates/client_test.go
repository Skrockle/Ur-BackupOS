package updates

import (
	"net/url"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/theupdateframework/go-tuf/v2/metadata"
)

type memoryFeed map[string][]byte

func (m memoryFeed) DownloadFile(raw string, max int64, _ time.Duration) ([]byte, error) {
	u, _ := url.Parse(raw)
	data, ok := m[path.Base(u.Path)]
	if !ok {
		return nil, &metadata.ErrDownloadHTTP{StatusCode: 404, URL: raw}
	}
	return append([]byte(nil), data...), nil
}

func TestPrepareNativeTUFVerification(t *testing.T) {
	now := time.Now().UTC()
	trust, _ := Initialize(now)
	feed, _ := BuildFeed(trust.Root, trust.OnlineKeys, 1, strings.Repeat("a", 40), fixtureFiles(), now)
	result, err := Prepare(privateTemp(t), trust.Root, "linux-amd64", memoryFeed(feed))
	if err != nil {
		t.Fatal(err)
	}
	if result.Identity.Version != 1 || len(result.Programs) != 2 {
		t.Fatal("incomplete program set")
	}
}

func TestPrepareRejectsTamperExpiryAndForeignRoot(t *testing.T) {
	now := time.Now().UTC()
	trust, _ := Initialize(now)
	for _, name := range []string{"payload", "signature", "expired", "root", "platform"} {
		t.Run(name, func(t *testing.T) {
			published := now
			if name == "expired" {
				published = now.Add(-3 * 24 * time.Hour)
			}
			feed, _ := BuildFeed(trust.Root, trust.OnlineKeys, 1, strings.Repeat("a", 40), fixtureFiles(), published)
			root := trust.Root
			platform := "linux-amd64"
			switch name {
			case "payload":
				for key := range feed {
					if strings.HasSuffix(key, "urbackupos-check-linux-amd64") {
						feed[key] = []byte("corrupted")
					}
				}
			case "signature":
				feed["timestamp.json"] = []byte(`{"signed":{}}`)
			case "root":
				other, _ := Initialize(now)
				root = other.Root
			case "platform":
				platform = "linux-mips"
			}
			if _, err := Prepare(privateTemp(t), root, platform, memoryFeed(feed)); err == nil {
				t.Fatal("unsafe release accepted")
			}
		})
	}
}

func TestPrepareRejectsReplayAfterRestart(t *testing.T) {
	now := time.Now().UTC()
	trust, _ := Initialize(now)
	cache := privateTemp(t)
	newer, _ := BuildFeed(trust.Root, trust.OnlineKeys, 2, strings.Repeat("b", 40), fixtureFiles(), now)
	if _, err := Prepare(cache, trust.Root, "linux-amd64", memoryFeed(newer)); err != nil {
		t.Fatal(err)
	}
	older, _ := BuildFeed(trust.Root, trust.OnlineKeys, 1, strings.Repeat("a", 40), fixtureFiles(), now)
	if _, err := Prepare(cache, trust.Root, "linux-amd64", memoryFeed(older)); err == nil {
		t.Fatal("rollback accepted after restart")
	}
}

func privateTemp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}
