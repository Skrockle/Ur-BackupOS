// urbackupos-journal answers one question of the console about the journal. It
// is started by its socket, which only the server user can open, and runs as a
// user of its own that may read the journal and nothing else.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"ur-backupos/internal/journalview"
)

func main() {
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: urbackupos-journal (request on standard input)")
		os.Exit(2)
	}
	if err := answer(os.Stdin, os.Stdout, journalctl, time.Now()); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func journalctl(ctx context.Context, args []string, read func(io.Reader) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/journalctl", args...)
	cmd.Env = []string{"PATH=/usr/bin", "LC_ALL=C.UTF-8"}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	if err = read(out); err != nil {
		cancel()
		_ = cmd.Wait()
		return err
	}
	// The last line of a full page is enough; the rest is not read.
	if _, err = io.CopyN(io.Discard, out, 1); err == nil {
		cancel()
		_ = cmd.Wait()
		return nil
	}
	return cmd.Wait()
}

type reader func(ctx context.Context, args []string, read func(io.Reader) error) error

func answer(in io.Reader, out io.Writer, run reader, now time.Time) error {
	page, err := lookup(in, run, now)
	if err != nil {
		page = journalview.Page{Entries: []journalview.Entry{}, Error: err.Error()}
	}
	return errors.Join(err, json.NewEncoder(out).Encode(page))
}

func lookup(in io.Reader, run reader, now time.Time) (page journalview.Page, err error) {
	request, err := journalview.ReadRequest(in)
	if err != nil {
		return page, err
	}
	args, err := request.Args(now)
	if err != nil {
		return page, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err = run(ctx, args, func(r io.Reader) (err error) { page, err = journalview.ReadPage(r); return err }); err != nil {
		return journalview.Page{}, errors.New("journal not readable")
	}
	return page, nil
}
