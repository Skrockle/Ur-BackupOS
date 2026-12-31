// Package journalview is the contract between the console and the reader
// urbackupos-journal: a fixed list of services, a level, a time range and a
// page. The server never gets access to the journal itself.
package journalview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"ur-backupos/internal/strictjson"
)

const (
	// PageSize bounds one page, maxMessage the bytes of one message.
	PageSize   = 100
	maxMessage = 2000
	maxRequest = 1 << 10
	maxAnswer  = 1 << 20
)

// Service groups the units of one topic.
type Service struct {
	Key    string
	kernel bool
	units  []string
}

// Services is the whole list: nothing else in the journal can be asked for.
var Services = []Service{
	{Key: "server", units: []string{"urbackupos-server.service", "urbackupos-setup.service"}},
	{Key: "storage", units: []string{"rustfs.service", "urbackupos-pool.service", "urbackupos-pool-open.service", "urbackupos-pool-source.service", "urbackupos-quota.service", "urbackupos-usage.service"}},
	{Key: "system", units: []string{"urbackupos-firewall.service", "urbackupos-firewall-restore.service", "urbackupos-firewall-reset.service", "urbackupos-config.service", "urbackupos-config-copy.service", "urbackupos-config-restore.service", "urbackupos-config-settle.service", "urbackupos-host.service", "urbackupos-host-restore.service", "urbackupos-power.service", "urbackupos-disks.service", "urbackupos-console@tty1.service", "urbackupos-console@ttyS0.service", "urbackupos-time-sources.service", "chronyd.service"}},
	{Key: "network", units: []string{"NetworkManager.service", "urbackupos-network.service", "urbackupos-network-restore.service", "urbackupos-network-reset.service"}},
	{Key: "kernel", kernel: true},
}

// All asks for every service of the list.
const All = "all"

type Request struct {
	Service string `json:"service"`
	Level   int    `json:"level"`            // 0 (emergency) to 7 (debug): this and worse
	Hours   int    `json:"hours"`            // 0: everything there is
	Before  string `json:"before,omitempty"` // Next of the page before
}

type Entry struct {
	At      time.Time `json:"at"`
	Level   int       `json:"level"`
	Source  string    `json:"source"`
	Message string    `json:"message"`
}

type Page struct {
	Entries []Entry `json:"entries"`
	Next    string  `json:"next,omitempty"` // older entries follow
	Error   string  `json:"error,omitempty"`
}

// A position is the journal file sequence and the number in it, the short form
// of a journal cursor.
var position = regexp.MustCompile(`^([0-9a-f]{32})-([0-9a-f]{1,16})$`)

// Args turns a request into the arguments of journalctl, newest entry first.
func (r Request) Args(now time.Time) ([]string, error) {
	var match []string
	term := func(fields ...string) {
		if len(match) > 0 {
			match = append(match, "+")
		}
		match = append(match, fields...)
	}
	for _, s := range Services {
		if r.Service != All && r.Service != s.Key {
			continue
		}
		if s.kernel {
			term("_TRANSPORT=kernel")
			continue
		}
		own, manager := []string{}, []string{"_PID=1"}
		for _, unit := range s.units {
			own, manager = append(own, "_SYSTEMD_UNIT="+unit), append(manager, "UNIT="+unit)
		}
		term(own...)
		term(manager...)
	}
	if len(match) == 0 || r.Level < 0 || r.Level > 7 || r.Hours < 0 || r.Hours > 24*366 {
		return nil, errors.New("invalid request")
	}
	args := []string{"--no-pager", "--quiet", "--output=json", "--output-fields=MESSAGE,PRIORITY,_SYSTEMD_UNIT,UNIT,SYSLOG_IDENTIFIER", "--reverse", "--lines=" + strconv.Itoa(PageSize+1), "--priority=" + strconv.Itoa(r.Level)}
	if r.Hours > 0 {
		args = append(args, "--since=@"+strconv.FormatInt(now.Add(-time.Duration(r.Hours)*time.Hour).Unix(), 10))
	}
	if r.Before != "" {
		p := position.FindStringSubmatch(r.Before)
		if p == nil {
			return nil, errors.New("invalid position")
		}
		args = append(args, "--after-cursor=s="+p[1]+";i="+p[2])
	}
	return append(args, match...), nil
}

