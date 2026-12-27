package journalview

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRequestReachesOnlyTheListedServices(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	args, err := Request{Service: "network", Level: 4, Hours: 24, Before: strings.Repeat("a", 32) + "-1f"}.Args(now)
	line := strings.Join(args, " ")
	if err != nil || !strings.Contains(line, "--priority=4 --since=@1799913600 --after-cursor=s="+strings.Repeat("a", 32)+";i=1f _SYSTEMD_UNIT=NetworkManager.service") || !strings.Contains(line, "+ _PID=1 UNIT=NetworkManager.service") || strings.Contains(line, "kernel") {
		t.Fatal(line, err)
	}
	if args, err = (Request{Service: All, Level: 7}).Args(now); err != nil || !slices.Contains(args, "_TRANSPORT=kernel") || !slices.Contains(args, "_SYSTEMD_UNIT=rustfs.service") {
		t.Fatal(args, err)
	}
	for _, bad := range []Request{{}, {Service: "sshd"}, {Service: "server", Level: 8}, {Service: "server", Level: -1}, {Service: "server", Hours: -1}, {Service: "server", Before: "x"}, {Service: "server", Before: strings.Repeat("a", 32) + "-1 _UID=0"}} {
		if args, err := bad.Args(now); err == nil {
			t.Fatal(bad, args)
		}
	}
}

func entry(i int, extra string) string {
	return fmt.Sprintf(`{"__CURSOR":"s=%s;i=%x;b=1;m=2","__REALTIME_TIMESTAMP":"1800000000000000"%s}`+"\n", strings.Repeat("b", 32), i, extra)
}

func TestPageIsBoundedAndPlainText(t *testing.T) {
	page, err := ReadPage(strings.NewReader(
		entry(3, `,"PRIORITY":"3","MESSAGE":"rot \u001b[31m\u202e<b>\nzwei","_SYSTEMD_UNIT":"init.scope","UNIT":"rustfs.service"`) +
			entry(2, `,"MESSAGE":[104,105,7],"SYSLOG_IDENTIFIER":"kernel"`) +
			entry(1, `,"PRIORITY":"99","MESSAGE":null`)))
	if err != nil || len(page.Entries) != 3 || page.Next != "" {
		t.Fatal(page, err)
	}
	if e := page.Entries[0]; e.Message != "rot \uFFFD[31m\uFFFD<b> zwei" || e.Source != "rustfs" || e.Level != 3 {
		t.Fatalf("%q %q %d", e.Source, e.Message, e.Level)
	}
	if e := page.Entries[1]; e.Message != "hi\uFFFD" || e.Source != "kernel" || e.Level != 6 {
		t.Fatalf("%q %q %d", e.Source, e.Message, e.Level)
	}
	var long strings.Builder
	for i := PageSize + 1; i > 0; i-- {
		long.WriteString(entry(i, `,"MESSAGE":"`+strings.Repeat("ä", 4000)+`"`))
	}
	page, err = ReadPage(strings.NewReader(long.String()))
	if err != nil || len(page.Entries) != PageSize || page.Next != strings.Repeat("b", 32)+"-2" || len(page.Entries[0].Message) > maxMessage+8 {
		t.Fatal(len(page.Entries), page.Next, err)
	}
	if _, err = ReadPage(strings.NewReader("Hint: no permission")); err == nil {
		t.Fatal("free text accepted")
	}
}

func TestAskChecksTheAnswer(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Skip("unix sockets unavailable")
	}
	defer l.Close()
	answers := make(chan string, 1)
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(conn).ReadString('\n')
			if r, err := ReadRequest(strings.NewReader(line)); err != nil || r.Service != "server" {
				t.Error("request", line, err)
			}
			fmt.Fprint(conn, <-answers)
			conn.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ask := func(answer string) error {
		answers <- answer
		_, err := Ask(ctx, socket, Request{Service: "server", Level: 4})
		return err
	}
	if err := ask(`{"entries":[{"at":"2026-12-27T00:00:00Z","level":3,"source":"a","message":"b"}]}`); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "{", `{"entries":[],"next":"x y"}`, `{"entries":[],"error":"refused"}`, `{"entries":[],"extra":1}`} {
		if ask(bad) == nil {
			t.Fatal("accepted", bad)
		}
	}
	for _, bad := range []string{"", "{}", strings.Repeat("a", 5000) + "\n", "{\"unit\":\"x\"}\n"} {
		if _, err := ReadRequest(strings.NewReader(bad)); err == nil {
			t.Fatal("request accepted", bad[:min(len(bad), 20)])
		}
	}
}
