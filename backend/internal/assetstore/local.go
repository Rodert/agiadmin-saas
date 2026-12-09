package assetstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// LocalStore is a filesystem-backed Store for development. Objects are files
// under root mirroring their key; content type and metadata live in JSON
// sidecars under root/.meta/. Writes go to a temp file in the target
// directory and are renamed into place, so readers never see partial data.
//
// It is not a production backend: List/usage scans are O(n), and there is
// no cross-process locking.
type LocalStore struct {
	root string
	mu   sync.Mutex
}

func NewLocalStore(root string) (*LocalStore, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("%w: local root is required", ErrInvalidConfig)
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o750); err != nil {
		return nil, err
	}
	return &LocalStore{root: abs}, nil
}

// path maps a key to a filesystem path and verifies it stays under root.
func (s *LocalStore) path(key string) (string, error) {
	if err := ValidateKey(key); err != nil {
		return "", err
	}
	if key == ".meta" || strings.HasPrefix(key, ".meta/") {
		return "", fmt.Errorf("%w: reserved prefix %q", ErrInvalidKey, key)
	}
	p := filepath.Join(s.root, filepath.FromSlash(key))
	rel, err := filepath.Rel(s.root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %q escapes root", ErrInvalidKey, key)
	}
	return p, nil
}

func (s *LocalStore) metaPath(key string) string {
	return filepath.Join(s.root, ".meta", filepath.FromSlash(key)+".json")
}

type localMeta struct {
	ContentType string            `json:"content_type,omitempty"`
	ETag        string            `json:"etag,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
}

func (s *LocalStore) readMeta(key string) localMeta {
	data, err := os.ReadFile(s.metaPath(key))
	if err != nil {
		return localMeta{}
	}
	var m localMeta
	if json.Unmarshal(data, &m) != nil {
		return localMeta{}
	}
	return m
}

func (s *LocalStore) object(key string, info fs.FileInfo) Object {
	m := s.readMeta(key)
	return Object{
		Key:         key,
		Size:        info.Size(),
		ContentType: m.ContentType,
		ETag:        m.ETag,
		ModifiedAt:  info.ModTime().UTC(),
		Metadata:    m.Metadata,
	}
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func (s *LocalStore) Put(ctx context.Context, key string, r io.Reader, opts PutOptions) (Object, error) {
	if r == nil {
		return Object{}, fmt.Errorf("%w: nil reader", ErrInvalidConfig)
	}
	if err := validatePutOptions(opts); err != nil {
		return Object{}, err
	}
	p, err := s.path(key)
	if err != nil {
		return Object{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return Object{}, err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return Object{}, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename

	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(tmp, hash), ctxReader{ctx, r})
	closeErr := tmp.Close()
	if copyErr != nil {
		return Object{}, copyErr
	}
	if closeErr != nil {
		return Object{}, closeErr
	}
	if opts.Size >= 0 && written != opts.Size {
		return Object{}, fmt.Errorf("%w: declared %d, wrote %d", ErrSizeMismatch, opts.Size, written)
	}
	if err := os.Rename(tmpName, p); err != nil {
		return Object{}, err
	}

	meta := localMeta{ContentType: opts.ContentType, ETag: hex.EncodeToString(hash.Sum(nil)), Metadata: opts.Metadata}
	if err := s.writeMeta(key, meta); err != nil {
		return Object{}, err
	}
	info, err := os.Stat(p)
	if err != nil {
		return Object{}, err
	}
	return s.object(key, info), nil
}

func (s *LocalStore) writeMeta(key string, meta localMeta) error {
	mp := s.metaPath(key)
	if err := os.MkdirAll(filepath.Dir(mp), 0o750); err != nil {
		return err
	}
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(mp), ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, mp)
}

func (s *LocalStore) Get(ctx context.Context, key string) (io.ReadCloser, Object, error) {
	p, err := s.path(key)
	if err != nil {
		return nil, Object{}, err
	}
	if err := ctx.Err(); err != nil {
		return nil, Object{}, err
	}
	f, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, Object{}, fmt.Errorf("%w: %q", ErrNotFound, key)
	}
	if err != nil {
		return nil, Object{}, err
	}
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		f.Close()
		if err != nil {
			return nil, Object{}, err
		}
		return nil, Object{}, fmt.Errorf("%w: %q", ErrNotFound, key)
	}
	return f, s.object(key, info), nil
}

func (s *LocalStore) Stat(ctx context.Context, key string) (Object, error) {
	p, err := s.path(key)
	if err != nil {
		return Object{}, err
	}
	if err := ctx.Err(); err != nil {
		return Object{}, err
	}
	info, err := os.Stat(p)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && info.IsDir()) {
		return Object{}, fmt.Errorf("%w: %q", ErrNotFound, key)
	}
	if err != nil {
		return Object{}, err
	}
	return s.object(key, info), nil
}

func (s *LocalStore) Delete(ctx context.Context, key string) error {
	p, err := s.path(key)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Remove(s.metaPath(key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (s *LocalStore) List(ctx context.Context, prefix string, opts ListOptions) (ListResult, error) {
	if err := validatePrefix(prefix); err != nil {
		return ListResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	var keys []string
	err := filepath.WalkDir(s.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, relErr := filepath.Rel(s.root, p)
		if relErr != nil {
			return relErr
		}
		if rel == "." {
			return nil
		}
		key := filepath.ToSlash(rel)
		if d.IsDir() {
			if key == ".meta" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".tmp-") {
			return nil
		}
		if strings.HasPrefix(key, prefix) && key > opts.ContinuationToken {
			keys = append(keys, key)
		}
		return nil
	})
	if err != nil {
		return ListResult{}, err
	}
	sort.Strings(keys)

	limit := normalizeLimit(opts.Limit)
	result := ListResult{}
	if len(keys) > limit {
		result.Truncated = true
		result.NextToken = keys[limit-1]
		keys = keys[:limit]
	}
	for _, key := range keys {
		info, err := os.Stat(filepath.Join(s.root, filepath.FromSlash(key)))
		if errors.Is(err, fs.ErrNotExist) {
			continue // deleted concurrently by another process
		}
		if err != nil {
			return ListResult{}, err
		}
		result.Objects = append(result.Objects, s.object(key, info))
	}
	return result, nil
}

var _ Store = (*LocalStore)(nil)
