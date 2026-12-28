package objectstorage

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testConfig() Config {
	return Config{
		Provider:        ProviderR2,
		Endpoint:        "https://acct.r2.cloudflarestorage.com",
		Bucket:          "images",
		AccessKeyID:     "AKIDEXAMPLE",
		SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		PublicBaseURL:   "https://img.example.com",
	}
}

// The expected signature was computed independently (reference SigV4
// canonicalization) for this exact request, so a canonicalization
// regression in signRequest fails here instead of at the provider.
func TestSigV4SignatureVector(t *testing.T) {
	cfg := testConfig().Normalize()
	target, err := cfg.objectURL("tenant-1/task-2/output-0.png")
	if err != nil {
		t.Fatal(err)
	}
	if target.String() != "https://images.acct.r2.cloudflarestorage.com/tenant-1/task-2/output-0.png" {
		t.Fatalf("virtual-hosted URL = %s", target)
	}
	req, err := http.NewRequest(http.MethodPut, target.String(), strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "image/png")
	signRequest(req, cfg, []byte("hello"), time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC))
	want := "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20261228/auto/s3/aws4_request, " +
		"SignedHeaders=content-type;host;x-amz-content-sha256;x-amz-date, " +
		"Signature=e056e2b9519aef1e82be9741960e67f57784117ba37cc4fdbd6e3bd648100a5e"
	if got := req.Header.Get("Authorization"); got != want {
		t.Fatalf("Authorization =\n%s\nwant\n%s", got, want)
	}
	if got := req.Header.Get("X-Amz-Content-Sha256"); got != "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824" {
		t.Fatalf("payload hash = %s", got)
	}
	if strings.Contains(req.Header.Get("Authorization"), cfg.SecretAccessKey) {
		t.Fatal("secret leaked into Authorization header")
	}
}

func TestPathStyleAndPublicURL(t *testing.T) {
	cfg := Config{
		Provider: ProviderOSS, Endpoint: "https://s3.oss-cn-hangzhou.aliyuncs.com",
		Bucket: "my-bucket", AccessKeyID: "ak", SecretAccessKey: "sk", Region: "cn-hangzhou",
	}
	if got := cfg.PublicURL("tenant-1/task-2/output-0.png"); got != "https://my-bucket.s3.oss-cn-hangzhou.aliyuncs.com/tenant-1/task-2/output-0.png" {
		t.Fatalf("derived public URL = %s", got)
	}
	cfg.PathStyle = true
	target, err := cfg.Normalize().objectURL("a b/c+d.png")
	if err != nil {
		t.Fatal(err)
	}
	if target.String() != "https://s3.oss-cn-hangzhou.aliyuncs.com/my-bucket/a%20b/c+d.png" {
		t.Fatalf("path-style URL = %s", target)
	}
	if got := cfg.PublicURL("a b/c.png"); got != "https://s3.oss-cn-hangzhou.aliyuncs.com/my-bucket/a%20b/c.png" {
		t.Fatalf("path-style public URL = %s", got)
	}
	cfg.PublicBaseURL = "https://cdn.example.com/assets/"
	if got := cfg.PublicURL("x/y.png"); got != "https://cdn.example.com/assets/x/y.png" {
		t.Fatalf("public base URL = %s", got)
	}
}

func TestConfiguredGate(t *testing.T) {
	valid := testConfig()
	if !valid.Configured() {
		t.Fatal("complete r2 config must be configured")
	}
	cases := map[string]func(*Config){
		"no provider":       func(c *Config) { c.Provider = "" },
		"bad provider":      func(c *Config) { c.Provider = "gcs" },
		"no endpoint":       func(c *Config) { c.Endpoint = "" },
		"endpoint no host":  func(c *Config) { c.Endpoint = "r2.cloudflarestorage.com" },
		"no bucket":         func(c *Config) { c.Bucket = "" },
		"no access key":     func(c *Config) { c.AccessKeyID = "" },
		"no secret":         func(c *Config) { c.SecretAccessKey = "" },
		"r2 no public base": func(c *Config) { c.PublicBaseURL = "" },
		"bad public base":   func(c *Config) { c.PublicBaseURL = "img.example.com" },
	}
	for name, mutate := range cases {
		cfg := valid
		mutate(&cfg)
		if cfg.Configured() {
			t.Errorf("%s: must not be configured", name)
		}
	}
	oss := Config{Provider: ProviderOSS, Endpoint: "https://s3.oss-cn-hangzhou.aliyuncs.com",
		Bucket: "b", AccessKeyID: "ak", SecretAccessKey: "sk"}
	if !oss.Configured() {
		t.Error("oss without public base derives the bucket host and is configured")
	}
	if got := oss.Normalize().Region; got != DefaultRegion {
		t.Errorf("default region = %q, want %q", got, DefaultRegion)
	}
}

