package objectstorage

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// MaxOutputBytes bounds one generated asset held in memory between
// the upstream response and the tenant bucket upload.
const MaxOutputBytes = 32 << 20

// DecodeDataURL decodes a base64 (or percent-encoded) data URL as
// returned by image upstreams that answer with b64_json instead of a
// hosted URL. It returns the bytes and the declared media type.
func DecodeDataURL(raw string) ([]byte, string, error) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(raw), "data:")
	if !ok {
		return nil, "", errors.New("not a data URL")
	}
	meta, encoded, ok := strings.Cut(rest, ",")
	if !ok {
		return nil, "", errors.New("malformed data URL")
	}
	mediaType := "application/octet-stream"
	isBase64 := false
	for i, part := range strings.Split(meta, ";") {
		part = strings.TrimSpace(part)
		switch {
		case i == 0 && part != "":
			mediaType = part
		case strings.EqualFold(part, "base64"):
			isBase64 = true
		}
	}
	if isBase64 {
		// Upstreams occasionally wrap or pad inconsistently; accept
		// both standard alphabets with or without padding.
		compact := strings.Join(strings.Fields(encoded), "")
		for _, encoding := range []*base64.Encoding{
			base64.StdEncoding, base64.RawStdEncoding,
			base64.URLEncoding, base64.RawURLEncoding,
		} {
			if data, err := encoding.DecodeString(compact); err == nil {
				if len(data) > MaxOutputBytes {
					return nil, "", fmt.Errorf("data URL exceeds %d bytes", MaxOutputBytes)
				}
				return data, mediaType, nil
			}
		}
		return nil, "", errors.New("invalid base64 in data URL")
	}
	decoded, err := url.PathUnescape(encoded)
	if err != nil {
		return nil, "", errors.New("invalid percent-encoding in data URL")
	}
	if len(decoded) > MaxOutputBytes {
		return nil, "", fmt.Errorf("data URL exceeds %d bytes", MaxOutputBytes)
	}
	return []byte(decoded), mediaType, nil
}

// FetchOutput materializes one upstream output reference into bytes:
// data URLs are decoded locally, http(s) URLs are downloaded with a
// size bound. Any other scheme is rejected so a provider placeholder
// can never be persisted as if it were an image.
func FetchOutput(ctx context.Context, raw string) ([]byte, string, error) {
	return fetchOutput(ctx, raw, nil)
}

func fetchOutput(ctx context.Context, raw string, client *http.Client) ([]byte, string, error) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "data:") {
		return DecodeDataURL(raw)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, "", fmt.Errorf("unsupported output URL scheme in %q", truncate(raw))
	}
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return nil, "", fmt.Errorf("downloading output failed with status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxOutputBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > MaxOutputBytes {
		return nil, "", fmt.Errorf("output exceeds %d bytes", MaxOutputBytes)
	}
	if len(data) == 0 {
		return nil, "", errors.New("output download returned no bytes")
	}
	contentType := resp.Header.Get("Content-Type")
	if parsed, _, err := mime.ParseMediaType(contentType); err == nil && parsed != "" {
		contentType = parsed
	} else {
		contentType = http.DetectContentType(data)
	}
	return data, contentType, nil
}

func truncate(value string) string {
	if len(value) > 64 {
		return value[:64] + "..."
	}
	return value
}

// ExtensionForContentType picks the object key suffix for an image
// media type, defaulting to bin for anything unrecognized.
func ExtensionForContentType(contentType string) string {
	switch strings.ToLower(strings.TrimSpace(contentType)) {
	case "image/png":
		return "png"
	case "image/jpeg":
		return "jpg"
	case "image/webp":
		return "webp"
	case "image/gif":
		return "gif"
	case "image/avif":
		return "avif"
	default:
		return "bin"
	}
}
