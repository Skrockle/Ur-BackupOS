//go:build linux

package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"ur-backupos/internal/hostpower"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/spool"
)

type files struct{ recipient, config, serverDir, notice, setup, hostname, full string }

type menu struct {
	in        *bufio.Reader
	out       io.Writer
	files     files
	systemctl func(args ...string) (string, error)
	rescue    func(id string) (rescued, error)
	addresses func() ([]netip.Addr, error)
	pause     func(time.Duration)
	message   string // result of the last choice, shown once
}

const (
	clear = "\x1b[H\x1b[2J\x1b[3J" // also the lines scrolled away
	rule  = "====================================================="
	wrong = "Falscher Schluessel. / Wrong key."
)

// say prints ASCII only: neither a serial line nor the kernel console has a
// sure font for more.
func (m *menu) say(format string, args ...any) { fmt.Fprintf(m.out, format+"\n", args...) }

// ask returns one trimmed line; ok is false once the terminal is gone.
func (m *menu) ask(prompt string) (line string, ok bool) {
	fmt.Fprint(m.out, prompt+" ")
	raw, prefix, err := m.in.ReadLine()
	line = strings.TrimSpace(string(raw))
	for prefix && err == nil {
		_, prefix, err = m.in.ReadLine()
		line = ""
	}
	return line, err == nil
}

// confirm takes a digit: letters move with the keyboard layout.
func (m *menu) confirm(question string) bool {
	m.say("\n%s", question)
	line, ok := m.ask("1 = Ja / Yes, Enter = Abbrechen / Cancel:")
	return ok && line == "1"
}

type choice struct {
	label string
	run   func() string
}

// round shows the menu once and runs one choice.
func (m *menu) round() bool {
	_, err := os.Lstat(m.files.config)
	ready := err == nil
	open := []choice{
		{"Aktualisieren / Refresh", func() string { return "" }},
		{"Netz auf DHCP zuruecksetzen / Reset network to DHCP", m.network},
		{"Neu starten / Restart", func() string { return m.power("reboot", "Neu starten? / Restart?") }},
		{"Ausschalten / Power off", func() string { return m.power("poweroff", "Ausschalten? / Power off?") }},
	}
	locked := []choice{
		{"Administrator zuruecksetzen / Reset administrator", m.administrator},
		{"Firewall-Grundregel / Default firewall rule", m.firewall},
	}
	var found []netip.Addr
	if all, err := m.addresses(); err == nil {
		found = privateAddresses(all)
	}
	if !ready {
		locked = nil
		if len(found) > 1 {
			open = append(open, choice{"Adresse fuer die Einrichtung waehlen / Choose the address for the setup", func() string { return m.setupAddress(found) }})
		}
	}
	if _, err := os.Lstat(m.files.notice); err == nil {
		open = append(open, choice{"Notiert: Anzeige oben loeschen / Noted: clear the notice above", m.forget})
	}
	m.screen(ready, found)
	for i, c := range open {
		m.say(" %d  %s", i+1, c.label)
	}
	if len(locked) > 0 {
		m.say("Mit Wiederherstellungsschluessel / With the recovery key:")
	}
	for i, c := range locked {
		m.say(" %d  %s", len(open)+i+1, c.label)
	}
	if m.message != "" {
		m.say("\n%s", m.message)
	}
	line, ok := m.ask("\nAuswahl / Choice:")
	if !ok {
		return false
	}
	m.message = ""
	for i, c := range append(open, locked...) {
		if line == fmt.Sprint(i+1) {
			m.message = c.run()
		}
	}
	return true
}

