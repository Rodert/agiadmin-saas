package billing

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var adjustmentAmount = regexp.MustCompile(`^-?[0-9]{1,16}([.][0-9]{1,4})?$`)
var adjustmentRequest = regexp.MustCompile(`^[A-Za-z0-9._:-]{8,96}$`)

var ErrInsufficientBalance = errors.New("insufficient available points")

type PointEntry struct {
	ID             int64     `json:"id,string"`
	SourceType     string    `json:"source_type"`
	SourceNo       string    `json:"source_no"`
	EntryType      string    `json:"entry_type"`
	AvailableDelta string    `json:"available_delta"`
	AvailableAfter string    `json:"available_after"`
	FrozenDelta    string    `json:"frozen_delta"`
	FrozenAfter    string    `json:"frozen_after"`
	ActorType      string    `json:"actor_type"`
	Reason         string    `json:"reason"`
	CreatedAt      time.Time `json:"created_at"`
}

type PointHistoryPage struct {
	Items        []PointEntry `json:"items"`
	NextBeforeID string       `json:"next_before_id,omitempty"`
}

func UserPointHistory(ctx context.Context, db *gorm.DB, tenantID, userID, beforeID int64) (PointHistoryPage, error) {
	page := PointHistoryPage{Items: []PointEntry{}}
	query := db.WithContext(ctx).Table("point_log").
		Where("tenant_id=? AND account_type='user' AND account_id=?", tenantID, userID)
	if beforeID > 0 {
		query = query.Where("id<?", beforeID)
	}
	if err := query.Select("id,source_type,source_no,entry_type,available_delta,available_after,frozen_delta,frozen_after,actor_type,reason,created_at").
		Order("id DESC").Limit(51).Scan(&page.Items).Error; err != nil {
		return PointHistoryPage{}, err
	}
	if len(page.Items) > 50 {
		page.Items = page.Items[:50]
		page.NextBeforeID = strings.TrimSpace(strconv.FormatInt(page.Items[len(page.Items)-1].ID, 10))
	}
	return page, nil
}

type PointAdjustment struct {
	RequestNo string `json:"request_no"`
	Delta     string `json:"delta"`
	Reason    string `json:"reason"`
}

type PointAdjustmentResult struct {
	RequestNo       string `json:"request_no"`
	Delta           string `json:"delta"`
	AvailablePoints string `json:"available_points"`
}

// AdjustUserPoints records the authenticated operator with each adjustment.
func AdjustUserPoints(ctx context.Context, db *gorm.DB, tenantID, userID, adminID int64, actorType string, in PointAdjustment) (PointAdjustmentResult, error) {
	in.RequestNo = strings.TrimSpace(in.RequestNo)
	in.Delta = strings.TrimSpace(in.Delta)
	in.Reason = strings.TrimSpace(in.Reason)
	if tenantID <= 0 || userID <= 0 || adminID <= 0 || !adjustmentRequest.MatchString(in.RequestNo) ||
		!adjustmentAmount.MatchString(in.Delta) || !settlementPoints.MatchString(strings.TrimPrefix(in.Delta, "-")) ||
		utf8.RuneCountInString(in.Reason) == 0 || utf8.RuneCountInString(in.Reason) > 255 {
		return PointAdjustmentResult{}, ErrInput
	}
	delta := parsePoints(in.Delta).FloatString(4)
	if comparePoints(delta, "0") == 0 {
		return PointAdjustmentResult{}, ErrInput
	}
	result := PointAdjustmentResult{RequestNo: in.RequestNo, Delta: delta}
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user struct {
			Available string
			Frozen    string
		}
		if err := tx.Table("user").Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("available_points AS available,frozen_points AS frozen").
			Where("tenant_id=? AND id=? AND status='active'", tenantID, userID).Take(&user).Error; err != nil {
			return err
		}
		var prior struct {
			AvailableDelta string
			Reason         string
		}
		lookup := tx.Table("point_log").Select("available_delta,reason").
			Where("tenant_id=? AND account_type='user' AND account_id=? AND source_type='manual_adjustment' AND source_no=? AND entry_type='adjustment'", tenantID, userID, in.RequestNo).
			Take(&prior)
		if lookup.Error == nil {
			if comparePoints(prior.AvailableDelta, delta) != 0 || prior.Reason != in.Reason {
				return ErrConflict
			}
			result.AvailablePoints = user.Available
			return nil
		}
		if !errors.Is(lookup.Error, gorm.ErrRecordNotFound) {
			return lookup.Error
		}
		after := addPoints(user.Available, delta)
		if comparePoints(delta, "0") < 0 && comparePoints(after, "0") < 0 {
			return ErrInsufficientBalance
		}
		if err := tx.Exec(`INSERT INTO point_log
 (tenant_id,account_type,account_id,source_type,source_no,entry_type,
  available_before,available_delta,available_after,frozen_before,frozen_delta,frozen_after,
  actor_type,actor_id,reason)
 VALUES (?,'user',?,'manual_adjustment',?,'adjustment',?,?,?,?,'0',?,?,?,?)`,
			tenantID, userID, in.RequestNo, user.Available, delta, after, user.Frozen, user.Frozen, actorType, adminID, in.Reason).Error; err != nil {
			return err
		}
		if err := tx.Exec("UPDATE user SET available_points=? WHERE tenant_id=? AND id=?", after, tenantID, userID).Error; err != nil {
			return err
		}
		result.AvailablePoints = after
		return nil
	})
	return result, err
}
