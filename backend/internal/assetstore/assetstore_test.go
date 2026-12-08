package assetstore

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestTenantKeyAndParse(t *testing.T) {
	key, err := TenantKey(42, "images", "2026-12-08", "abc.png")
	if err != nil {
		t.Fatal(err)
	}
	if key != "tenants/42/images/2026-12-08/abc.png" {
		t.Fatalf("key = %q", key)
	}
	id, rest, err := ParseTenantKey(key)
	if err != nil || id != 42 || rest != "images/2026-12-08/abc.png" {
		t.Fatalf("parse = %d %q %v", id, rest, err)
	}
	if err := ValidateTenantKey(42, key); err != nil {
		t.Fatal(err)
	}
	if err := ValidateTenantKey(7, key); !errors.Is(err, ErrInvalidTenant) {
		t.Fatalf("cross-tenant err = %v", err)
	}
}

func TestInvalidKeys(t *testing.T) {
	for _, key := range []string{
		"", "/abs.png", "a//b.png", "a/../b.png", "../b.png", "a/./b.png",
		`a\b.png`, "a/b.png/", "tenants/0/images/x.png",
	} {
		if _, _, err := ParseTenantKey(key); err == nil {
			// tenants/0/... is a syntactically valid key but not a tenant key.
			if ValidateKey(key) == nil && !strings.HasPrefix(key, "tenants/0/") {
				t.Errorf("key %q accepted", key)
			}
		}
	}
	if _, err := TenantKey(0, "images", "x.png"); !errors.Is(err, ErrInvalidTenant) {
		t.Fatalf("tenant 0 err = %v", err)
	}
	if _, err := TenantKey(1, "Images!", "x.png"); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("category err = %v", err)
	}
	if _, err := TenantKey(1, "images", "..", "secret"); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("traversal err = %v", err)
	}
	if _, err := TenantKey(1, "images"); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("no name err = %v", err)
	}
}

func TestTenantStoreIsolation(t *testing.T) {
	local, err := NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	a, _ := NewTenantStore(local, 1)
	b, _ := NewTenantStore(local, 2)

	if _, err := a.Put(ctx, "images/x.png", strings.NewReader("aaa"), PutOptions{Size: 3}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Put(ctx, "images/x.png", strings.NewReader("bbbbb"), PutOptions{Size: 5}); err != nil {
		t.Fatal(err)
	}
	// Same relative key, different tenants: contents stay separate.
	rc, obj, err := a.Get(ctx, "images/x.png")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(rc)
	rc.Close()
	if string(data) != "aaa" || obj.Key != "tenants/1/images/x.png" {
		t.Fatalf("tenant a got %q key %q", data, obj.Key)
	}
	// Traversal and foreign-prefix attempts are rejected before storage.
	for _, rel := range []string{"../2/images/x.png", "images/../../2/images/x.png", "/tenants/2/images/x.png"} {
		if _, _, err := a.Get(ctx, rel); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("rel %q err = %v", rel, err)
		}
	}
	page, err := a.List(ctx, "", ListOptions{})
	if err != nil || len(page.Objects) != 1 || page.Objects[0].Key != "tenants/1/images/x.png" {
		t.Fatalf("list = %+v %v", page, err)
	}
	if _, err := NewTenantStore(local, 0); !errors.Is(err, ErrInvalidTenant) {
		t.Fatalf("tenant 0 err = %v", err)
	}
}

func TestNewFactoryRejectsUnknownDriver(t *testing.T) {
	if _, err := New(Config{Driver: "ftp"}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("err = %v", err)
	}
	store, err := New(Config{Driver: "local", LocalRoot: t.TempDir()})
	if err != nil || store == nil {
		t.Fatalf("local factory = %v %v", store, err)
	}
}
