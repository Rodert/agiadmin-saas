package assetstore

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// S3Config configures an S3-compatible endpoint (AWS S3, Aliyun OSS S3
// compatibility, MinIO, ...). Credentials come from deployment config /
// environment only; never hard-code real secrets.
type S3Config struct {
	Endpoint        string // e.g. https://oss-cn-hangzhou.aliyuncs.com
	Region          string // e.g. cn-hangzhou; defaults to us-east-1
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string // optional, for temporary credentials
	UsePathStyle    bool   // true: endpoint/bucket/key; false: bucket.endpoint/key
	HTTPClient      *http.Client
}

func (c S3Config) validate() error {
	u, err := url.Parse(c.Endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%w: endpoint %q", ErrInvalidConfig, c.Endpoint)
	}
	if u.Path != "" && u.Path != "/" {
		return fmt.Errorf("%w: endpoint must not contain a path", ErrInvalidConfig)
	}
	if c.Bucket == "" || strings.ContainsAny(c.Bucket, "/ \t") {
		return fmt.Errorf("%w: bucket %q", ErrInvalidConfig, c.Bucket)
	}
	if c.AccessKeyID == "" || c.SecretAccessKey == "" {
		return fmt.Errorf("%w: access key id and secret are required", ErrInvalidConfig)
	}
	return nil
}

// S3ConfigFromEnv reads ASSETSTORE_S3_* variables. It returns the config
// even when incomplete; NewS3Store validates it.
func S3ConfigFromEnv() S3Config {
	return S3Config{
		Endpoint:        os.Getenv("ASSETSTORE_S3_ENDPOINT"),
		Region:          os.Getenv("ASSETSTORE_S3_REGION"),
		Bucket:          os.Getenv("ASSETSTORE_S3_BUCKET"),
		AccessKeyID:     os.Getenv("ASSETSTORE_S3_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("ASSETSTORE_S3_SECRET_ACCESS_KEY"),
		SessionToken:    os.Getenv("ASSETSTORE_S3_SESSION_TOKEN"),
		UsePathStyle:    os.Getenv("ASSETSTORE_S3_PATH_STYLE") == "true",
	}
}

// S3Error is a non-2xx response from the endpoint.
type S3Error struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *S3Error) Error() string {
	return fmt.Sprintf("assetstore: s3 status %d %s: %s", e.StatusCode, e.Code, e.Message)
}

// S3Store implements Store over the S3 REST API with SigV4 signing using
// only the standard library.
//
// Limitation: Put buffers the whole body in memory to compute the payload
// hash. That fits generated images; add multipart upload before storing
// large files.
type S3Store struct {
	cfg    S3Config
	client *http.Client
	now    func() time.Time
}

