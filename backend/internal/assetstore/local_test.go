package assetstore

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestLocalRoundTrip(t *testing.T) {
	store, err := NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	key := "tenants/9/images/a.png"

	obj, err := store.Put(ctx, key, strings.NewReader("hello"), PutOptions{
		ContentType: "image/png", Size: 5, Metadata: map[string]string{"source": "task-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if obj.Size != 5 || obj.ContentType != "image/png" || obj.ETag == "" || obj.Metadata["source"] != "task-1" {
		t.Fatalf("put object = %+v", obj)
	}
	stat, err := store.Stat(ctx, key)
	if err != nil || stat.Size != 5 || stat.ETag != obj.ETag || stat.ModifiedAt.IsZero() {
		t.Fatalf("stat = %+v %v", stat, err)
	}
	rc, _, err := store.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(rc)
	rc.Close()
	if string(data) != "hello" {
		t.Fatalf("data = %q", data)
	}

	// Overwrite replaces content and metadata.
	if _, err := store.Put(ctx, key, strings.NewReader("hi"), PutOptions{Size: -1}); err != nil {
		t.Fatal(err)
	}
	stat, _ = store.Stat(ctx, key)
	if stat.Size != 2 || stat.ContentType != "" {
		t.Fatalf("after overwrite = %+v", stat)
	}

	if err := store.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, key); err != nil { // idempotent
		t.Fatalf("second delete: %v", err)
	}
	if _, err := store.Stat(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stat deleted err = %v", err)
	}
	if _, _, err := store.Get(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get deleted err = %v", err)
	}
}

func TestLocalRejectsBadInput(t *testing.T) {
	store, err := NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := store.Put(ctx, "../escape.txt", strings.NewReader("x"), PutOptions{Size: 1}); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("escape err = %v", err)
	}
	if _, err := store.Put(ctx, ".meta/tenants/1/x", strings.NewReader("x"), PutOptions{Size: 1}); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("reserved err = %v", err)
	}
	if _, err := store.Put(ctx, "tenants/1/images/x.png", strings.NewReader("abc"), PutOptions{Size: 9}); !errors.Is(err, ErrSizeMismatch) {
		t.Fatalf("size err = %v", err)
	}
	// Failed put leaves nothing behind.
	if _, err := store.Stat(ctx, "tenants/1/images/x.png"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("partial object err = %v", err)
	}
	if _, err := store.Put(ctx, "tenants/1/images/x.png", strings.NewReader("a"),
		PutOptions{Size: 1, Metadata: map[string]string{"Bad Key": "v"}}); !errors.Is(err, ErrInvalidMetadata) {
		t.Fatalf("metadata err = %v", err)
	}
	if _, err := NewLocalStore(""); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("empty root err = %v", err)
	}
}

func TestLocalListPagination(t *testing.T) {
	store, err := NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, name := range []string{"c.png", "a.png", "b.png"} {
		if _, err := store.Put(ctx, "tenants/3/images/"+name, strings.NewReader(name), PutOptions{Size: 5}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Put(ctx, "tenants/4/images/z.png", strings.NewReader("z"), PutOptions{Size: 1}); err != nil {
		t.Fatal(err)
	}

	page1, err := store.List(ctx, TenantPrefix(3), ListOptions{Limit: 2})
	if err != nil || len(page1.Objects) != 2 || !page1.Truncated || page1.NextToken == "" {
		t.Fatalf("page1 = %+v %v", page1, err)
	}
	if page1.Objects[0].Key != "tenants/3/images/a.png" {
		t.Fatalf("order = %q", page1.Objects[0].Key)
	}
	page2, err := store.List(ctx, TenantPrefix(3), ListOptions{Limit: 2, ContinuationToken: page1.NextToken})
	if err != nil || len(page2.Objects) != 1 || page2.Truncated {
		t.Fatalf("page2 = %+v %v", page2, err)
	}
	// Sidecar metadata files never appear as objects.
	all, err := store.List(ctx, "", ListOptions{})
	if err != nil || len(all.Objects) != 4 {
		t.Fatalf("all = %+v %v", all, err)
	}
}
