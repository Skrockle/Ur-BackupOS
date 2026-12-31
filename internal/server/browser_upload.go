package server

import (
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

const (
	// uploadPause bounds a stalled upload, uploadLimit a slow one.
	uploadPause = 30 * time.Second
	uploadLimit = 25 * time.Minute
	// uploadReserve stays free for the state database and its backup.
	uploadReserve = 512 << 20
)

// fileUpload is one large file that the console takes for a root helper. The
// helper trusts nothing about it; this side only stores it.
type fileUpload struct {
	dir, file string // the finished file; an unfinished one ends in .part
	limit     int64
	parts     bool // the file may come as the parts of a release
	free      func(string) (uint64, error)
}

func (u fileUpload) target() string { return filepath.Join(u.dir, u.file) }
func (u fileUpload) part() string   { return u.target() + ".part" }

// room is the largest file that may be uploaded now.
func (u fileUpload) room() int64 {
	free, err := u.free(u.dir)
	if err != nil {
		return 0
	}
	if info, err := os.Lstat(u.target()); err == nil && info.Mode().IsRegular() {
		free += uint64(info.Size()) // a new upload replaces it
	}
	if free <= uploadReserve {
		return 0
	}
	return int64(min(free-uploadReserve, uint64(u.limit)))
}

var (
	errUploadForm    = errors.New("Ungültiges Verwaltungsformular.")
	errUploadSession = errors.New("Sitzung oder Formularschutz ungültig. Erneut anmelden.")
	errUploadRoom    = errors.New("Die Datei ist zu groß, oder auf der Appliance fehlt der Platz.")
	errUploadBroken  = errors.New("Das Hochladen wurde unterbrochen. Bitte erneut versuchen.")
	errUploadStore   = errors.New("Die Datei konnte nicht gespeichert werden.")
	errUploadParts   = errors.New("Die Teile sind nicht vollständig oder nicht in der richtigen Reihenfolge. Bitte alle Teile einer Version auswählen.")
)

// receive stores the upload and returns the small fields named. The form sends
// its token first, so nothing is written for a request without session and form
// protection. alive repeats the session check: a long upload counts as
// activity, and a signed-out session ends it.
func (u fileUpload) receive(w http.ResponseWriter, r *http.Request, alive func(token string) bool, names ...string) (map[string]string, error) {
	control := http.NewResponseController(w)
	started := time.Now()
	// The server's short limits suit forms, not a file of several hundred MB.
	extend := func() error {
		now := time.Now()
		if now.Sub(started) > uploadLimit {
			return errUploadBroken
		}
		if control.SetReadDeadline(now.Add(uploadPause)) != nil || control.SetWriteDeadline(now.Add(2*uploadPause)) != nil {
			return errUploadBroken
		}
		return nil
	}
	if err := extend(); err != nil {
		return nil, err
	}
	if r.ContentLength <= 0 {
		return nil, errUploadForm
	}
	const envelope = 64 << 10
	r.Body = http.MaxBytesReader(w, r.Body, u.limit+envelope)
	form, err := r.MultipartReader()
	if err != nil {
		return nil, errUploadForm
	}
	part, err := form.NextPart()
	if err != nil || part.FormName() != "csrf" || part.FileName() != "" {
		return nil, errUploadForm
	}
	raw, err := io.ReadAll(io.LimitReader(part, 256))
	if err != nil {
		return nil, errUploadForm
	}
	token := string(raw)
	if !alive(token) {
		return nil, errUploadSession
	}
	fields := map[string]string{}
	for _, name := range names {
		if part, err = form.NextPart(); err != nil || part.FormName() != name || part.FileName() != "" {
			return nil, errUploadForm
		}
		if raw, err = io.ReadAll(io.LimitReader(part, 1<<10)); err != nil {
			return nil, errUploadForm
		}
		fields[name] = string(raw)
	}
	room := u.room()
	if r.ContentLength > room+envelope {
		return nil, errUploadRoom
	}
	if part, err = form.NextPart(); err != nil || part.FormName() != "package" {
		return nil, errUploadForm
	}
	if part.FileName() == "" {
		return nil, errors.New("Bitte zuerst eine Datei auswählen.")
	}
	return fields, u.store(part, form, room, func() error {
		if err := extend(); err != nil {
			return err
		}
		if !alive(token) {
			return errUploadSession
		}
		return nil
	})
}

func (u fileUpload) store(part *multipart.Part, form *multipart.Reader, room int64, tick func() error) (err error) {
	target, tmp := u.target(), u.part()
	for _, old := range []string{target, tmp} {
		if err := os.Remove(old); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errUploadStore
		}
	}
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errUploadStore
	}
	defer func() {
		_ = f.Close()
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	buffer := make([]byte, 256<<10)
	last := time.Now()
	first, count := part.FileName(), 1
	if u.parts && partNumber(first) > 1 {
		return errUploadParts
	}
	for size := int64(0); ; {
		n, readErr := part.Read(buffer)
		if size += int64(n); size > room {
			return errUploadRoom
		}
		if _, err = f.Write(buffer[:n]); err != nil {
			return errUploadStore
		}
		if readErr == io.EOF {
			if size == 0 {
				return errors.New("Bitte zuerst eine Datei auswählen.")
			}
			next, more := form.NextPart()
			if more == io.EOF {
				break
			}
			if more != nil || !u.parts || next.FormName() != "package" || next.FileName() == "" {
				return errUploadForm
			}
			// The form sends the parts in their order; they are joined as they come.
			if count++; partNumber(first) != 1 || partNumber(next.FileName()) != count || partStem(next.FileName()) != partStem(first) {
				return errUploadParts
			}
			part = next
			continue
		}
		if readErr != nil {
			return errUploadBroken
		}
		if time.Since(last) > uploadPause/3 {
			if err = tick(); err != nil {
				return err
			}
			last = time.Now()
		}
	}
	if f.Sync() != nil || f.Close() != nil || os.Rename(tmp, target) != nil {
		return errUploadStore
	}
	return tick()
}

// browserFileForm reads a small form with one text file into the same place as
// browserForm. The caller checks session and form protection as for any form.
func browserFileForm(w http.ResponseWriter, r *http.Request, allowed ...string) bool {
	if len(r.Header.Values("Content-Type")) != 1 || len(r.Header.Values("X-CSRF-Token")) != 0 || r.URL.RawQuery != "" || r.URL.ForceQuery {
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	form, err := r.MultipartReader()
	if err != nil {
		return false
	}
	r.PostForm = url.Values{}
	for {
		part, err := form.NextPart()
		if err == io.EOF {
			return true
		}
		if err != nil || !contains(allowed, part.FormName()) || r.PostForm.Has(part.FormName()) {
			return false
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return false
		}
		r.PostForm.Set(part.FormName(), string(data))
	}
}

var partEnding = regexp.MustCompile(`\.ubos\.([0-9]{2})$`)

// partNumber is the number at the end of a published part, or 0.
func partNumber(name string) int {
	m := partEnding.FindStringSubmatch(name)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func partStem(name string) string { return name[:len(name)-3] }
