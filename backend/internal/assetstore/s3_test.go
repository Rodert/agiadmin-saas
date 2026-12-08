package assetstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeS3 is a minimal in-memory S3 endpoint (path style) for tests. It
// records the last Authorization header so signing can be asserted.
type fakeS3 struct {
	mu       sync.Mutex
	objects  map[string][]byte
	meta     map[string]http.Header
	lastAuth string
	lastAmz  string
	bucket   string
	modified time.Time
}

func newFakeS3() *fakeS3 {
	return &fakeS3{
		objects:  map[string][]byte{},
		meta:     map[string]http.Header{},
		bucket:   "assets",
		modified: time.Date(2026, 12, 8, 1, 2, 3, 0, time.UTC),
	}
}

func (f *fakeS3) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.lastAuth = r.Header.Get("Authorization")
		f.lastAmz = r.Header.Get("X-Amz-Date")
		rest := strings.TrimPrefix(r.URL.Path, "/"+f.bucket)
		key := strings.TrimPrefix(rest, "/")

		if r.URL.Query().Get("list-type") == "2" {
			prefix := r.URL.Query().Get("prefix")
			var keys []string
			for k := range f.objects {
				if strings.HasPrefix(k, prefix) {
					keys = append(keys, k)
				}
			}
			sort.Strings(keys)
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><ListBucketResult><IsTruncated>false</IsTruncated>`)
			for _, k := range keys {
				fmt.Fprintf(w, "<Contents><Key>%s</Key><Size>%d</Size><ETag>\"etag-%s\"</ETag><LastModified>%s</LastModified></Contents>",
					k, len(f.objects[k]), k, f.modified.Format(time.RFC3339))
			}
			fmt.Fprint(w, "</ListBucketResult>")
			return
		}

		switch r.Method {
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			f.objects[key] = body
			h := http.Header{}
			for name, values := range r.Header {
				if strings.HasPrefix(strings.ToLower(name), "x-amz-meta-") {
					h[name] = values
				}
			}
			h.Set("Content-Type", r.Header.Get("Content-Type"))
			f.meta[key] = h
			w.Header().Set("ETag", `"etag-`+key+`"`)
			w.WriteHeader(http.StatusOK)
		case http.MethodGet, http.MethodHead:
			body, ok := f.objects[key]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `<Error><Code>NoSuchKey</Code><Message>missing</Message></Error>`)
				return
			}
			for name, values := range f.meta[key] {
				for _, v := range values {
					w.Header().Add(name, v)
				}
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.Header().Set("ETag", `"etag-`+key+`"`)
			w.Header().Set("Last-Modified", f.modified.Format(http.TimeFormat))
			if r.Method == http.MethodGet {
				w.Write(body)
			}
		case http.MethodDelete:
			delete(f.objects, key)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}

func testS3Store(t *testing.T) (*S3Store, *fakeS3) {
	t.Helper()
	fake := newFakeS3()
	srv := httptest.NewServer(fake.handler())
	t.Cleanup(srv.Close)
	store, err := NewS3Store(S3Config{
		Endpoint:        srv.URL,
		Region:          "cn-hangzhou",
		Bucket:          "assets",
		AccessKeyID:     "test-access-key",
		SecretAccessKey: "test-secret-key",
		UsePathStyle:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	store.now = func() time.Time { return time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC) }
	return store, fake
}

func TestS3RoundTrip(t *testing.T) {
	store, fake := testS3Store(t)
	ctx := context.Background()
	key := "tenants/2/images/a b.png" // space exercises key escaping

	obj, err := store.Put(ctx, key, strings.NewReader("imgbytes"), PutOptions{
		ContentType: "image/png", Size: 8, Metadata: map[string]string{"source": "task-7"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if obj.Size != 8 || obj.ETag != "etag-"+key {
		t.Fatalf("put = %+v", obj)
	}
	if !strings.HasPrefix(fake.lastAuth, "AWS4-HMAC-SHA256 Credential=test-access-key/20261208/cn-hangzhou/s3/aws4_request") ||
		!strings.Contains(fake.lastAuth, "SignedHeaders=") || !strings.Contains(fake.lastAuth, "Signature=") {
		t.Fatalf("authorization = %q", fake.lastAuth)
	}
	if fake.lastAmz != "20261208T000000Z" {
		t.Fatalf("x-amz-date = %q", fake.lastAmz)
	}

	stat, err := store.Stat(ctx, key)
	if err != nil || stat.Size != 8 || stat.ContentType != "image/png" || stat.Metadata["source"] != "task-7" {
		t.Fatalf("stat = %+v %v", stat, err)
	}
	rc, _, err := store.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(rc)
	rc.Close()
	if string(data) != "imgbytes" {
		t.Fatalf("data = %q", data)
	}

	page, err := store.List(ctx, TenantPrefix(2), ListOptions{})
	if err != nil || len(page.Objects) != 1 || page.Objects[0].Key != key || page.Objects[0].Size != 8 {
		t.Fatalf("list = %+v %v", page, err)
	}

	if err := store.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Stat(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stat deleted err = %v", err)
	}
	if err := store.Delete(ctx, key); err != nil { // idempotent
		t.Fatalf("delete missing: %v", err)
	}
}

func TestS3ConfigValidation(t *testing.T) {
	base := S3Config{Endpoint: "https://oss-cn-hangzhou.aliyuncs.com", Bucket: "b",
		AccessKeyID: "ak", SecretAccessKey: "sk"}
	if _, err := NewS3Store(base); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*S3Config){
		func(c *S3Config) { c.Endpoint = "ftp://x" },
		func(c *S3Config) { c.Endpoint = "https://x/some/path" },
		func(c *S3Config) { c.Bucket = "" },
		func(c *S3Config) { c.AccessKeyID = "" },
		func(c *S3Config) { c.SecretAccessKey = "" },
	} {
		cfg := base
		mutate(&cfg)
		if _, err := NewS3Store(cfg); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("cfg %+v err = %v", cfg, err)
		}
	}
}

func TestS3ConfigFromEnv(t *testing.T) {
	t.Setenv("ASSETSTORE_S3_ENDPOINT", "https://example.invalid")
	t.Setenv("ASSETSTORE_S3_BUCKET", "assets")
	t.Setenv("ASSETSTORE_S3_PATH_STYLE", "true")
	cfg := S3ConfigFromEnv()
	if cfg.Endpoint != "https://example.invalid" || cfg.Bucket != "assets" || !cfg.UsePathStyle {
		t.Fatalf("cfg = %+v", cfg)
	}
}