func TestUploadHeadDeleteAgainstFakeS3(t *testing.T) {
	objects := map[string][]byte{}
	var sawAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("Authorization")
		switch r.Method {
		case http.MethodPut:
			data, _ := io.ReadAll(r.Body)
			objects[r.URL.Path] = data
			w.WriteHeader(http.StatusOK)
		case http.MethodHead:
			if _, ok := objects[r.URL.Path]; !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
		case http.MethodDelete:
			delete(objects, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	cfg := Config{Provider: ProviderS3, Endpoint: srv.URL, Bucket: "images",
		AccessKeyID: "ak", SecretAccessKey: "sk", PathStyle: true}
	client := NewClient(cfg)
	ctx := context.Background()
	url, err := client.Upload(ctx, "tenant-1/task-2/output-0.png", []byte("png-bytes"), "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if url != srv.URL+"/images/tenant-1/task-2/output-0.png" {
		t.Fatalf("public URL = %s", url)
	}
	if !strings.HasPrefix(sawAuth, "AWS4-HMAC-SHA256 Credential=ak/") || strings.Contains(sawAuth, "sk/") {
		t.Fatalf("unexpected Authorization: %s", sawAuth)
	}
	exists, err := client.Head(ctx, "tenant-1/task-2/output-0.png")
	if err != nil || !exists {
		t.Fatalf("head existing = %v, %v", exists, err)
	}
	exists, err = client.Head(ctx, "missing.png")
	if err != nil || exists {
		t.Fatalf("head missing = %v, %v", exists, err)
	}
	if err := client.TestConnection(ctx); err != nil {
		t.Fatalf("test connection: %v", err)
	}
	for path := range objects {
		if strings.Contains(path, "agiadmin-connection-test") {
			t.Fatalf("probe object left behind: %s", path)
		}
	}
	if err := client.Delete(ctx, "tenant-1/task-2/output-0.png"); err != nil {
		t.Fatal(err)
	}
}

func TestUploadRejectsUnconfigured(t *testing.T) {
	client := NewClient(Config{Provider: ProviderR2})
	if _, err := client.Upload(context.Background(), "k", []byte("x"), "image/png"); err == nil {
		t.Fatal("unconfigured upload must fail")
	}
}

func TestDecodeDataURL(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G'}
	encoded := base64.StdEncoding.EncodeToString(png)
	data, mediaType, err := DecodeDataURL("data:image/png;base64," + encoded)
	if err != nil || string(data) != string(png) || mediaType != "image/png" {
		t.Fatalf("decode = %v %q %v", data, mediaType, err)
	}
	// Raw (unpadded) base64 and a charset parameter are accepted.
	data, mediaType, err = DecodeDataURL("data:image/jpeg;charset=binary;base64," + base64.RawStdEncoding.EncodeToString(png))
	if err != nil || string(data) != string(png) || mediaType != "image/jpeg" {
		t.Fatalf("raw decode = %v %q %v", data, mediaType, err)
	}
	data, mediaType, err = DecodeDataURL("data:text/plain,hello%20world")
	if err != nil || string(data) != "hello world" || mediaType != "text/plain" {
		t.Fatalf("percent decode = %q %q %v", data, mediaType, err)
	}
	for _, bad := range []string{
		"https://example.com/a.png",
		"data:image/png;base64,!!!not-base64!!!",
		"data:image/png;base64",
	} {
		if _, _, err := DecodeDataURL(bad); err == nil {
			t.Errorf("DecodeDataURL(%q) must fail", bad)
		}
	}
}

func TestFetchOutput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/webp")
		_, _ = w.Write([]byte("webp-bytes"))
	}))
	defer srv.Close()
	data, contentType, err := FetchOutput(context.Background(), srv.URL+"/a.webp")
	if err != nil || string(data) != "webp-bytes" || contentType != "image/webp" {
		t.Fatalf("fetch = %q %q %v", data, contentType, err)
	}
	if _, _, err := FetchOutput(context.Background(), "demo://model/0"); err == nil {
		t.Fatal("placeholder scheme must be rejected")
	}
	data, contentType, err = FetchOutput(context.Background(), "data:image/png;base64,"+base64.StdEncoding.EncodeToString([]byte("x")))
	if err != nil || string(data) != "x" || contentType != "image/png" {
		t.Fatalf("fetch data URL = %q %q %v", data, contentType, err)
	}
}

// The connection probe must stay within object-level permissions:
// PUT + DELETE only, never HEAD/List bucket operations that an R2
// object-scoped token cannot perform.
func TestTestConnectionUsesObjectLevelProbeOnly(t *testing.T) {
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	cfg := Config{Provider: ProviderS3, Endpoint: srv.URL, Bucket: "images",
		AccessKeyID: "ak", SecretAccessKey: "sk", PathStyle: true}
	if err := NewClient(cfg).TestConnection(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(methods) != 2 || methods[0] != http.MethodPut || methods[1] != http.MethodDelete {
		t.Fatalf("probe methods = %v, want [PUT DELETE]", methods)
	}
}

func TestStatusErrorParsesS3ErrorCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`<?xml version="1.0"?><Error><Code>AccessDenied</Code><Message>denied</Message></Error>`))
	}))
	defer srv.Close()
	cfg := Config{Provider: ProviderS3, Endpoint: srv.URL, Bucket: "images",
		AccessKeyID: "ak", SecretAccessKey: "sk", PathStyle: true}
	err := NewClient(cfg).TestConnection(context.Background())
	var statusErr *StatusError
	if !errors.As(err, &statusErr) || statusErr.Status != 403 || statusErr.Code != "AccessDenied" {
		t.Fatalf("err = %v, want 403 AccessDenied", err)
	}
	if strings.Contains(err.Error(), "sk") && !strings.Contains(err.Error(), "AccessDenied") {
		t.Fatalf("error leaks secret: %v", err)
	}
}