func (m *menu) screen(ready bool, found []netip.Addr) {
	fmt.Fprint(m.out, clear)
	// The notice of the first start stays until somebody clears it here or the
	// next restart. It already names address and fingerprints.
	notice, noticeErr := spool.Read(m.files.notice, 8<<10)
	if noticeErr == nil {
		fmt.Fprint(m.out, string(notice))
	} else {
		m.say("==================== Ur-BackupOS ====================")
	}
	if name, err := os.ReadFile(m.files.hostname); err == nil {
		m.say("Name:  %s", printable(strings.TrimSpace(string(name))))
	}
	addresses := make([]string, len(found))
	for i, a := range found {
		addresses[i] = a.String()
	}
	if len(found) == 0 {
		addresses = []string{"keine / none"}
	}
	m.say("Adresse / Address:  %s", strings.Join(addresses, ", "))
	if ready && noticeErr != nil {
		url, certificate := m.web()
		m.say("Weboberflaeche / Web console:  %s", url)
		m.say("Zertifikat SHA-256 / Certificate SHA-256:\n  %s", certificate)
		m.say("Server-CA SHA-256:\n  %s", fingerprint(filepath.Join(m.files.serverDir, "server-ca/ca.pem")))
	} else if !ready {
		m.say("Noch nicht eingerichtet / Not set up yet")
	}
	state, _ := m.systemctl("is-active", "urbackupos-server.service")
	if strings.TrimSpace(state) == "active" {
		m.say("Dienst / Service:  laeuft / running")
	} else {
		m.say("Dienst / Service:  laeuft nicht / not running")
	}
	if _, err := os.Lstat(m.files.full); err == nil {
		m.say("PROTOKOLL VOLL: Sicherungen stehen still\nLOG FULL: backups have stopped")
	}
	m.say(rule)
}

var origin = regexp.MustCompile(`^https://[A-Za-z0-9.:\[\]-]{1,260}$`)

// web reads what the server is reached by. The file belongs to the server
// user, so only a plain address and a path inside its directory count.
func (m *menu) web() (url, certificate string) {
	const unknown = "unbekannt / unknown"
	var cfg struct {
		Origin      string `json:"browser_origin"`
		Certificate string `json:"certificate_file"`
	}
	data, err := spool.Read(m.files.config, 1<<20)
	if err != nil || json.Unmarshal(data, &cfg) != nil || !origin.MatchString(cfg.Origin) {
		return unknown, unknown
	}
	if !strings.HasPrefix(filepath.Clean(cfg.Certificate), m.files.serverDir+"/") {
		return cfg.Origin, unknown
	}
	return cfg.Origin, fingerprint(cfg.Certificate)
}

func fingerprint(path string) string {
	data, err := spool.Read(path, 64<<10)
	block, _ := pem.Decode(data)
	if err != nil || block == nil || block.Type != "CERTIFICATE" {
		return "unbekannt / unknown"
	}
	sum := sha256.Sum256(block.Bytes)
	return hex.EncodeToString(sum[:])
}

func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return '?'
		}
		return r
	}, s)
}

// forget clears the notice with the recovery key. Whoever reads it later could
// use the key here.
func (m *menu) forget() string {
	if !m.confirm("Einmalpasswort und Wiederherstellungsschluessel sind notiert? Sie werden nie wieder angezeigt.\nOne-time password and recovery key are written down? They are never shown again.") {
		return ""
	}
	if os.Remove(m.files.notice) != nil {
		return "Fehlgeschlagen. / Failed."
	}
	return "Geloescht. / Cleared."
}

func (m *menu) network() string {
	if !m.confirm("Feste Adresse verwerfen und eine Adresse vom Router holen?\nDrop the fixed address and get one from the router?") {
		return ""
	}
	m.say("Bitte warten ... / Please wait ...")
	if _, err := m.systemctl("start", "urbackupos-network-reset.service"); err != nil {
		return "Keine Adresse vom Router. DHCP bleibt eingestellt. / No address from the router. DHCP stays set."
	}
	return "Das Netz steht auf DHCP. / The network uses DHCP."
}

func (m *menu) power(action, question string) string {
	if !m.confirm(question + "\nLaufende Sicherungen werden abgebrochen. / Running backups are interrupted.") {
		return ""
	}
	states, _ := m.systemctl(append([]string{"is-active"}, hostpower.BusyUnits...)...)
	if busy, known := hostpower.Busy(states); busy || !known {
		return "Eine Systemaufgabe laeuft noch. Bitte spaeter erneut. / A system task is still running. Try again later."
	}
	if _, err := m.systemctl("--no-block", action); err != nil {
		return "Fehlgeschlagen. / Failed."
	}
	return "Wird ausgefuehrt ... / In progress ..."
}

