package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Presentation preferences never grant permissions or change domain state.
const languageCookie = "__Host-urbackupos-language"
const themeCookie = "__Host-urbackupos-theme"
const paletteCookie = "__Host-urbackupos-palette"

// browserPalettes lists the selectable colors; "kobalt" is the default and also
// replaces any color name a former version stored in the cookie.
var browserPalettes = []string{"kobalt", "tanne", "pflaume", "graphit"}

var browserEnglish = func() map[string]string {
	data, err := browserAssets.ReadFile("web/messages.en.json")
	if err != nil {
		panic(err)
	}
	var messages map[string]string
	if err = json.Unmarshal(data, &messages); err != nil {
		panic(err)
	}
	return messages
}()

func presentationCookie(r *http.Request, name string, allowed ...string) string {
	var value string
	count := 0
	for _, c := range r.Cookies() {
		if c.Name == name {
			count++
			value = c.Value
		}
	}
	if count == 1 && contains(allowed, value) {
		return value
	}
	return ""
}
func browserLanguage(r *http.Request) string {
	if lang := presentationCookie(r, languageCookie, "de", "en"); lang != "" {
		return lang
	}
	header := r.Header.Get("Accept-Language")
	if len(header) > 512 {
		return "de"
	}
	best, score := "de", 0.0
	for i, part := range strings.Split(header, ",") {
		if i >= 16 {
			break
		}
		fields := strings.Split(strings.TrimSpace(part), ";")
		tag := strings.ToLower(strings.TrimSpace(fields[0]))
		lang, _, _ := strings.Cut(tag, "-")
		if lang != "en" && lang != "de" {
			continue
		}
		weight := 1.0
		if len(fields) > 2 {
			continue
		}
		if len(fields) == 2 {
			raw, ok := strings.CutPrefix(strings.TrimSpace(fields[1]), "q=")
			if !ok {
				continue
			}
			var err error
			weight, err = strconv.ParseFloat(raw, 64)
			if err != nil || !(weight >= 0 && weight <= 1) {
				continue
			}
		}
		if weight > score {
			best, score = lang, weight
		}
	}
	return best
}
func browserTheme(r *http.Request) string {
	if value := presentationCookie(r, themeCookie, "dark", "light", "system"); value != "" {
		return value
	}
	return "dark"
}
func browserPalette(r *http.Request) string {
	if value := presentationCookie(r, paletteCookie, browserPalettes...); value != "" {
		return value
	}
	return "kobalt"
}
func (v browserView) Text(source string) string {
	if v.Language == "en" {
		if translated, ok := browserEnglish[source]; ok {
			return translated
		}
	}
	return source
}
func (v browserView) Number(n any) string {
	var raw string
	switch value := n.(type) {
	case int:
		raw = strconv.Itoa(value)
	case int64:
		raw = strconv.FormatInt(value, 10)
	case uint64:
		raw = strconv.FormatUint(value, 10)
	default:
		return ""
	}
	separator := "."
	if v.Language == "en" {
		separator = ","
	}
	start := 0
	if strings.HasPrefix(raw, "-") {
		start = 1
	}
	for i := len(raw) - 3; i > start; i -= 3 {
		raw = raw[:i] + separator + raw[i:]
	}
	return raw
}
func (v browserView) Date(t time.Time) string {
	if t.IsZero() {
		return v.Text("Nicht verfügbar")
	}
	layout := "02.01.2006 15:04:05"
	if v.Language == "en" {
		layout = "02 Jan 2006 15:04:05"
	}
	zone := v.Zone
	if zone == nil {
		zone = time.UTC
	}
	return t.In(zone).Format(layout + " MST")
}

// ZoneName names the zone of all dates for the footer.
func (v browserView) ZoneName() string {
	if v.Zone == nil {
		return "UTC"
	}
	return v.Zone.String()
}

// UnixDate renders a stored UTC unix time; zero means the store never recorded
// one, which reads as unknown and never as a recent success.
func (v browserView) UnixDate(unix int64) string {
	if unix <= 0 {
		return v.Text("Unbekannt")
	}
	return v.Date(time.Unix(unix, 0))
}

// Stable technical states stay in data attributes/diagnostics; users read labels.
// PipStatus names the job state behind one pip; an empty state is unknown, never success.
func (v browserView) PipStatus(state string) string {
	if state == "" {
		return v.Text("Keine Aufträge")
	}
	return v.Status(state)
}
func (v browserView) Status(state string) string {
	switch state {
	case "queued":
		return v.Text("Wartend")
	case "running":
		return v.Text("Läuft")
	case "reconciling":
		return v.Text("Abgleich erforderlich")
	case "failed":
		return v.Text("Fehlgeschlagen")
	case "succeeded":
		return v.Text("Abgeschlossen")
	case "active":
		return v.Text("Aktiv")
	case "pending":
		return v.Text("Einladung offen")
	case "revoked":
		return v.Text("Widerrufen")
	}
	return state
}
