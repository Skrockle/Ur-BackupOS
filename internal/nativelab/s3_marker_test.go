//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/state"
)

// s3MarkerListResult is the subset of the ListObjectsV2 answer the marker
// scan needs: every stored key with its size plus the continuation state.
type s3MarkerListResult struct {
	XMLName               xml.Name `xml:"ListBucketResult"`
	IsTruncated           bool     `xml:"IsTruncated"`
	NextContinuationToken string   `xml:"NextContinuationToken"`
	Contents              []struct {
		Key  string `xml:"Key"`
		Size int64  `xml:"Size"`
	} `xml:"Contents"`
}

// s3MarkerURIEncode mirrors the adapter's query encoding: unreserved
// characters stay, everything else becomes %XX.
func s3MarkerURIEncode(value string) string {
	var b strings.Builder
	for _, r := range []byte(value) {
		if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.' || r == '_' || r == '~' {
			b.WriteByte(r)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", r)
	}
	return b.String()
}

// s3MarkerGet sends one signed GET against the adapterlauf endpoint. Every
// query pair is canonicalized as k=v (an empty value keeps the '='), sorted,
// URI-encoded, and the SAME canonical query is used in the URL - the
// MinIO-compatible form the pinned backend requires.
func s3MarkerGet(t *testing.T, env s3AdapterlaufEnv, client *http.Client, path string, query [][2]string, limit int64) []byte {
	t.Helper()
	host := strings.TrimPrefix(strings.TrimPrefix(env.endpoint, "https://"), "http://")
	pairs := make([][2]string, 0, len(query))
	for _, q := range query {
		pairs = append(pairs, [2]string{s3MarkerURIEncode(q[0]), s3MarkerURIEncode(q[1])})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i][0] != pairs[j][0] {
			return pairs[i][0] < pairs[j][0]
		}
		return pairs[i][1] < pairs[j][1]
	})
	parts := make([]string, 0, len(pairs))
	for _, p := range pairs {
		parts = append(parts, p[0]+"="+p[1])
	}
	canonicalQuery := strings.Join(parts, "&")
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	datestamp := now.Format("20060102")
	payloadSum := sha256.Sum256(nil)
	payloadHash := hex.EncodeToString(payloadSum[:])
	canonicalHeaders := "host:" + host + "\nx-amz-content-sha256:" + payloadHash + "\nx-amz-date:" + amzDate + "\n"
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"
	canonicalRequest := strings.Join([]string{"GET", path, canonicalQuery, canonicalHeaders, signedHeaders, payloadHash}, "\n")
	sum := sha256.Sum256([]byte(canonicalRequest))
	scope := datestamp + "/us-east-1/s3/aws4_request"
	stringToSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope, hex.EncodeToString(sum[:])}, "\n")
	hmacFn := func(key, data []byte) []byte {
		mac := hmac.New(sha256.New, key)
		mac.Write(data)
		return mac.Sum(nil)
	}
	kDate := hmacFn([]byte("AWS4"+env.secret), []byte(datestamp))
	kRegion := hmacFn(kDate, []byte("us-east-1"))
	kService := hmacFn(kRegion, []byte("s3"))
	kSigning := hmacFn(kService, []byte("aws4_request"))
	signature := hex.EncodeToString(hmacFn(kSigning, []byte(stringToSign)))
	url := env.endpoint + path
	if canonicalQuery != "" {
		url += "?" + canonicalQuery
	}
	request, e := http.NewRequest("GET", url, nil)
	if e != nil {
		t.Fatal(e)
	}
	request.Host = host
	request.Header.Set("X-Amz-Date", amzDate)
	request.Header.Set("X-Amz-Content-Sha256", payloadHash)
	request.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+env.access+"/"+scope+", SignedHeaders="+signedHeaders+", Signature="+signature)
	response, e := client.Do(request)
	if e != nil {
		t.Fatal(e)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		t.Fatalf("marker scan %s: %s %s", path, response.Status, body)
	}
	raw, e := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if e != nil || int64(len(raw)) > limit {
		t.Fatalf("marker scan %s: body exceeded its byte budget", path)
	}
	return raw
}