// key asks for the recovery key and compares its public half with the copy
// that only root can write. The key is neither kept nor passed on.
func (m *menu) key() bool {
	data, err := spool.Read(m.files.recipient, 128)
	stored := strings.TrimSpace(string(data))
	if err != nil || stored == "" {
		m.message = "Kein Wiederherstellungsschluessel hinterlegt. / No recovery key on file."
		return false
	}
	m.say("\nWiederherstellungsschluessel eingeben (Leerzeichen erlaubt).\nEnter the recovery key (spaces allowed).")
	line, ok := m.ask(">")
	fmt.Fprint(m.out, clear)
	if ok && line != "" {
		for _, candidate := range readings(line) {
			if recipient, err := secrets.RecipientOf(candidate); err == nil && recipient == stored {
				return true
			}
		}
		m.message = wrong
		m.pause(3 * time.Second)
	}
	return false
}

// readings returns what may have been typed: the console has a US layout, on
// which a German keyboard swaps Y and Z and moves the hyphen. The checksum in
// the key keeps a wrong reading from passing.
func readings(line string) []string {
	const prefix = "AGE-SECRET-KEY-"
	german := strings.NewReplacer("Y", "Z", "Z", "Y", "/", "-")
	line = strings.ToUpper(strings.Join(strings.Fields(line), ""))
	var out []string
	for _, s := range []string{line, german.Replace(line)} {
		if !strings.HasPrefix(s, prefix) {
			s = prefix + s
		}
		out = append(out, s)
	}
	return out
}

func (m *menu) firewall() string {
	if !m.key() {
		return m.message
	}
	if !m.confirm("Weboberflaeche und Agenten wieder fuer alle Netze oeffnen?\nOpen web console and agents to all networks again?") {
		return ""
	}
	if _, err := m.systemctl("start", "urbackupos-firewall-reset.service"); err != nil {
		return "Fehlgeschlagen. / Failed."
	}
	return "Die Grundregel gilt. / The default rule applies."
}

func (m *menu) administrator() string {
	if !m.key() {
		return m.message
	}
	id, ok := m.ask("Konto / Account [admin]:")
	if id == "" {
		id = "admin"
	}
	if !ok || !identifiers.Valid(id) {
		return "Ungueltiger Name. / Invalid name."
	}
	if !m.confirm("Konto \"" + id + "\" zuruecksetzen? Der Dienst startet neu, laufende Sicherungen werden unterbrochen.\nReset account \"" + id + "\"? The service restarts, running backups are interrupted.") {
		return ""
	}
	m.say("Bitte warten ... / Please wait ...")
	if _, err := m.systemctl("stop", "urbackupos-server.service"); err != nil {
		_, _ = m.systemctl("--no-block", "start", "urbackupos-server.service")
		return "Der Dienst liess sich nicht anhalten. / The service did not stop."
	}
	result, err := m.rescue(id)
	_, startErr := m.systemctl("--no-block", "start", "urbackupos-server.service")
	switch {
	case err != nil:
		return "Fehlgeschlagen. Nichts geaendert. / Failed. Nothing changed."
	case result.Password == "":
		return "Kein Administrator mit diesem Namen. Vorhanden: / No administrator of that name. Known: " + printable(strings.Join(result.Administrators, ", "))
	}
	m.say("\nKonto / Account:  %s\nEinmalpasswort / One-time password:  %s", id, printable(result.Password))
	m.say("Bei der Anmeldung den zweiten Faktor neu einrichten.\nSet up the second factor again at the login.")
	if startErr != nil {
		m.say("Der Dienst startet nicht. Bitte neu starten. / The service does not start. Please restart.")
	}
	m.ask("\nNotiert? Enter loescht die Anzeige. / Noted? Enter clears the screen.")
	return ""
}

// setupAddress answers the one question the first start cannot decide.
func (m *menu) setupAddress(found []netip.Addr) string {
	m.say("")
	for i, a := range found {
		m.say(" %d  %s", i+1, a)
	}
	line, _ := m.ask("Adresse / Address:")
	for i, a := range found {
		if line != fmt.Sprint(i+1) {
			continue
		}
		if os.WriteFile(m.files.setup, []byte("UBOS_LISTEN=--listen-ip="+a.String()+"\n"), 0o600) != nil {
			return "Fehlgeschlagen. / Failed."
		}
		if _, err := m.systemctl("--no-block", "restart", "urbackupos-setup.service"); err != nil {
			return "Fehlgeschlagen. / Failed."
		}
		return "Die Einrichtung laeuft. / The setup is running."
	}
	return ""
}
