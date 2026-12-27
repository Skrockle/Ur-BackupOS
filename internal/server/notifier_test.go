package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"filippo.io/age"

	"ur-backupos/internal/notify"
	"ur-backupos/internal/notify/notifytest"
	"ur-backupos/internal/storageprov"
	"ur-backupos/internal/testsupport"
)

type hookReceiver struct {
	mu     sync.Mutex
	bodies []string
	refuse bool
	url    string
	roots  *x509.CertPool
}

func (h *hookReceiver) take() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.bodies
	h.bodies = nil
	return out
}

func (h *hookReceiver) refusing(v bool) { h.mu.Lock(); h.refuse = v; h.mu.Unlock() }

func startHook(t *testing.T) *hookReceiver {
	t.Helper()
	h := &hookReceiver{}
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.refuse {
			w.WriteHeader(500)
			return
		}
		h.bodies = append(h.bodies, string(data))
	}))
	t.Cleanup(s.Close)
	h.url, h.roots = s.URL+"/hook/geheimer-pfad", x509.NewCertPool()
	h.roots.AddCert(s.Certificate())
	return h
}

func testNotifier(t *testing.T, ui *browserUI, roots *x509.CertPool) *notifier {
	t.Helper()
	dir := testsupport.TempDir(t)
	key, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	identity := filepath.Join(dir, "vault.key")
	if err = os.WriteFile(identity, []byte(key.String()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := newNotifier(filepath.Join(dir, "notify"), identity, ui)
	if err != nil {
		t.Fatal(err)
	}
	n.sender = notify.Sender{Roots: roots, Loopback: true}
	n.plans = func(context.Context) ([]notifyPlan, error) { return nil, nil }
	return n
}

// watched is a notifier with a webhook, a clock and an English reader.
func watched(t *testing.T) (*notifier, *hookReceiver, func(time.Duration) []string) {
	t.Helper()
	h := startHook(t)
	n := testNotifier(t, &browserUI{host: "ubos.test:9301"}, h.roots)
	now := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	n.now = func() time.Time { return now }
	if err := n.change(func(s *notifySettings) error { return n.setHook(s, h.url, "en") }); err != nil {
		t.Fatal(err)
	}
	return n, h, func(later time.Duration) []string {
		t.Helper()
		now = now.Add(later)
		if err := n.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		return h.take()
	}
}

func one(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != 1 {
		t.Fatalf("%d messages: %v", len(got), got)
	}
	for _, w := range want {
		if !strings.Contains(got[0], w) {
			t.Fatalf("%q missing in %s", w, got[0])
		}
	}
}

func none(t *testing.T, got []string) {
	t.Helper()
	if len(got) != 0 {
		t.Fatalf("unexpected: %v", got)
	}
}

func TestNotifierReportsBackupsOncePerState(t *testing.T) {
	n, _, tick := watched(t)
	set := func(p ...notifyPlan) {
		n.plans = func(context.Context) ([]notifyPlan, error) { return p, nil }
	}
	plan := func(s machineState, job string, ok int64) notifyPlan {
		return notifyPlan{machineNights{Current: s, LastJob: job, LastOK: ok}, "plan-a", "laptop", true}
	}
	set(plan(machineSecured, "j0", 1000))
	none(t, tick(time.Minute))
	set(plan(machineFailed, "j1", 1000))
	one(t, tick(time.Minute), "Backup failed: laptop", "plan-a", `"backup-failed"`)
	none(t, tick(time.Minute))
	// A new attempt that is still running is no news, and no recovery either.
	set(plan(machineRuns, "j2", 1000))
	none(t, tick(time.Minute))
	set(plan(machineFailed, "j1", 1000))
	none(t, tick(time.Minute))
	set(plan(machineFailed, "j2", 1000))
	one(t, tick(time.Minute), "Backup failed: laptop")
	set(plan(machineSecured, "j3", 2000))
	none(t, tick(time.Minute))
	set(plan(machineOverdue, "j3", 2000))
	one(t, tick(time.Minute), "Backup overdue: laptop", `"backup-overdue"`)
	none(t, tick(time.Hour))

	// A new plan gets the usual time for its first backup.
	set(plan(machineNoBackup, "", 0))
	none(t, tick(time.Minute))
	none(t, tick(35*time.Hour))
	one(t, tick(2*time.Hour), "Backup overdue: laptop", "No successful backup yet")
	manual := plan(machineNoBackup, "", 0)
	manual.scheduled = false
	set(manual)
	none(t, tick(48*time.Hour))
}

func TestNotifierNamesTheStorageLimitInsteadOfTheFailure(t *testing.T) {
	n, _, tick := watched(t)
	set := func(s machineState, job, cause string) {
		n.plans = func(context.Context) ([]notifyPlan, error) {
			return []notifyPlan{{machineNights{Current: s, LastJob: job, LastOK: 1000, Cause: cause}, "plan-a", "laptop", true}}, nil
		}
	}
	limit := func(got []string) {
		t.Helper()
		one(t, got, "Storage limit reached: laptop", "plan-a", `"storage-limit"`)
		if strings.Contains(got[0], "Backup failed") || strings.Contains(got[0], `"backup-failed"`) {
			t.Fatal(got[0])
		}
	}
	set(machineFailed, "j1", "quota")
	limit(tick(time.Minute))
	none(t, tick(time.Hour))
	set(machineRuns, "j2", "")
	none(t, tick(time.Minute))
	set(machineFailed, "j1", "quota")
	none(t, tick(time.Minute))
	set(machineFailed, "j2", "quota")
	limit(tick(time.Minute))
	set(machineFailed, "j3", "other")
	one(t, tick(time.Minute), "Backup failed: laptop", `"backup-failed"`)
	set(machineFailed, "j4", "quota")
	limit(tick(time.Minute))

	// Its rule is separate from the one for failed backups.
	if err := n.change(func(s *notifySettings) error { s.Off = []notifyRule{{notifyQuota, "hook"}}; return nil }); err != nil {
		t.Fatal(err)
	}
	set(machineFailed, "j5", "quota")
	none(t, tick(time.Minute))
}

func TestNotifierReportsDisksStorageAndCertificates(t *testing.T) {
	n, _, tick := watched(t)
	complete := poolHealthFixture(t, -1).health(context.Background())
	health, used := complete, 50
	n.ui.poolHealth = &poolHealthWatch{wait: time.Second, now: n.now, observe: func(context.Context) storageprov.PoolHealth { return health }, use: func(string) (slotUse, error) { return slotUse{uint64(used), 100, ""}, nil }}
	none(t, tick(time.Minute))

	broken := poolHealthFixture(t, -1, 3).health(context.Background())
	health = broken
	none(t, tick(time.Minute)) // may still be opening
	one(t, tick(6*time.Minute), "One disk is missing", "LAB0003", `"disk"`)
	health = storageprov.PoolHealth{State: storageprov.PoolUnknown}
	none(t, tick(time.Minute))
	health = broken
	none(t, tick(time.Minute))
	health = poolHealthFixture(t, 1, 3).health(context.Background())
	none(t, tick(time.Minute))
	one(t, tick(6*time.Minute), "No reserve left", "LAB0001")
	health = complete
	none(t, tick(time.Minute))

	for _, step := range []struct {
		used int
		want string
	}{{79, ""}, {80, "Storage: 80 % used"}, {78, ""}, {81, ""}, {95, "Storage: 95 % used"}, {93, ""}, {96, ""}, {85, ""}, {70, ""}, {82, "Storage: 82 % used"}} {
		used = step.used
		got := tick(time.Minute)
		if step.want == "" {
			none(t, got)
		} else {
			one(t, got, step.want, `"storage"`)
		}
	}

	left, serial := 40*24*time.Hour, int64(1)
	current := func() *tls.Certificate {
		if left == 0 {
			return nil
		}
		return testCertificate(t, serial, n.now().Add(left))
	}
	n.certificates = append(n.certificates, certificateEntry{"web", "Webzertifikat", func() (*x509.Certificate, error) { return currentCertificate(current()) }})
	none(t, tick(time.Minute))
	left = 29 * 24 * time.Hour
	one(t, tick(time.Minute), "Certificate expires soon: Web certificate", "Valid until", `"certificate"`)
	left = 0
	none(t, tick(time.Minute))
	left = 28 * 24 * time.Hour
	none(t, tick(time.Minute))
	left = 6 * 24 * time.Hour
	one(t, tick(time.Minute), "Certificate expires soon")
	left = -time.Hour
	none(t, tick(time.Minute))
	left, serial = 300*24*time.Hour, 2
	none(t, tick(time.Minute))
}

func testCertificate(t *testing.T, serial int64, until time.Time) *tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(serial), NotBefore: until.Add(-365 * 24 * time.Hour), NotAfter: until}
	der, err := x509.CreateCertificate(rand.Reader, c, c, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Certificate{Certificate: [][]byte{der}}
}

func TestNotifierRetriesAndCountsOnlyDelivered(t *testing.T) {
	n, h, tick := watched(t)
	n.plans = func(context.Context) ([]notifyPlan, error) {
		return []notifyPlan{{machineNights{Current: machineFailed, LastJob: "j1"}, "a", "one", true}, {machineNights{Current: machineFailed, LastJob: "j2"}, "b", "two", true}}, nil
	}
	h.refusing(true)
	none(t, tick(time.Minute))
	if ch := n.state().Channels["hook"]; ch.Failed != 1 || ch.Error != notify.FailedRejected || len(ch.Sent) != 0 {
		t.Fatalf("%+v", ch)
	}
	none(t, tick(time.Minute))
	none(t, tick(time.Minute)) // second failure waits two minutes
	if ch := n.state().Channels["hook"]; ch.Failed != 2 {
		t.Fatalf("no backoff: %+v", ch)
	}
	h.refusing(false)
	one(t, tick(time.Hour), "Backup failed: one", "Backup failed: two")
	none(t, tick(time.Hour))
	if ch := n.state().Channels["hook"]; ch.Failed != 0 || ch.Error != "" || ch.OK.IsZero() {
		t.Fatalf("%+v", ch)
	}
	// Losing the memory repeats a message instead of dropping one.
	if err := os.WriteFile(filepath.Join(n.dir, notifyStateFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	one(t, tick(time.Minute))
	// A rule that is off sends nothing; switched on again it reports.
	rule := func(off ...notifyRule) {
		if err := n.change(func(s *notifySettings) error { s.Off = off; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	rule(notifyRule{notifyFailed, "hook"})
	none(t, tick(time.Minute))
	rule()
	one(t, tick(time.Minute))
}

func TestNotifySecretsStaySealedAndBound(t *testing.T) {
	n, h, _ := watched(t)
	mail := notify.Mail{Host: "mail.example", Port: 587, Security: notify.StartTLS, User: "box", From: "a@example.org", To: []string{"b@example.org"}}
	if err := n.change(func(s *notifySettings) error { return n.setMail(s, mail, "sehr-geheim", "de") }); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(n.dir, notifySettingsFile)
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "sehr-geheim") || strings.Contains(string(data), "geheimer-pfad") {
		t.Fatal("secret readable", err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode())
	}
	s, err := n.settings()
	if err != nil {
		t.Fatal(err)
	}
	// Someone who can write the file cannot send the secret elsewhere.
	s.Mail.Host = "other.example"
	if err = n.send(context.Background(), s, "mail", notify.Message{}); err != notify.FailedMalformed {
		t.Fatal(err)
	}
	s.Hook.Host = "other.example"
	if err = n.send(context.Background(), s, "hook", notify.Message{}); err != notify.FailedMalformed {
		t.Fatal(err)
	}
	none(t, h.take())
}

func TestNotifyPage(t *testing.T) {
	smtp := (&notifytest.SMTP{Auth: "PLAIN", User: "box", Pass: "sehr-geheim"}).Start(t)
	hook := startHook(t)
	f := liveBrowserFixture(t)
	n := testNotifier(t, f.server.browser, smtp.Roots)
	f.server.browser.notify = n
	admin, operator := catalogBrowserLogin(t, f, "admin"), catalogBrowserLogin(t, f, "operator")
	post := func(path string, form url.Values) (int, string) {
		t.Helper()
		if form == nil {
			form = url.Values{}
		}
		form.Set("csrf", admin.csrf)
		return catalogBrowserCall(t, f, admin, "POST", notifyPath+path, form)
	}
	expect := func(code int, body string, want int, text string) {
		t.Helper()
		if code != want || !strings.Contains(body, text) {
			t.Fatal(code, want, text, body)
		}
		if strings.Contains(body, "sehr-geheim") || strings.Contains(body, "geheimer-pfad") {
			t.Fatal("secret on the page")
		}
	}
	if code, _ := catalogBrowserCall(t, f, operator, "GET", notifyPath, nil); code != 403 {
		t.Fatal(code)
	}
	if code, _ := catalogBrowserCall(t, f, admin, "POST", notifyPath+"/mail/remove", url.Values{"csrf": {"x"}}); code != 403 {
		t.Fatal(code)
	}
	code, body := catalogBrowserCall(t, f, admin, "GET", notifyPath, nil)
	expect(code, body, 200, "Certificate expires within 30 days")
	if strings.Contains(body, "Send test") || strings.Count(body, " checked") != 2*len(notifyEvents) {
		t.Fatal("first page")
	}
	code, body = post("/mail/test", nil)
	expect(code, body, 409, "Please save first.")

	mail := func(change ...string) url.Values {
		v := url.Values{"host": {"127.0.0.1"}, "port": {strconv.Itoa(smtp.Port)}, "security": {"starttls"}, "user": {"box"}, "password": {"sehr-geheim"}, "from": {"ubos@example.org"}, "to": {"a@example.org\r\nb@example.org"}}
		for i := 0; i < len(change); i += 2 {
			v.Set(change[i], change[i+1])
		}
		return v
	}
	for _, bad := range [][]string{{"port", "0"}, {"port", "x"}, {"host", "a b"}, {"security", "maybe"}, {"security", "none"}, {"from", "nobody"}, {"to", ""}, {"to", "a@example.org\nBcc: x"}} {
		code, body = post("/mail", mail(bad...))
		expect(code, body, 422, "The details are not valid.")
	}
	code, body = post("/mail", mail("password", ""))
	expect(code, body, 422, "Please enter the password.")
	if !strings.Contains(body, `value="ubos@example.org"`) {
		t.Fatal("typed values lost")
	}
	code, body = post("/mail", mail())
	expect(code, body, 200, "Saved. Leave empty to keep it.")
	code, body = post("/mail", mail("password", "", "from", "new@example.org"))
	expect(code, body, 200, "new@example.org")
	code, body = post("/mail", mail("password", "", "host", "mail.example"))
	expect(code, body, 422, "Please enter the password.")
	code, body = post("/mail/test", nil)
	expect(code, body, 200, "Test message sent.")
	if got := smtp.Messages(); len(got) != 1 || strings.Contains(smtp.Unencrypted(), "geheim") {
		t.Fatal(got)
	}
	smtp.Pass = "anders"
	code, body = post("/mail/test", nil)
	expect(code, body, 502, "The server refuses the sign-in.")

	code, body = post("/hook", url.Values{"url": {"http://127.0.0.1/x"}})
	expect(code, body, 422, "It must begin with https://")
	code, body = post("/hook", url.Values{"url": {hook.url}})
	expect(code, body, 200, "No alert sent yet")
	n.sender.Roots = hook.roots
	code, body = post("/hook/test", nil)
	expect(code, body, 200, "Test message sent.")
	one(t, hook.take(), "Test message")

	code, body = post("/rules", url.Values{"mail-disk": {"on"}})
	expect(code, body, 200, "Saved.")
	if strings.Count(body, " checked") != 1 {
		t.Fatal("rules")
	}
	// What does not arrive shows on the overview.
	st := n.state()
	st.Channels["hook"] = &notifyChannel{Failed: 1, Error: notify.FailedConnect}
	data, _ := json.Marshal(st)
	if err := os.WriteFile(filepath.Join(n.dir, notifyStateFile), data, 0o600); err != nil {
		t.Fatal(err)
	}
	_, body = catalogBrowserCall(t, f, admin, "GET", "/admin/overview", nil)
	expect(200, body, 200, "Notifications do not arrive")
	if _, body = catalogBrowserCall(t, f, operator, "GET", "/admin/overview", nil); strings.Contains(body, "Notifications do not arrive") {
		t.Fatal("shown to an operator")
	}
	code, body = post("/hook/remove", nil)
	expect(code, body, 200, "Saved.")
	code, body = post("/mail/remove", nil)
	expect(code, body, 200, "Saved.")
	if s, _ := n.settings(); s.Mail != nil || s.Hook != nil {
		t.Fatal("still there")
	}
	_, body = catalogBrowserCall(t, f, admin, "GET", "/admin/audit", nil)
	for _, want := range []string{"Notifications: mail saved", "Notifications: webhook removed", "Notifications: rules saved"} {
		expect(200, body, 200, want)
	}
}

func TestNotifyTextsAreTranslated(t *testing.T) {
	texts := []string{"Serverzertifikat", "Zertifizierungsstelle der Appliance", "Zertifizierungsstelle der Rechner", "Ausstellung für Rechner", "Webzertifikat", "Meldungen", "Zertifikat läuft ab", "Zertifikat abgelaufen", "Gültig bis", errNotifyMail.Error(), errNotifyPassword.Error(), errNotifyHook.Error()}
	for _, e := range notifyEvents {
		texts = append(texts, e.Label)
	}
	for _, f := range []notify.Failure{notify.FailedConnect, notify.FailedTLS, notify.FailedLogin, notify.FailedAddress, notify.FailedRejected, notify.FailedMalformed} {
		texts = append(texts, notifyFailure(f))
	}
	for _, s := range texts {
		if browserEnglish[s] == "" {
			t.Error("missing", s)
		}
	}
}
