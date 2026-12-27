package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/journalview"
)

func TestAnswerRunsOnlyValidRequests(t *testing.T) {
	var ran []string
	var fail error
	run := func(_ context.Context, args []string, read func(io.Reader) error) error {
		ran = args
		return errors.Join(fail, read(strings.NewReader(`{"__CURSOR":"s=1;i=2","__REALTIME_TIMESTAMP":"1800000000000000","MESSAGE":"hallo"}`)))
	}
	ask := func(request string) (journalview.Page, error) {
		ran = nil
		var out bytes.Buffer
		err := answer(strings.NewReader(request), &out, run, time.Now())
		var page journalview.Page
		if json.Unmarshal(out.Bytes(), &page) != nil {
			t.Fatal(out.String())
		}
		return page, err
	}
	if page, err := ask(`{"service":"server","level":4,"hours":1}` + "\n"); err != nil || len(page.Entries) != 1 || page.Entries[0].Message != "hallo" || len(ran) == 0 {
		t.Fatal(page, err)
	}
	for _, bad := range []string{"", `{"service":"server","level":4,"hours":1}`, `{"service":"sshd","level":4,"hours":1}` + "\n", `{"service":"server","args":["-u"]}` + "\n"} {
		if page, err := ask(bad); err == nil || page.Error == "" || ran != nil {
			t.Fatal(bad, page, err)
		}
	}
	fail = errors.New("exit 1")
	if page, err := ask(`{"service":"server","level":4,"hours":1}` + "\n"); err == nil || page.Error != "journal not readable" || len(page.Entries) != 0 {
		t.Fatal(page, err)
	}
}
