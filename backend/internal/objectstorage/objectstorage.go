// Package objectstorage is a minimal S3-compatible object storage
// client (AWS Signature Version 4, header signing) covering exactly
// what tenant asset storage needs: PUT/HEAD/DELETE of single objects
// and a write-read-delete connection test. It works against
// Cloudflare R2 and the Alibaba Cloud OSS S3-compatible endpoint as
// well as plain S3, in virtual-hosted or path style.
//
// No vendor SDK is used on purpose: the surface is three verbs, and a
// hand-rolled SigV4 signer keeps the module dependency-free and easy
// to audit. Secrets are only ever used to derive the signing key;
// they never appear in URLs, headers, errors or logs.
package objectstorage

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Providers accepted in Config.Provider. All three speak the same S3
// API here; the value drives validation (R2 needs a public base URL
// because its S3 endpoint is not publicly readable) and UI hints.
const (
	ProviderR2  = "r2"
	ProviderOSS = "oss"
	ProviderS3  = "s3"
)

// DefaultRegion is used when Config.Region is empty. R2 requires
// "auto"; OSS tenants set their bucket region (e.g. cn-hangzhou).
const DefaultRegion = "auto"

var ErrNotConfigured = errors.New("object storage is not configured")

// Config is one tenant's object storage settings. SecretAccessKey is
// the plaintext secret; persistence layers store it encrypted and
// only hand the plaintext to this package in memory.
type Config struct {
	Provider        string `json:"provider"`
	Endpoint        string `json:"endpoint"`
	Bucket          string `json:"bucket"`
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"-"`
	PublicBaseURL   string `json:"public_base_url"`
	Region          string `json:"region"`
	PathStyle       bool   `json:"path_style"`
}

// Normalize trims whitespace, drops trailing slashes from URLs and
// fills the default region. It does not validate.
func (c Config) Normalize() Config {
	c.Provider = strings.ToLower(strings.TrimSpace(c.Provider))
	c.Endpoint = strings.TrimRight(strings.TrimSpace(c.Endpoint), "/")
	c.Bucket = strings.TrimSpace(c.Bucket)
	c.AccessKeyID = strings.TrimSpace(c.AccessKeyID)
	c.SecretAccessKey = strings.TrimSpace(c.SecretAccessKey)
	c.PublicBaseURL = strings.TrimRight(strings.TrimSpace(c.PublicBaseURL), "/")
	c.Region = strings.TrimSpace(c.Region)
	if c.Region == "" {
		c.Region = DefaultRegion
	}
	return c
}

// Validate reports why the config cannot be used, or nil. The message
// names the offending field only; it never contains a secret value.
func (c Config) Validate() error {
	c = c.Normalize()
	switch c.Provider {
	case ProviderR2, ProviderOSS, ProviderS3:
	default:
		return errors.New("provider must be one of r2, oss, s3")
	}
	if err := checkHTTPURL("endpoint", c.Endpoint); err != nil {
		return err
	}
	if c.Bucket == "" || len(c.Bucket) > 255 || strings.ContainsAny(c.Bucket, "/ \t") {
		return errors.New("bucket is required")
	}
	if c.AccessKeyID == "" {
		return errors.New("access_key_id is required")
	}
	if c.SecretAccessKey == "" {
		return errors.New("secret_access_key is required")
	}
	if c.PublicBaseURL != "" {
		if err := checkHTTPURL("public_base_url", c.PublicBaseURL); err != nil {
			return err
		}
	} else if c.Provider == ProviderR2 {
		// The R2 S3 endpoint never serves objects publicly; without a
		// public domain (custom domain or r2.dev) uploaded images
		// would have no readable URL.
		return errors.New("public_base_url is required for r2")
	}
	return nil
}

func checkHTTPURL(field, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s must be an http(s) URL", field)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%s must not contain credentials, query or fragment", field)
	}
	return nil
}

// Configured is the gate used before accepting work that must land in
// the tenant bucket: a complete, valid config or nothing.
func (c Config) Configured() bool { return c.Validate() == nil }

// PublicURL is the readable URL for an object key. An explicit
// PublicBaseURL wins; otherwise the URL is derived from the endpoint
// (virtual-hosted bucket host, or endpoint/bucket in path style),
// which is correct for public-read OSS/S3 buckets.
func (c Config) PublicURL(key string) string {
	c = c.Normalize()
	escaped := escapeKey(key)
	if c.PublicBaseURL != "" {
		return c.PublicBaseURL + "/" + escaped
	}
	u, err := url.Parse(c.Endpoint)
	if err != nil || u.Host == "" {
		return ""
	}
	if c.PathStyle {
		return c.Endpoint + "/" + c.Bucket + "/" + escaped
	}
	return u.Scheme + "://" + c.Bucket + "." + u.Host + strings.TrimRight(u.Path, "/") + "/" + escaped
}

// objectURL builds the S3 API URL for a key.
func (c Config) objectURL(key string) (*url.URL, error) {
	u, err := url.Parse(c.Endpoint)
	if err != nil || u.Host == "" {
		return nil, ErrNotConfigured
	}
	prefix := strings.TrimRight(u.Path, "/")
	escaped := escapeKey(key)
	if c.PathStyle {
		u.Path = prefix + "/" + c.Bucket + "/" + key
		u.RawPath = prefix + "/" + c.Bucket + "/" + escaped
	} else {
		u.Host = c.Bucket + "." + u.Host
		u.Path = prefix + "/" + key
		u.RawPath = prefix + "/" + escaped
	}
	u.RawQuery = ""
	u.Fragment = ""
	return u, nil
}

// escapeKey percent-encodes each path segment, keeping "/" separators.
func escapeKey(key string) string {
	parts := strings.Split(strings.TrimLeft(key, "/"), "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

// Client executes signed requests for one Config. The zero value of
// HTTPClient uses a default client with a bounded timeout.
type Client struct {
	Config     Config
	HTTPClient *http.Client
	// Now overrides the signing clock in tests.
	Now func() time.Time
}

func NewClient(cfg Config) *Client { return &Client{Config: cfg.Normalize()} }

func (cl *Client) httpClient() *http.Client {
	if cl.HTTPClient != nil {
		return cl.HTTPClient
	}
	return &http.Client{Timeout: 60 * time.Second}
}

func (cl *Client) now() time.Time {
	if cl.Now != nil {
		return cl.Now()
	}
	return time.Now()
}

// Upload PUTs data under key and returns its public URL.
func (cl *Client) Upload(ctx context.Context, key string, data []byte, contentType string) (string, error) {
	if err := cl.do(ctx, http.MethodPut, key, data, contentType); err != nil {
		return "", err
	}
	return cl.Config.PublicURL(key), nil
}

// Head reports whether the object exists.
func (cl *Client) Head(ctx context.Context, key string) (bool, error) {
	err := cl.do(ctx, http.MethodHead, key, nil, "")
	if err != nil {
		var statusErr *StatusError
		if errors.As(err, &statusErr) && statusErr.Status == http.StatusNotFound {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// Delete removes the object. Deleting a missing key is not an error
// in S3 semantics and is not treated as one here.
func (cl *Client) Delete(ctx context.Context, key string) error {
	return cl.do(ctx, http.MethodDelete, key, nil, "")
}

// TestConnection writes a small probe object and deletes it,
// proving credentials, bucket and both write and delete rights with
// exactly the object-level permissions real uploads need (an R2
// object-scoped token has no bucket-level HEAD/List rights, so the
// probe must not use them). The probe key is random so concurrent
// tests never collide.
func (cl *Client) TestConnection(ctx context.Context) error {
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	key := "agiadmin-connection-test/" + hex.EncodeToString(suffix[:]) + ".txt"
	if _, err := cl.Upload(ctx, key, []byte("agiadmin object storage connection test\n"), "text/plain"); err != nil {
		return err
	}
	return cl.Delete(ctx, key)
}

// StatusError is a non-2xx S3 response. Body is truncated and never
// contains request credentials (S3 error bodies carry codes/messages).
type StatusError struct {
	Status int
	// Code is the S3 error code parsed from the XML body
	// (e.g. SignatureDoesNotMatch, AccessDenied, NoSuchBucket).
	Code string
	Body string
}

func (e *StatusError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("object storage request failed with status %d (%s)", e.Status, e.Code)
	}
	if e.Body == "" {
		return fmt.Sprintf("object storage request failed with status %d", e.Status)
	}
	return fmt.Sprintf("object storage request failed with status %d: %s", e.Status, e.Body)
}

// parseErrorCode extracts <Code>...</Code> from an S3 XML error body.
func parseErrorCode(body string) string {
	start := strings.Index(body, "<Code>")
	end := strings.Index(body, "</Code>")
	if start < 0 || end <= start {
		return ""
	}
	return strings.TrimSpace(body[start+len("<Code>") : end])
}

func (cl *Client) do(ctx context.Context, method, key string, data []byte, contentType string) error {
	cfg := cl.Config.Normalize()
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrNotConfigured, err)
	}
	target, err := cfg.objectURL(key)
	if err != nil {
		return err
	}
	var body io.Reader
	if data != nil {
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return err
	}
	if data != nil {
		req.ContentLength = int64(len(data))
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	signRequest(req, cfg, data, cl.now())
	resp, err := cl.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	errBody := strings.TrimSpace(string(raw))
	return &StatusError{Status: resp.StatusCode, Code: parseErrorCode(errBody), Body: errBody}
}

// signRequest applies AWS Signature Version 4 header signing for the
// s3 service. Signed headers: content-type (when set), host,
// x-amz-content-sha256, x-amz-date.
func signRequest(req *http.Request, cfg Config, payload []byte, now time.Time) {
	now = now.UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	payloadHash := sha256Hex(payload)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	signed := []string{"host", "x-amz-content-sha256", "x-amz-date"}
	if req.Header.Get("Content-Type") != "" {
		signed = append([]string{"content-type"}, signed...)
	}
	var canonicalHeaders strings.Builder
	for _, name := range signed {
		// req.Host is empty for client requests; the Host header sent
		// on the wire is req.URL.Host, and that is what must be signed.
		value := req.URL.Host
		if name != "host" {
			value = strings.TrimSpace(req.Header.Get(name))
		}
		canonicalHeaders.WriteString(name + ":" + value + "\n")
	}
	canonicalURI := req.URL.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	canonicalRequest := strings.Join([]string{
		req.Method,
		canonicalURI,
		req.URL.RawQuery,
		canonicalHeaders.String(),
		strings.Join(signed, ";"),
		payloadHash,
	}, "\n")
	scope := dateStamp + "/" + cfg.Region + "/s3/aws4_request"
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")
	signingKey := hmacSHA256(
		hmacSHA256(
			hmacSHA256(
				hmacSHA256([]byte("AWS4"+cfg.SecretAccessKey), dateStamp),
				cfg.Region),
			"s3"),
		"aws4_request")
	signature := hex.EncodeToString(hmacSHA256(signingKey, stringToSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+cfg.AccessKeyID+"/"+scope+
		", SignedHeaders="+strings.Join(signed, ";")+", Signature="+signature)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}