// s3MarkerScanTarget lists every object under the repository prefix, proves
// the listing is a real backup (non-trivial object and byte counts) and
// checks every stored object for the synthetic plaintext marker.
func s3MarkerScanTarget(t *testing.T, env s3AdapterlaufEnv, client *http.Client, prefix string, password []byte) (int, int64) {
	t.Helper()
	const (
		maxObjects  = 512
		totalLimit  = 256 << 20
		objectLimit = 48 << 20
	)
	var keys []string
	var listed int64
	token := ""
	for {
		query := [][2]string{{"list-type", "2"}, {"prefix", prefix}}
		if token != "" {
			query = append(query, [2]string{"continuation-token", token})
		}
		var list s3MarkerListResult
		if e := xml.Unmarshal(s3MarkerGet(t, env, client, "/"+env.bucket, query, 4<<20), &list); e != nil {
			t.Fatal(e)
		}
		for _, c := range list.Contents {
			keys = append(keys, c.Key)
			listed += c.Size
		}
		if !list.IsTruncated {
			break
		}
		if token = list.NextContinuationToken; token == "" {
			t.Fatal("truncated listing without continuation token")
		}
	}
	if len(keys) < 5 {
		t.Fatalf("marker scan target too small: %d objects", len(keys))
	}
	if len(keys) > maxObjects {
		t.Fatalf("marker scan target exceeded its object budget: %d objects", len(keys))
	}
	if listed > totalLimit {
		t.Fatalf("marker scan target exceeded its byte budget: %d bytes", listed)
	}
	structure := map[string]bool{}
	for _, key := range keys {
		switch {
		case strings.HasPrefix(key, prefix) && strings.HasSuffix(key, "/config"):
			structure["config"] = true
		case strings.Contains(key, "/keys/"):
			structure["keys"] = true
		case strings.Contains(key, "/data/"):
			structure["data"] = true
		case strings.Contains(key, "/index/"):
			structure["index"] = true
		}
	}
	for _, part := range []string{"config", "keys", "data"} {
		if !structure[part] {
			t.Fatalf("marker scan target is not a real restic repository: %s object missing among %d keys", part, len(keys))
		}
	}
	for _, key := range keys {
		if containsJournalMarker(s3MarkerGet(t, env, client, "/"+env.bucket+"/"+key, nil, objectLimit), password) {
			t.Fatalf("synthetic marker in stored target object %s", key)
		}
	}
	return len(keys), listed
}

// The S3 adapterlauf marker proof: a real backup runs through the shared
// runner with the synthetic repository password as marker. The plaintext
// marker must stay absent from the stored target objects, from the whole
// private fixture state tree (controller, vault ciphertext, runtime
// journals) and from the isolated journal of the executing unit.
func TestS3MarkerfreierAdapterlauf(t *testing.T) {
	env := newS3AdapterlaufEnv(t)
	f, _ := newS3JobFixture(t, env)
	ctx := context.Background()
	password := f.lab.password
	marker := bytes.TrimSpace(password)
	if len(marker) != 64 {
		t.Fatal("missing random fixture marker")
	}

	// Detector control (RED component): a deliberately contaminated copy of
	// this run's marker must be recognized in every relevant encoding.
	contaminated := []byte("prefix " + string(marker) + " suffix")
	if !containsJournalMarker(contaminated, password) {
		t.Fatal("contaminated plaintext control was accepted")
	}
	if !containsJournalMarker([]byte("x "+hex.EncodeToString(marker)+" y"), password) {
		t.Fatal("contaminated hex control was accepted")
	}
	if !containsJournalMarker([]byte("x "+base64.StdEncoding.EncodeToString(marker)+" y"), password) {
		t.Fatal("contaminated base64 control was accepted")
	}

	// The journal capture covers the whole runner-driven backup; without the
	// explicit unit opt-in it stays a no-op (sandbox run).
	stopJournal := startJournalMarkerCheck(t, password)
	stop := runQualifiedNativeRunner(t, f.store, f.adapter)
	if e := f.store.Enqueue(ctx, state.Job{ID: "s3-marker-first", PolicyID: f.config.Bindings[0].PolicyID}); e != nil {
		t.Fatal(e)
	}
	awaitNativeJob(t, f.store, "s3-marker-first", "succeeded")
	stop()
	inventory, e := f.store.Inventory(ctx)
	if e != nil || len(inventory) != 1 || len(inventory[0].Reference) != 64 {
		t.Fatal("no durable native reference for the marker run", e)
	}
	stopJournal()

	// The stored target must contain the real backup while the plaintext
	// marker stays absent from every object byte.
	caPool := x509.NewCertPool()
	pem, e := os.ReadFile(env.caPath)
	if e != nil {
		t.Fatal(e)
	}
	if !caPool.AppendCertsFromPEM(pem) {
		t.Fatal("adapterlauf CA rejected")
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: caPool}}}
	objects, bytesStored := s3MarkerScanTarget(t, env, client, f.config.Bindings[0].Prefix, password)
	if objects < 5 || bytesStored < 2<<20 {
		t.Fatalf("marker target is not a real backup: %d objects, %d bytes", objects, bytesStored)
	}

	// The private fixture state tree: controller SQLite, vault ciphertext,
	// runtime journals and the engine working files must not carry the
	// plaintext marker in any file.
	var stateFiles, stateBytes int64
	e = filepath.WalkDir(f.lab.root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, e := d.Info()
		if e != nil || !info.Mode().IsRegular() {
			return nil
		}
		if info.Size() > 48<<20 {
			return fmt.Errorf("state file %s exceeded its size budget", d.Name())
		}
		raw, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		if bytes.Contains(raw, marker) {
			return fmt.Errorf("plaintext marker in private state file %s", d.Name())
		}
		stateFiles++
		stateBytes += int64(len(raw))
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	if stateFiles < 8 {
		t.Fatalf("state scan too small: %d files", stateFiles)
	}
	t.Logf("marker-free S3 adapterlauf: %d target objects (%d bytes), %d state files (%d bytes)", objects, bytesStored, stateFiles, stateBytes)
}