func NewS3Store(cfg S3Config) (*S3Store, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if cfg.Region == "" {
		cfg.Region = "us-east-1"
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	return &S3Store{cfg: cfg, client: client, now: time.Now}, nil
}

// objectURL builds the request URL. The returned path is already escaped;
// signing re-derives the canonical URI from it.
func (s *S3Store) objectURL(key string, query url.Values) string {
	base, _ := url.Parse(s.cfg.Endpoint)
	var rawPath string
	if s.cfg.UsePathStyle {
		rawPath = "/" + uriEncode(s.cfg.Bucket, false) + "/" + uriEncode(key, true)
	} else {
		base.Host = s.cfg.Bucket + "." + base.Host
		rawPath = "/" + uriEncode(key, true)
	}
	u := &url.URL{Scheme: base.Scheme, Host: base.Host, RawPath: rawPath, Path: mustUnescape(rawPath)}
	if len(query) > 0 {
		u.RawQuery = query.Encode()
	}
	return u.String()
}

func mustUnescape(p string) string {
	v, err := url.PathUnescape(p)
	if err != nil {
		return p
	}
	return v
}

// uriEncode percent-encodes per RFC 3986 unreserved set, as SigV4 requires.
// Slashes are preserved only when keepSlash is set (object keys).
func uriEncode(s string, keepSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9',
			c == '-', c == '_', c == '.', c == '~':
			b.WriteByte(c)
		case c == '/' && keepSlash:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func hmacSHA256(key, data []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(data)
	return h.Sum(nil)
}

// sign applies SigV4 to req. payloadHash is the hex SHA-256 of the body.
func (s *S3Store) sign(req *http.Request, payloadHash string) {
	now := s.now().UTC()
	amzDate := now.Format("20060102T150405Z")
	date := now.Format("20060102")
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	if s.cfg.SessionToken != "" {
		req.Header.Set("X-Amz-Security-Token", s.cfg.SessionToken)
	}

	// Canonical headers: host plus every x-amz-* and content-type header.
	headers := map[string]string{"host": req.URL.Host}
	for name, values := range req.Header {
		lower := strings.ToLower(name)
		if strings.HasPrefix(lower, "x-amz-") || lower == "content-type" {
			headers[lower] = strings.Join(values, ",")
		}
	}
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	var canonicalHeaders strings.Builder
	for _, name := range names {
		canonicalHeaders.WriteString(name + ":" + strings.TrimSpace(headers[name]) + "\n")
	}
	signedHeaders := strings.Join(names, ";")

	canonicalURI := req.URL.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	var canonicalQuery strings.Builder
	if q := req.URL.Query(); len(q) > 0 {
		keys := make([]string, 0, len(q))
		for k := range q {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for i, k := range keys {
			if i > 0 {
				canonicalQuery.WriteByte('&')
			}
			canonicalQuery.WriteString(uriEncode(k, false) + "=" + uriEncode(q.Get(k), false))
		}
	}

	canonicalRequest := strings.Join([]string{
		req.Method, canonicalURI, canonicalQuery.String(),
		canonicalHeaders.String(), signedHeaders, payloadHash,
	}, "\n")
	scope := date + "/" + s.cfg.Region + "/s3/aws4_request"
	canonicalHash := sha256.Sum256([]byte(canonicalRequest))
	stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(canonicalHash[:])

	kDate := hmacSHA256([]byte("AWS4"+s.cfg.SecretAccessKey), []byte(date))
	kRegion := hmacSHA256(kDate, []byte(s.cfg.Region))
	kService := hmacSHA256(kRegion, []byte("s3"))
	kSigning := hmacSHA256(kService, []byte("aws4_request"))
	signature := hex.EncodeToString(hmacSHA256(kSigning, []byte(stringToSign)))

	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+s.cfg.AccessKeyID+"/"+scope+
		", SignedHeaders="+signedHeaders+", Signature="+signature)
}

func emptyHash() string {
	sum := sha256.Sum256(nil)
	return hex.EncodeToString(sum[:])
}

func (s *S3Store) do(req *http.Request, payloadHash string) (*http.Response, error) {
	s.sign(req, payloadHash)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp, nil
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	s3Err := &S3Error{StatusCode: resp.StatusCode}
	var parsed struct {
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
	}
	if xml.Unmarshal(body, &parsed) == nil {
		s3Err.Code, s3Err.Message = parsed.Code, parsed.Message
	}
	if resp.StatusCode == http.StatusNotFound || s3Err.Code == "NoSuchKey" {
		return nil, fmt.Errorf("%w: %v", ErrNotFound, s3Err)
	}
	return nil, s3Err
}

func objectFromHeaders(key string, h http.Header) Object {
	obj := Object{
		Key:         key,
		ContentType: h.Get("Content-Type"),
		ETag:        strings.Trim(h.Get("ETag"), `"`),
		Metadata:    map[string]string{},
	}
	if n, err := strconv.ParseInt(h.Get("Content-Length"), 10, 64); err == nil {
		obj.Size = n
	}
	if t, err := http.ParseTime(h.Get("Last-Modified")); err == nil {
		obj.ModifiedAt = t.UTC()
	}
	for name, values := range h {
		if strings.HasPrefix(strings.ToLower(name), "x-amz-meta-") && len(values) > 0 {
			obj.Metadata[strings.ToLower(name[len("x-amz-meta-"):])] = values[0]
		}
	}
	if len(obj.Metadata) == 0 {
		obj.Metadata = nil
	}
	return obj
}

func (s *S3Store) Put(ctx context.Context, key string, r io.Reader, opts PutOptions) (Object, error) {
	if r == nil {
		return Object{}, fmt.Errorf("%w: nil reader", ErrInvalidConfig)
	}
	if err := ValidateKey(key); err != nil {
		return Object{}, err
	}
	if err := validatePutOptions(opts); err != nil {
		return Object{}, err
	}
	body, err := io.ReadAll(ctxReader{ctx, r})
	if err != nil {
		return Object{}, err
	}
	if opts.Size >= 0 && int64(len(body)) != opts.Size {
		return Object{}, fmt.Errorf("%w: declared %d, read %d", ErrSizeMismatch, opts.Size, len(body))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, s.objectURL(key, nil), bytes.NewReader(body))
	if err != nil {
		return Object{}, err
	}
	req.ContentLength = int64(len(body))
	if opts.ContentType != "" {
		req.Header.Set("Content-Type", opts.ContentType)
	}
	for k, v := range opts.Metadata {
		req.Header.Set("X-Amz-Meta-"+k, v)
	}
	sum := sha256.Sum256(body)
	resp, err := s.do(req, hex.EncodeToString(sum[:]))
	if err != nil {
		return Object{}, err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	obj := objectFromHeaders(key, resp.Header)
	obj.Size = int64(len(body))
	obj.ContentType = opts.ContentType
	obj.Metadata = opts.Metadata
	obj.ModifiedAt = s.now().UTC()
	return obj, nil
}

func (s *S3Store) Get(ctx context.Context, key string) (io.ReadCloser, Object, error) {
	if err := ValidateKey(key); err != nil {
		return nil, Object{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.objectURL(key, nil), nil)
	if err != nil {
		return nil, Object{}, err
	}
	resp, err := s.do(req, emptyHash())
	if err != nil {
		return nil, Object{}, err
	}
	return resp.Body, objectFromHeaders(key, resp.Header), nil
}

func (s *S3Store) Stat(ctx context.Context, key string) (Object, error) {
	if err := ValidateKey(key); err != nil {
		return Object{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, s.objectURL(key, nil), nil)
	if err != nil {
		return Object{}, err
	}
	resp, err := s.do(req, emptyHash())
	if err != nil {
		return Object{}, err
	}
	defer resp.Body.Close()
	return objectFromHeaders(key, resp.Header), nil
}

func (s *S3Store) Delete(ctx context.Context, key string) error {
	if err := ValidateKey(key); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, s.objectURL(key, nil), nil)
	if err != nil {
		return err
	}
	resp, err := s.do(req, emptyHash())
	if errors.Is(err, ErrNotFound) {
		return nil // idempotent
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	return nil
}

type listBucketResult struct {
	IsTruncated           bool   `xml:"IsTruncated"`
	NextContinuationToken string `xml:"NextContinuationToken"`
	Contents              []struct {
		Key          string    `xml:"Key"`
		Size         int64     `xml:"Size"`
		ETag         string    `xml:"ETag"`
		LastModified time.Time `xml:"LastModified"`
	} `xml:"Contents"`
}

func (s *S3Store) List(ctx context.Context, prefix string, opts ListOptions) (ListResult, error) {
	if err := validatePrefix(prefix); err != nil {
		return ListResult{}, err
	}
	query := url.Values{
		"list-type": {"2"},
		"max-keys":  {strconv.Itoa(normalizeLimit(opts.Limit))},
	}
	if prefix != "" {
		query.Set("prefix", prefix)
	}
	if opts.ContinuationToken != "" {
		query.Set("continuation-token", opts.ContinuationToken)
	}
	// ListObjectsV2 addresses the bucket itself.
	var listURL string
	if s.cfg.UsePathStyle {
		listURL = s.objectURL("", query) // path-style bucket URL: /bucket/
	} else {
		base, _ := url.Parse(s.cfg.Endpoint)
		u := &url.URL{Scheme: base.Scheme, Host: s.cfg.Bucket + "." + base.Host, Path: "/", RawQuery: query.Encode()}
		listURL = u.String()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
	if err != nil {
		return ListResult{}, err
	}
	resp, err := s.do(req, emptyHash())
	if err != nil {
		return ListResult{}, err
	}
	defer resp.Body.Close()
	var parsed listBucketResult
	if err := xml.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return ListResult{}, fmt.Errorf("assetstore: decode list response: %w", err)
	}
	result := ListResult{Truncated: parsed.IsTruncated, NextToken: parsed.NextContinuationToken}
	for _, item := range parsed.Contents {
		result.Objects = append(result.Objects, Object{
			Key:        item.Key,
			Size:       item.Size,
			ETag:       strings.Trim(item.ETag, `"`),
			ModifiedAt: item.LastModified.UTC(),
		})
	}
	return result, nil
}

var _ Store = (*S3Store)(nil)
