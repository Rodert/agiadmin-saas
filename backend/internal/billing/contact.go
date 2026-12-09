package billing

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
)

var ErrInput = errors.New("invalid operation parameters")
var ErrConflict = errors.New("operation conflicts with a previous record")
var ErrRateLimited = errors.New("rate limit exceeded")

type Contact struct {
	QRImage string `json:"qr_image"`
	Wechat  string `json:"wechat"`
}

// The platform has scope 0 and its card is the default: a tenant that has
// not set its own card shows the platform card to its users.
func RefundContact(ctx context.Context, db *gorm.DB, scope int64) (Contact, error) {
	card, err := OwnRefundContact(ctx, db, scope)
	if err != nil || scope == 0 || card != (Contact{}) {
		return card, err
	}
	return OwnRefundContact(ctx, db, 0)
}

// OwnRefundContact returns only the card set for this scope, no fallback.
// Admin edit pages use it so saving never copies the platform default.
func OwnRefundContact(ctx context.Context, db *gorm.DB, scope int64) (Contact, error) {
	var card Contact
	err := db.WithContext(ctx).Raw("SELECT qr_image,wechat FROM refund_contact WHERE scope_id=?", scope).Scan(&card).Error
	return card, err
}

func SetRefundContact(ctx context.Context, db *gorm.DB, scope int64, card Contact) error {
	card.QRImage = strings.TrimSpace(card.QRImage)
	card.Wechat = strings.TrimSpace(card.Wechat)
	if utf8.RuneCountInString(card.Wechat) > 128 || len(card.QRImage) > 512 {
		return ErrInput
	}
	if card.QRImage != "" {
		u, err := url.Parse(card.QRImage)
		if err != nil || strings.Contains(card.QRImage, "\\") {
			return ErrInput
		}
		local := strings.HasPrefix(card.QRImage, "/") && !strings.HasPrefix(card.QRImage, "//")
		if !local && (u.Scheme != "https" || u.Hostname() == "" || u.User != nil) {
			return ErrInput
		}
	}
	return db.WithContext(ctx).Exec(`INSERT INTO refund_contact (tenant_id,qr_image,wechat)
 VALUES (NULLIF(?,0),?,?) ON DUPLICATE KEY UPDATE qr_image=?,wechat=?`,
		scope, card.QRImage, card.Wechat, card.QRImage, card.Wechat).Error
}
