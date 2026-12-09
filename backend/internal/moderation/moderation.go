// Package moderation is the platform content-review gate shared by the
// chat and image-generation entry points.
//
// It is independent and low-coupled: it owns two tables
// (moderation_word, moderation_block_log), imports no other internal
// package, and callers only depend on Service.Check. The built-in
// check is a platform-managed dictionary (seeded by migration,
// maintained from the platform admin console); a third-party review
// service can be plugged in later through Provider without touching
// callers — dictionary first, then the external provider, either one
// blocking rejects the request.
//
// Check must run before any points are frozen or charged: a hit
// rejects the request outright (no generation, no billing) and writes
// one block-log row (tenant/user/matched word/scene/time; the full
// prompt text is never stored). A dictionary lookup failure is
// returned as an error so callers fail closed instead of letting
// unreviewed content through.
package moderation

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"

	"gorm.io/gorm"
)

// Scenes recorded in the block log.
const (
	SceneChat  = "chat"
	SceneImage = "image"
)

// Word statuses.
const (
	StatusActive   = "active"
	StatusDisabled = "disabled"
)

var ErrInput = errors.New("invalid moderation input")

// Result is the outcome of one Check. When Blocked is true, Reason is
// the user-facing rejection reason; Word/Category identify the hit
// for the block log and admin console (not shown to end users).
type Result struct {
	Blocked  bool   `json:"blocked"`
	Word     string `json:"word,omitempty"`
	Category string `json:"category,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// BlockedError lets entry points map a hit to a content_blocked
// response without re-checking.
type BlockedError struct{ Result Result }

func (e *BlockedError) Error() string { return e.Result.Reason }

// Provider is the reserved seam for a third-party review service
// (e.g. a cloud text-moderation API). Implementations return
// Blocked=true with a Reason to reject; an error fails the request
// closed. The provider must not write the block log — Service does.
type Provider interface {
	Check(ctx context.Context, tenantID, userID int64, scene, text string) (Result, error)
}

// Service is the moderation gate. External may be nil (dictionary
// only, the current deployment).
type Service struct {
	DB       *gorm.DB
	External Provider
}

func New(db *gorm.DB) *Service { return &Service{DB: db} }

func reasonFor(category string) string {
	if category != "" && category != "general" {
		return "内容包含违规信息（" + category + "），已被拦截，请修改后重试"
	}
	return "内容包含违规信息，已被拦截，请修改后重试"
}

// Check reviews text for one tenant user in one scene ("chat" or
// "image"). A hit writes a block-log row and returns Blocked=true
// with the rejection reason; callers must reject before freezing or
// charging points. Clean text returns Blocked=false.
func (s *Service) Check(ctx context.Context, tenantID, userID int64, scene, text string) (Result, error) {
	if strings.TrimSpace(text) == "" {
		return Result{}, nil
	}
	var words []struct {
		Word     string
		Category string
	}
	if err := s.DB.WithContext(ctx).Table("moderation_word").
		Select("word,category").Where("status=?", StatusActive).
		Order("CHAR_LENGTH(word) DESC,id").Scan(&words).Error; err != nil {
		return Result{}, err
	}
	if result, hit := matchWords(words, text); hit {
		return s.block(ctx, tenantID, userID, scene, result)
	}
	if s.External != nil {
		result, err := s.External.Check(ctx, tenantID, userID, scene, text)
		if err != nil {
			return Result{}, err
		}
		if result.Blocked {
			if result.Reason == "" {
				result.Reason = reasonFor(result.Category)
			}
			return s.block(ctx, tenantID, userID, scene, result)
		}
	}
	return Result{}, nil
}

func (s *Service) block(ctx context.Context, tenantID, userID int64, scene string, result Result) (Result, error) {
	if err := s.DB.WithContext(ctx).Exec(
		`INSERT INTO moderation_block_log (tenant_id,user_id,scene,matched_word,category,reason) VALUES (?,?,?,?,?,?)`,
		tenantID, userID, scene, result.Word, result.Category, result.Reason).Error; err != nil {
		return Result{}, err
	}
	return result, nil
}

// matchWords returns the first dictionary hit in text. Words arrive
// longest-first so the most specific entry is the one logged.
func matchWords(words []struct {
	Word     string
	Category string
}, text string) (Result, bool) {
	normalized := normalize(text)
	for _, w := range words {
		if needle := normalize(w.Word); needle != "" && strings.Contains(normalized, needle) {
			return Result{Blocked: true, Word: w.Word, Category: w.Category, Reason: reasonFor(w.Category)}, true
		}
	}
	return Result{}, false
}

// normalize lowercases and drops whitespace/punctuation so spaced or
// punctuated evasions ("赌 博 网 站", "赌-博-网-站") still match.
func normalize(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// Word is one dictionary entry as shown in the platform console.
type Word struct {
	ID        int64     `json:"id"`
	Word      string    `json:"word"`
	Category  string    `json:"category"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// BlockLog is one interception record joined with tenant/user labels.
type BlockLog struct {
	ID          int64     `json:"id"`
	TenantID    int64     `json:"tenant_id"`
	TenantSN    string    `json:"tenant_sn"`
	TenantName  string    `json:"tenant_name"`
	UserID      int64     `json:"user_id"`
	UserAccount string    `json:"user_account"`
	Scene       string    `json:"scene"`
	MatchedWord string    `json:"matched_word"`
	Category    string    `json:"category"`
	Reason      string    `json:"reason"`
	CreatedAt   time.Time `json:"created_at"`
}

type Page[T any] struct {
	Items    []T   `json:"items"`
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"page_size"`
}

func pageBounds(page, pageSize int) (int, int) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 200 {
		pageSize = 20
	}
	return page, pageSize
}

type WordQuery struct {
	Search   string
	Status   string
	Page     int
	PageSize int
}

func (s *Service) ListWords(ctx context.Context, q WordQuery) (Page[Word], error) {
	if q.Status != "" && q.Status != StatusActive && q.Status != StatusDisabled {
		return Page[Word]{}, ErrInput
	}
	page, size := pageBounds(q.Page, q.PageSize)
	query := s.DB.WithContext(ctx).Table("moderation_word")
	if q.Search != "" {
		query = query.Where("word LIKE ?", "%"+q.Search+"%")
	}
	if q.Status != "" {
		query = query.Where("status=?", q.Status)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return Page[Word]{}, err
	}
	items := []Word{}
	err := query.Select("id,word,category,status,created_at,updated_at").
		Order("id DESC").Limit(size).Offset((page - 1) * size).Scan(&items).Error
	return Page[Word]{Items: items, Total: total, Page: page, PageSize: size}, err
}

func validWord(word, category string) (string, string, error) {
	word = strings.TrimSpace(word)
	category = strings.TrimSpace(category)
	if word == "" || len([]rune(word)) > 120 || normalize(word) == "" {
		return "", "", ErrInput
	}
	if category == "" {
		category = "general"
	}
	if len([]rune(category)) > 32 {
		return "", "", ErrInput
	}
	return word, category, nil
}

// CreateWord adds one enabled dictionary entry. A duplicate word
// surfaces as the database unique-key error (409 at the HTTP layer).
func (s *Service) CreateWord(ctx context.Context, word, category string) (Word, error) {
	word, category, err := validWord(word, category)
	if err != nil {
		return Word{}, err
	}
	if err := s.DB.WithContext(ctx).Exec(
		`INSERT INTO moderation_word (word,category,status) VALUES (?,?,?)`,
		word, category, StatusActive).Error; err != nil {
		return Word{}, err
	}
	var item Word
	err = s.DB.WithContext(ctx).Table("moderation_word").
		Select("id,word,category,status,created_at,updated_at").
		Where("word=?", word).Take(&item).Error
	return item, err
}

// SetWordStatus enables or disables one entry; disabled words no
// longer block. Missing ids return gorm.ErrRecordNotFound.
func (s *Service) SetWordStatus(ctx context.Context, id int64, status string) (Word, error) {
	if id <= 0 || (status != StatusActive && status != StatusDisabled) {
		return Word{}, ErrInput
	}
	result := s.DB.WithContext(ctx).Exec(
		`UPDATE moderation_word SET status=? WHERE id=?`, status, id)
	if result.Error != nil {
		return Word{}, result.Error
	}
	if result.RowsAffected == 0 {
		// MySQL reports 0 for a no-op update too; distinguish missing.
		var exists int64
		if err := s.DB.WithContext(ctx).Table("moderation_word").
			Where("id=?", id).Count(&exists).Error; err != nil {
			return Word{}, err
		}
		if exists == 0 {
			return Word{}, gorm.ErrRecordNotFound
		}
	}
	var item Word
	err := s.DB.WithContext(ctx).Table("moderation_word").
		Select("id,word,category,status,created_at,updated_at").
		Where("id=?", id).Take(&item).Error
	return item, err
}

func (s *Service) DeleteWord(ctx context.Context, id int64) error {
	if id <= 0 {
		return ErrInput
	}
	result := s.DB.WithContext(ctx).Exec(`DELETE FROM moderation_word WHERE id=?`, id)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

type LogQuery struct {
	TenantID int64
	UserID   int64
	Scene    string
	Word     string
	Page     int
	PageSize int
}

func (s *Service) ListLogs(ctx context.Context, q LogQuery) (Page[BlockLog], error) {
	if q.Scene != "" && q.Scene != SceneChat && q.Scene != SceneImage {
		return Page[BlockLog]{}, ErrInput
	}
	page, size := pageBounds(q.Page, q.PageSize)
	query := s.DB.WithContext(ctx).Table("moderation_block_log l").
		Joins("LEFT JOIN tenant t ON t.id=l.tenant_id").
		Joins("LEFT JOIN user u ON u.tenant_id=l.tenant_id AND u.id=l.user_id")
	if q.TenantID > 0 {
		query = query.Where("l.tenant_id=?", q.TenantID)
	}
	if q.UserID > 0 {
		query = query.Where("l.user_id=?", q.UserID)
	}
	if q.Scene != "" {
		query = query.Where("l.scene=?", q.Scene)
	}
	if q.Word != "" {
		query = query.Where("l.matched_word LIKE ?", "%"+q.Word+"%")
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return Page[BlockLog]{}, err
	}
	items := []BlockLog{}
	err := query.Select(`l.id,l.tenant_id,COALESCE(t.sn,'') AS tenant_sn,COALESCE(t.name,'') AS tenant_name,
		l.user_id,COALESCE(u.account,'') AS user_account,l.scene,l.matched_word,l.category,l.reason,l.created_at`).
		Order("l.id DESC").Limit(size).Offset((page - 1) * size).Scan(&items).Error
	return Page[BlockLog]{Items: items, Total: total, Page: page, PageSize: size}, err
}
