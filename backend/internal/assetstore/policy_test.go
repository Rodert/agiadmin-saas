package assetstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCheckQuota(t *testing.T) {
	usage := Usage{Bytes: 900, Objects: 9}
	quota := Quota{MaxBytes: 1000, MaxObjects: 10}
	if err := CheckQuota(usage, quota, 100, 1); err != nil {
		t.Fatalf("at limit: %v", err)
	}
	if err := CheckQuota(usage, quota, 101, 0); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("bytes err = %v", err)
	}
	if err := CheckQuota(usage, quota, 0, 2); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("objects err = %v", err)
	}
	if err := CheckQuota(usage, Quota{}, 1<<40, 1<<20); err != nil {
		t.Fatalf("unlimited: %v", err)
	}
	if err := CheckQuota(usage, Quota{MaxBytes: -1}, 0, 0); err == nil {
		t.Fatal("negative quota accepted")
	}
}

func TestUsageAndPutWithQuota(t *testing.T) {
	local, err := NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	ts, _ := NewTenantStore(local, 5)
	quota := Quota{MaxBytes: 10, MaxObjects: 2}

	if _, err := PutWithQuota(ctx, ts, "images/a.png", strings.NewReader("12345"),
		PutOptions{Size: 5}, quota); err != nil {
		t.Fatal(err)
	}
	// 5 + 6 bytes exceeds the 10-byte quota: upload fails, nothing stored.
	if _, err := PutWithQuota(ctx, ts, "images/b.png", strings.NewReader("123456"),
		PutOptions{Size: 6}, quota); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("over quota err = %v", err)
	}
	if _, err := ts.Stat(ctx, "images/b.png"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rejected upload stored: %v", err)
	}
	// Overwriting with a larger object only charges the delta (5 -> 10 ok).
	if _, err := PutWithQuota(ctx, ts, "images/a.png", strings.NewReader("0123456789"),
		PutOptions{Size: 10}, quota); err != nil {
		t.Fatalf("overwrite delta: %v", err)
	}
	usage, err := UsageForTenant(ctx, local, 5)
	if err != nil || usage.Bytes != 10 || usage.Objects != 1 {
		t.Fatalf("usage = %+v %v", usage, err)
	}
	if _, err := PutWithQuota(ctx, ts, "images/c.png", strings.NewReader("x"),
		PutOptions{Size: -1}, quota); !errors.Is(err, ErrSizeMismatch) {
		t.Fatalf("unknown size err = %v", err)
	}
}

func TestRetentionPolicy(t *testing.T) {
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	for _, p := range []RetentionPolicy{RetentionForever, Retention7Days, Retention30Days, Retention90Days} {
		if err := p.Validate(); err != nil {
			t.Fatalf("%+v: %v", p, err)
		}
	}
	if err := (RetentionPolicy{Days: 14}).Validate(); !errors.Is(err, ErrInvalidRetention) {
		t.Fatalf("14 days err = %v", err)
	}
	old := Object{Key: "tenants/1/images/old.png", ModifiedAt: now.Add(-8 * 24 * time.Hour)}
	fresh := Object{Key: "tenants/1/images/new.png", ModifiedAt: now.Add(-6 * 24 * time.Hour)}
	unknown := Object{Key: "tenants/1/images/mystery.png"}
	if !Retention7Days.Expired(old, now) || Retention7Days.Expired(fresh, now) {
		t.Fatal("7-day expiry judgement wrong")
	}
	if Retention7Days.Expired(unknown, now) || RetentionForever.Expired(old, now) {
		t.Fatal("unknown-age / forever object must not expire")
	}
	if got := CleanupCandidates([]Object{old, fresh, unknown}, Retention7Days, now); len(got) != 1 {
		t.Fatalf("candidates = %+v", got)
	}
	expires, ok := Retention30Days.ExpiresAt(now)
	if !ok || !expires.Equal(now.Add(30*24*time.Hour)) {
		t.Fatalf("expires = %v %v", expires, ok)
	}
}

func TestCleanupTenant(t *testing.T) {
	root := t.TempDir()
	local, err := NewLocalStore(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	for _, name := range []string{"old.png", "new.png"} {
		if _, err := local.Put(ctx, "tenants/8/images/"+name, strings.NewReader("data"),
			PutOptions{Size: 4}); err != nil {
			t.Fatal(err)
		}
	}
	// Another tenant's old object must survive tenant 8's cleanup.
	if _, err := local.Put(ctx, "tenants/9/images/old.png", strings.NewReader("data"),
		PutOptions{Size: 4}); err != nil {
		t.Fatal(err)
	}
	oldTime := now.Add(-31 * 24 * time.Hour)
	for _, key := range []string{"tenants/8/images/old.png", "tenants/9/images/old.png"} {
		p := filepath.Join(root, filepath.FromSlash(key))
		if err := os.Chtimes(p, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
	}

	dry, err := CleanupTenant(ctx, local, 8, Retention30Days, now, true)
	if err != nil || dry.Scanned != 2 || dry.Expired != 1 || dry.Deleted != 0 || dry.BytesFreed != 4 {
		t.Fatalf("dry run = %+v %v", dry, err)
	}
	done, err := CleanupTenant(ctx, local, 8, Retention30Days, now, false)
	if err != nil || done.Deleted != 1 || done.BytesFreed != 4 {
		t.Fatalf("cleanup = %+v %v", done, err)
	}
	if _, err := local.Stat(ctx, "tenants/8/images/old.png"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired object remains: %v", err)
	}
	if _, err := local.Stat(ctx, "tenants/8/images/new.png"); err != nil {
		t.Fatalf("fresh object deleted: %v", err)
	}
	if _, err := local.Stat(ctx, "tenants/9/images/old.png"); err != nil {
		t.Fatalf("other tenant object deleted: %v", err)
	}
	if _, err := CleanupTenant(ctx, local, 8, RetentionPolicy{Days: 14}, now, false); !errors.Is(err, ErrInvalidRetention) {
		t.Fatalf("bad policy err = %v", err)
	}
}
