package server

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ur-backupos/internal/poolusage"
	"ur-backupos/internal/restic"
	"ur-backupos/internal/strictjson"
)

// Quota limits accepted from the console: at least 1 GB, at most 1 PB.
const (
	minQuotaBytes = 1_000_000_000
	maxQuotaBytes = 1_000_000_000_000_000
)

// quotaHandoff is the link to the root helper urbackupos-quota: a private
// spool directory with request.json (written here) and status.json (written
// there). The console never holds an engine key that can change a bucket.
type quotaHandoff struct{ dir string }

type quotaRequest struct {
	Action      string    `json:"action"`
	Bucket      string    `json:"bucket"`
	QuotaBytes  uint64    `json:"quota_bytes"`
	RequestedAt time.Time `json:"requested_at"`
}

type quotaStatus struct {
	State      string    `json:"state"`
	Bucket     string    `json:"bucket"`
	QuotaBytes uint64    `json:"quota_bytes"`
	At         time.Time `json:"at"`
	Error      string    `json:"error"`
}

// browserQuotaForm is the "Speicherlimit" panel on an S3 target.
type browserQuotaForm struct {
	TargetID, Bucket, Current, Value, Unit, Status string
	Free                                           string // in the pool; empty is unknown
	Chosen                                         bool   // Current is what the setup asked for, not a measurement
	Failed                                         bool
}

func newQuotaHandoff(dir string) (*quotaHandoff, error) {
	info, err := os.Lstat(dir)
	if err != nil || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return nil, errFirewallConfig
	}
	return &quotaHandoff{dir: dir}, nil
}

