package assetstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

// Usage is a tenant's aggregated storage footprint, shown to the tenant and
// checked against its quota.
type Usage struct {
	Bytes   int64
	Objects int64
}

func (u *Usage) Add(obj Object) {
	u.Bytes += obj.Size
	u.Objects++
}

// Summarize aggregates a slice of objects (e.g. one List page).
func Summarize(objects []Object) Usage {
	var u Usage
	for _, obj := range objects {
		u.Add(obj)
	}
	return u
}

// UsageForTenant scans all of a tenant's objects. It is exact but O(n);
// persist per-tenant counters in the database once object counts grow, and
// use this scan only for reconciliation.
func UsageForTenant(ctx context.Context, store Store, tenantID int64) (Usage, error) {
	if tenantID <= 0 {
		return Usage{}, fmt.Errorf("%w: id %d", ErrInvalidTenant, tenantID)
	}
	var usage Usage
	token := ""
	for {
		page, err := store.List(ctx, TenantPrefix(tenantID), ListOptions{ContinuationToken: token})
		if err != nil {
			return Usage{}, err
		}
		for _, obj := range page.Objects {
			usage.Add(obj)
		}
		if !page.Truncated {
			return usage, nil
		}
		if page.NextToken == "" || page.NextToken == token {
			return Usage{}, errors.New("assetstore: list pagination did not advance")
		}
		token = page.NextToken
	}
}

// Quota limits one tenant. A zero field means unlimited for that dimension.
type Quota struct {
	MaxBytes   int64
	MaxObjects int64
}

func (q Quota) Validate() error {
	if q.MaxBytes < 0 || q.MaxObjects < 0 {
		return fmt.Errorf("%w: negative quota %+v", ErrQuotaExceeded, q)
	}
	return nil
}

// CheckQuota reports whether adding additionalBytes / additionalObjects to
// usage stays within quota. Deltas may be negative (overwrite with a
// smaller object, deletion). Exceeding either dimension returns
// ErrQuotaExceeded; per the design lock, uploads then fail and stay blocked
// until usage drops.
func CheckQuota(usage Usage, quota Quota, additionalBytes, additionalObjects int64) error {
	if err := quota.Validate(); err != nil {
		return err
	}
	if quota.MaxBytes > 0 && usage.Bytes+additionalBytes > quota.MaxBytes {
		return fmt.Errorf("%w: bytes %d+%d > %d", ErrQuotaExceeded, usage.Bytes, additionalBytes, quota.MaxBytes)
	}
	if quota.MaxObjects > 0 && usage.Objects+additionalObjects > quota.MaxObjects {
		return fmt.Errorf("%w: objects %d+%d > %d", ErrQuotaExceeded, usage.Objects, additionalObjects, quota.MaxObjects)
	}
	return nil
}

// PutWithQuota checks the tenant quota, then stores the object. opts.Size
// must be set (>= 0) so the check is meaningful; overwriting an existing
// key only charges the size delta.
//
// The check and the put are not atomic: concurrent uploads can jointly
// exceed the quota. Serialize per tenant (lock or DB reservation) where a
// hard limit is required.
func PutWithQuota(ctx context.Context, ts *TenantStore, rel string, r io.Reader, opts PutOptions, quota Quota) (Object, error) {
	if ts == nil {
		return Object{}, fmt.Errorf("%w: nil tenant store", ErrInvalidConfig)
	}
	if opts.Size < 0 {
		return Object{}, fmt.Errorf("%w: PutWithQuota requires opts.Size >= 0", ErrSizeMismatch)
	}
	key, err := ts.Key(rel)
	if err != nil {
		return Object{}, err
	}
	usage, err := UsageForTenant(ctx, ts.store, ts.tenantID)
	if err != nil {
		return Object{}, err
	}
	additionalBytes, additionalObjects := opts.Size, int64(1)
	if existing, err := ts.store.Stat(ctx, key); err == nil {
		additionalBytes -= existing.Size
		additionalObjects = 0
	} else if !errors.Is(err, ErrNotFound) {
		return Object{}, err
	}
	if err := CheckQuota(usage, quota, additionalBytes, additionalObjects); err != nil {
		return Object{}, err
	}
	return ts.Put(ctx, rel, r, opts)
}

