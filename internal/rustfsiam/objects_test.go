package rustfsiam

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestObjects(t *testing.T) {
	stored, bucket, offline := map[string][]byte{}, false, 1
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=maint/") {
			w.WriteHeader(403)
			return
		}
		key, inside := strings.CutPrefix(r.URL.Path, "/ubos-config/")
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.URL.Path == adminPrefix+"/info":
			fmt.Fprintf(w, `{"info":{"backend":{"onlineDisks":7,"offlineDisks":%d}}}`, offline)
		case r.URL.Path == "/ubos-config" && r.Method == http.MethodPut:
			bucket = true
		case !bucket:
			w.WriteHeader(404)
		case r.URL.Path == "/ubos-config" && r.URL.RawQuery == "list-type=2":
			fmt.Fprint(w, `<?xml version="1.0"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><IsTruncated>false</IsTruncated>`)
			for k, v := range stored {
				fmt.Fprintf(w, "<Contents><Key>%s</Key><Size>%d</Size></Contents>", k, len(v))
			}
			fmt.Fprint(w, "</ListBucketResult>")
		case inside && r.Method == http.MethodPut:
			if digestHex(string(body)) != r.Header.Get("X-Amz-Content-Sha256") {
				w.WriteHeader(400)
				return
			}
			stored[key] = body
		case inside && r.Method == http.MethodDelete:
			delete(stored, key)
			w.WriteHeader(204)
		case inside && stored[key] != nil:
			w.Write(stored[key])
		default:
			w.WriteHeader(404)
		}
	}))
	defer s.Close()
	admin, err := NewAdmin(s.URL, "", []byte("maint"), []byte("secret-key"), s.Client())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ubos-s-laptop", "other", "ubos-config/x", ""} {
		if _, err = admin.Objects(name); err == nil {
			t.Fatal(name)
		}
	}
	o, err := admin.Objects("ubos-config")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err = o.List(ctx); !errors.Is(err, ErrNoBucket) {
		t.Fatal(err)
	}
	if err = o.Create(ctx); err == nil || bucket {
		t.Fatal("bucket made while a disk is missing")
	}
	offline = 0
	if err = o.Create(ctx); err != nil {
		t.Fatal(err)
	}
	if err = o.Put(ctx, "a.age", strings.NewReader("hello"), 5, digestHex("hello")); err != nil {
		t.Fatal(err)
	}
	if err = o.Put(ctx, "b.age", strings.NewReader("hello"), 5, digestHex("other")); err == nil {
		t.Fatal("wrong digest accepted")
	}
	list, err := o.List(ctx)
	if err != nil || len(list) != 1 || list[0] != (Object{"a.age", 5}) {
		t.Fatal(list, err)
	}
	var out bytes.Buffer
	if err = o.Get(ctx, "a.age", &out, 5); err != nil || out.String() != "hello" {
		t.Fatal(out.String(), err)
	}
	if err = o.Get(ctx, "a.age", io.Discard, 4); err == nil {
		t.Fatal("limit ignored")
	}
	for _, key := range []string{"", "../x", "a/b", ".hidden"} {
		if o.Get(ctx, key, io.Discard, 9) == nil || o.Put(ctx, key, strings.NewReader(""), 0, "") == nil || o.Delete(ctx, key) == nil {
			t.Fatal(key)
		}
	}
	if err = o.Delete(ctx, "a.age"); err != nil || len(stored) != 0 {
		t.Fatal(err)
	}
}