func (h *quotaHandoff) readStatus() (quotaStatus, bool) {
	var st quotaStatus
	f, err := os.OpenFile(filepath.Join(h.dir, "status.json"), os.O_RDONLY|oNoFollow, 0)
	if err != nil {
		return st, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4<<10 {
		return st, false
	}
	data, err := io.ReadAll(io.LimitReader(f, 4<<10))
	if err != nil || strictjson.Decode(data, &st) != nil {
		return quotaStatus{}, false
	}
	return st, true
}

func (h *quotaHandoff) writeRequest(q quotaRequest) error {
	data, _ := json.Marshal(q)
	tmp := filepath.Join(h.dir, "request.json.tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(h.dir, "request.json"))
}

// observedBuckets reads the engine's bucket facts from the current storage
// observation or, on the appliance, from its helper. A missing, stale or unreadable observation yields nothing.
func (b *browserUI) observedBuckets() (map[string]storageBucket, time.Time) {
	out := map[string]storageBucket{}
	if b.storageObservationFile == "" {
		status, err := poolusage.Read(b.bucketUsageFile, time.Now())
		if err != nil {
			return out, time.Time{}
		}
		for _, bucket := range status.Buckets {
			out[bucket.Name] = bucket
		}
		return out, status.At
	}
	obs, err := readStorageObservation(b.storageObservationFile)
	if err != nil || obs.Pool == nil || time.Since(obs.ObservedAt) > storageObservationLifetime {
		return out, time.Time{}
	}
	for _, bucket := range obs.Pool.BucketDetails {
		out[bucket.Name] = bucket
	}
	return out, obs.ObservedAt
}

// targetBackend and targetCapacity fill the target list cells.
func targetBackend(v browserView, buckets []string) string {
	if len(buckets) == 0 {
		return v.Text("Noch nicht eingerichtet")
	}
	return "RustFS · " + strings.Join(buckets, ", ")
}

func targetCapacity(v browserView, buckets []string, observed map[string]storageBucket) string {
	var size, quota uint64
	known, limited := false, len(buckets) > 0
	for _, name := range buckets {
		bucket, ok := observed[name]
		if !ok || bucket.SizeBytes == nil {
			return v.Text("Nicht gemessen")
		}
		size += *bucket.SizeBytes
		known = true
		if bucket.QuotaBytes == nil || *bucket.QuotaBytes == 0 {
			limited = false
		} else {
			quota += *bucket.QuotaBytes
		}
	}
	if !known {
		return v.Text("Nicht gemessen")
	}
	if limited {
		return v.size(float64(size)) + " " + v.Text("von") + " " + v.size(float64(quota))
	}
	return v.size(float64(size))
}

// targetBucketFacts lists the engine facts of each bucket of the target.
func targetBucketFacts(v browserView, buckets []string, observed map[string]storageBucket, at time.Time) []browserFact {
	var facts []browserFact
	unknown := v.Text("Unbekannt")
	for _, name := range buckets {
		facts = append(facts, browserFact{Label: "Bucket", Value: name})
		bucket, ok := observed[name]
		if !ok {
			facts = append(facts, browserFact{Label: "Gespeicherte Daten", Value: v.Text("Nicht gemessen")})
			continue
		}
		size, objects, quota, lock, versioning := unknown, unknown, unknown, unknown, unknown
		if bucket.SizeBytes != nil {
			size = v.size(float64(*bucket.SizeBytes))
		}
		if bucket.Objects != nil {
			objects = v.Number(int(min(*bucket.Objects, math.MaxInt32)))
		}
		if bucket.QuotaBytes != nil {
			quota = v.Text("Kein Limit")
			if *bucket.QuotaBytes > 0 {
				quota = v.size(float64(*bucket.QuotaBytes))
			}
		}
		if bucket.LockMode != "" && bucket.LockDays != nil {
			lock = bucket.LockMode + " · " + v.Number(*bucket.LockDays) + " " + v.Text("Tage")
		}
		switch bucket.Versioning {
		case "Enabled":
			versioning = v.Text("Aktiv")
		case "Suspended":
			versioning = v.Text("Angehalten")
		}
		facts = append(facts, browserFact{Label: "Gespeicherte Daten", Value: size}, browserFact{Label: "Objekte", Value: objects},
			browserFact{Label: "Speicherlimit", Value: quota}, browserFact{Label: "Object Lock", Value: lock}, browserFact{Label: "Versionierung", Value: versioning})
	}
	if !at.IsZero() {
		facts = append(facts, browserFact{Label: "Beobachtet", Value: v.Date(at)})
	}
	return facts
}

// quotaForm builds the limit panel for a target with exactly one bucket.
func (b *browserUI) quotaForm(v browserView, target string, buckets []string, observed map[string]storageBucket, at time.Time) *browserQuotaForm {
	if b.quota == nil || !v.CanManage || b.recovery || len(buckets) != 1 {
		return nil
	}
	f := &browserQuotaForm{TargetID: target, Bucket: buckets[0], Unit: "TB", Current: v.Text("Unbekannt")}
	limit := func(bytes uint64) string {
		if bytes == 0 {
			return v.Text("Kein Limit")
		}
		return v.size(float64(bytes))
	}
	if bucket, ok := observed[buckets[0]]; ok && bucket.QuotaBytes != nil {
		f.Current = limit(*bucket.QuotaBytes)
	} else if chosen, ok := b.computers.chosenQuota(target); ok {
		// Nothing is measured yet: the limit of the setup, named as such.
		f.Chosen, f.Current = true, limit(chosen)
	}
	if st, ok := b.quota.readStatus(); ok && st.Bucket == buckets[0] {
		switch st.State {
		case "done":
			f.Status = v.Text("Übernommen") + " · " + v.Date(st.At)
			// The helper read this value back after the last measurement.
			if st.At.After(at) {
				f.Chosen, f.Current = false, limit(st.QuotaBytes)
			}
		case "failed":
			f.Status, f.Failed = v.Text("Fehlgeschlagen")+" · "+v.Date(st.At), true
		}
	}
	return f
}

// parseQuota reads a decimal amount in GB or TB; an empty amount or 0 clears.
func parseQuota(amount, unit string) (uint64, bool) {
	amount = strings.TrimSpace(strings.ReplaceAll(amount, ",", "."))
	if amount == "" || amount == "0" {
		return 0, true
	}
	n, err := strconv.ParseFloat(amount, 64)
	factor := map[string]float64{"GB": 1e9, "TB": 1e12}[unit]
	if err != nil || factor == 0 || math.IsNaN(n) || n <= 0 {
		return 0, false
	}
	bytes := n * factor
	if bytes < minQuotaBytes || bytes > maxQuotaBytes {
		return 0, false
	}
	return uint64(bytes), true
}

// targetQuotaPage handles the limit POST: it validates the target and its
// bucket, then hands the change to the root helper.
func (b *browserUI) targetQuotaPage(w http.ResponseWriter, r *http.Request, v browserView, fail func(int, string)) {
	if !v.CanManage || b.recovery || r.Method != http.MethodPost || b.quota == nil {
		fail(http.StatusForbidden, "Speicherlimits benötigen Administratorrechte im Normalbetrieb.")
		return
	}
	id := r.PostForm.Get("id")
	buckets := b.targetBuckets[id]
	if len(buckets) != 1 || !restic.S3BucketValid(buckets[0]) {
		fail(http.StatusNotFound, "Objekt nicht gefunden oder nicht für Ihren Bereich freigegeben.")
		return
	}
	bytes, ok := parseQuota(r.PostForm.Get("limit"), r.PostForm.Get("unit"))
	if !ok {
		fail(http.StatusBadRequest, "Speicherlimit zwischen 1 GB und 1 PB angeben, 0 entfernt das Limit.")
		return
	}
	q := quotaRequest{Action: "set", Bucket: buckets[0], QuotaBytes: bytes, RequestedAt: time.Now().UTC()}
	if bytes == 0 {
		q.Action = "clear"
	}
	if err := b.quota.writeRequest(q); err != nil {
		fail(http.StatusServiceUnavailable, "Anfrage konnte nicht abgelegt werden.")
		return
	}
	http.Redirect(w, r, "/admin/targets/detail?id="+url.QueryEscape(id), http.StatusSeeOther)
}
