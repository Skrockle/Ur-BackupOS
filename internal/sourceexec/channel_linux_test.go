//go:build linux && amd64

package sourceexec

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"testing"

	"ur-backupos/internal/repochannel"
)

func TestChannelMustServeTheBoundConfiguration(t *testing.T) {
	dir, e := os.MkdirTemp("", "ubos-se-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	role, e := os.Open(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer role.Close()
	var f inherited
	f.files[7] = role
	const content = "synthetic configuration"
	sum := sha256.Sum256([]byte(content))
	p := testPlan(t)
	p.ChannelConfigSHA256 = hex.EncodeToString(sum[:])
	if repositoryMatches(p, f) {
		t.Fatal("missing channel accepted")
	}
	status := http.StatusOK
	channel, e := repochannel.Open(dir, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/config" {
			t.Error("unexpected object", r.URL.Path)
		}
		w.WriteHeader(status)
		io.WriteString(w, content)
	}))
	if e != nil {
		t.Fatal(e)
	}
	defer channel.Close()
	if !repositoryMatches(p, f) {
		t.Fatal("bound configuration refused")
	}
	other := p
	other.ChannelConfigSHA256 = hex.EncodeToString(make([]byte, 32))
	if repositoryMatches(other, f) {
		t.Fatal("foreign repository accepted")
	}
	if channelMatches(f, channelObject{"config", p.ChannelConfigSHA256, int64(len(content) - 1)}) {
		t.Fatal("oversized object accepted")
	}
	status = http.StatusBadGateway
	if repositoryMatches(p, f) {
		t.Fatal("failed answer accepted")
	}
}