// ReadPage decodes the output of journalctl for one request.
func ReadPage(out io.Reader) (Page, error) {
	page := Page{Entries: []Entry{}}
	last, size := "", 0
	for d := json.NewDecoder(out); ; {
		var raw struct {
			Cursor     string          `json:"__CURSOR"`
			Time       string          `json:"__REALTIME_TIMESTAMP"`
			Priority   string          `json:"PRIORITY"`
			Unit       json.RawMessage `json:"_SYSTEMD_UNIT"`
			About      json.RawMessage `json:"UNIT"`
			Identifier json.RawMessage `json:"SYSLOG_IDENTIFIER"`
			Message    json.RawMessage `json:"MESSAGE"`
		}
		err := d.Decode(&raw)
		if errors.Is(err, io.EOF) {
			return page, nil
		}
		if err != nil {
			return Page{}, errors.New("unexpected journal output")
		}
		if len(page.Entries) == PageSize || size > maxAnswer/3 {
			page.Next = last
			return page, nil
		}
		micros, err := strconv.ParseInt(raw.Time, 10, 64)
		if err != nil {
			return Page{}, errors.New("unexpected journal output")
		}
		e := Entry{At: time.UnixMicro(micros).UTC(), Level: 6, Message: text(raw.Message)}
		if level, err := strconv.Atoi(raw.Priority); err == nil && level >= 0 && level <= 7 {
			e.Level = level
		}
		for _, name := range []json.RawMessage{raw.About, raw.Unit, raw.Identifier} {
			if e.Source = strings.TrimSuffix(text(name), ".service"); e.Source != "" {
				break
			}
		}
		size += len(e.Message) + len(e.Source) + 100
		page.Entries, last = append(page.Entries, e), shortCursor(raw.Cursor)
	}
}

func shortCursor(cursor string) string {
	fields := strings.SplitN(cursor, ";", 3)
	if len(fields) < 2 {
		return ""
	}
	short := strings.TrimPrefix(fields[0], "s=") + "-" + strings.TrimPrefix(fields[1], "i=")
	if !position.MatchString(short) {
		return ""
	}
	return short
}

// text reads a journal field: a string, or a list of bytes when it is not
// clean text, or null when it is too long. Control and formatting characters
// become visible blanks, so a message cannot disguise itself.
func text(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		var list []int // []byte would mean base64
		if json.Unmarshal(raw, &list) != nil {
			return ""
		}
		b := make([]byte, len(list))
		for i, n := range list {
			b[i] = byte(n)
		}
		s = string(b)
	}
	cut := len(s) > maxMessage
	if cut {
		s = s[:maxMessage]
	}
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return ' '
		case r == utf8.RuneError || !unicode.IsPrint(r):
			return '\uFFFD'
		}
		return r
	}, s)
	if cut {
		s += " …"
	}
	return s
}

// Ask sends one request over the socket of the reader.
func Ask(ctx context.Context, socket string, r Request) (Page, error) {
	var page Page
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return page, errors.New("journal reader unavailable")
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		if err = conn.SetDeadline(deadline); err != nil {
			return page, err
		}
	}
	data, err := json.Marshal(r)
	if err != nil {
		return page, err
	}
	if _, err = conn.Write(append(data, '\n')); err != nil {
		return page, errors.New("journal reader unavailable")
	}
	answer, err := io.ReadAll(io.LimitReader(conn, maxAnswer+1))
	if err != nil || len(answer) > maxAnswer || strictjson.Decode(answer, &page) != nil {
		return Page{}, errors.New("journal reader gave no usable answer")
	}
	if page.Error != "" || len(page.Entries) > PageSize || (page.Next != "" && !position.MatchString(page.Next)) {
		return Page{}, fmt.Errorf("journal reader refused: %.80q", page.Error)
	}
	return page, nil
}

// ReadRequest reads the one line a client sends.
func ReadRequest(in io.Reader) (Request, error) {
	var r Request
	line := make([]byte, 0, 256)
	for one := make([]byte, 1); len(line) <= maxRequest; {
		n, err := in.Read(one)
		if n == 1 && one[0] == '\n' {
			if strictjson.Decode(line, &r) != nil {
				break
			}
			return r, nil
		}
		line = append(line, one[:n]...)
		if err != nil {
			break
		}
	}
	return Request{}, errors.New("invalid request")
}