// RetentionPolicy is a tenant-configured auto-cleanup period. Only the
// product presets are accepted: 0 keeps objects forever, otherwise 7, 30 or
// 90 days.
type RetentionPolicy struct {
	Days int
}

var (
	RetentionForever = RetentionPolicy{Days: 0}
	Retention7Days   = RetentionPolicy{Days: 7}
	Retention30Days  = RetentionPolicy{Days: 30}
	Retention90Days  = RetentionPolicy{Days: 90}
)

func (p RetentionPolicy) Validate() error {
	switch p.Days {
	case 0, 7, 30, 90:
		return nil
	default:
		return fmt.Errorf("%w: days %d, want 0, 7, 30 or 90", ErrInvalidRetention, p.Days)
	}
}

// ExpiresAt returns when an object created/modified at t becomes eligible
// for cleanup. ok is false for RetentionForever.
func (p RetentionPolicy) ExpiresAt(t time.Time) (expires time.Time, ok bool) {
	if p.Days == 0 {
		return time.Time{}, false
	}
	return t.Add(time.Duration(p.Days) * 24 * time.Hour), true
}

// Expired reports whether obj is eligible for cleanup at now, based on its
// ModifiedAt. Objects with an unknown ModifiedAt are never expired, so a
// metadata gap cannot delete data.
func (p RetentionPolicy) Expired(obj Object, now time.Time) bool {
	if p.Validate() != nil || obj.ModifiedAt.IsZero() {
		return false
	}
	expires, ok := p.ExpiresAt(obj.ModifiedAt)
	return ok && !now.Before(expires)
}

// CleanupCandidates filters objects down to those expired under p at now.
func CleanupCandidates(objects []Object, p RetentionPolicy, now time.Time) []Object {
	var out []Object
	for _, obj := range objects {
		if p.Expired(obj, now) {
			out = append(out, obj)
		}
	}
	return out
}

type CleanupResult struct {
	Scanned    int
	Expired    int
	Deleted    int
	BytesFreed int64
	DryRun     bool
}

// CleanupTenant deletes (or, with dryRun, only counts) a tenant's expired
// objects. It pages through the tenant prefix first and deletes afterwards,
// so deletions cannot disturb pagination. Intended for a scheduled job.
func CleanupTenant(ctx context.Context, store Store, tenantID int64, p RetentionPolicy, now time.Time, dryRun bool) (CleanupResult, error) {
	if err := p.Validate(); err != nil {
		return CleanupResult{}, err
	}
	if tenantID <= 0 {
		return CleanupResult{}, fmt.Errorf("%w: id %d", ErrInvalidTenant, tenantID)
	}
	result := CleanupResult{DryRun: dryRun}
	var expired []Object
	token := ""
	for {
		page, err := store.List(ctx, TenantPrefix(tenantID), ListOptions{ContinuationToken: token})
		if err != nil {
			return result, err
		}
		result.Scanned += len(page.Objects)
		expired = append(expired, CleanupCandidates(page.Objects, p, now)...)
		if !page.Truncated {
			break
		}
		if page.NextToken == "" || page.NextToken == token {
			return result, errors.New("assetstore: list pagination did not advance")
		}
		token = page.NextToken
	}
	result.Expired = len(expired)
	for _, obj := range expired {
		if err := ValidateTenantKey(tenantID, obj.Key); err != nil {
			return result, err // never delete outside the tenant prefix
		}
		if dryRun {
			result.BytesFreed += obj.Size
			continue
		}
		if err := store.Delete(ctx, obj.Key); err != nil {
			return result, err
		}
		result.Deleted++
		result.BytesFreed += obj.Size
	}
	return result, nil
}
