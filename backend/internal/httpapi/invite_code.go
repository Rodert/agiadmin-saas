package httpapi

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"

	driver "github.com/go-sql-driver/mysql"
)

// Invite codes are opaque random strings: they must not encode the user ID
// (or anything else) that an observer could read off the code. The alphabet
// drops look-alike characters (0/O, 1/I/L) so codes survive copy/paste and
// manual transcription.
const inviteCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
const inviteCodeLength = 8

func randomInviteCode() (string, error) {
	code := make([]byte, inviteCodeLength)
	for i := range code {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(inviteCodeAlphabet))))
		if err != nil {
			return "", err
		}
		code[i] = inviteCodeAlphabet[n.Int64()]
	}
	return string(code), nil
}

func validInviteCode(code string) bool {
	if len(code) != inviteCodeLength {
		return false
	}
	for i := 0; i < len(code); i++ {
		found := false
		for j := 0; j < len(inviteCodeAlphabet); j++ {
			if code[i] == inviteCodeAlphabet[j] {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func isDuplicateKey(err error) bool {
	var mysqlErr *driver.MySQLError
	return errors.As(err, &mysqlErr) && mysqlErr.Number == 1062
}

// ensureInviteRelation makes sure the user has a distribution_relation row
// with an opaque random invite code, optionally binding the inviter.
// invite_code is globally unique, so a generated code can collide with
// another user's; on a duplicate-key error we regenerate and retry instead
// of letting ON DUPLICATE KEY silently swallow the insert (or, worse,
// update the colliding row). Legacy codes that still embed the user ID are
// replaced with a random one on first touch.
func (s *server) ensureInviteRelation(ctx context.Context, tenantID, userID, inviterID int64, bind bool) error {
	db := s.db.WithContext(ctx)
	for attempt := 0; attempt < 10; attempt++ {
		var existing string
		if err := db.Raw(`SELECT invite_code FROM distribution_relation WHERE tenant_id=? AND user_id=?`, tenantID, userID).Scan(&existing).Error; err != nil {
			return err
		}
		if existing != "" {
			if bind {
				if err := db.Exec(`UPDATE distribution_relation SET inviter_user_id=?,bound_at=UTC_TIMESTAMP(6) WHERE tenant_id=? AND user_id=?`, inviterID, tenantID, userID).Error; err != nil {
					return err
				}
			}
			if validInviteCode(existing) {
				return nil
			}
			code, err := randomInviteCode()
			if err != nil {
				return err
			}
			err = db.Exec(`UPDATE distribution_relation SET invite_code=? WHERE tenant_id=? AND user_id=?`, code, tenantID, userID).Error
			if isDuplicateKey(err) {
				continue
			}
			return err
		}
		code, err := randomInviteCode()
		if err != nil {
			return err
		}
		if bind {
			err = db.Exec(`INSERT INTO distribution_relation (tenant_id,user_id,inviter_user_id,invite_code,bound_at) VALUES (?,?,?,?,UTC_TIMESTAMP(6))`, tenantID, userID, inviterID, code).Error
		} else {
			err = db.Exec(`INSERT INTO distribution_relation (tenant_id,user_id,invite_code) VALUES (?,?,?)`, tenantID, userID, code).Error
		}
		if isDuplicateKey(err) {
			// Either the code collided with another user's, or a concurrent
			// request created this user's row first; the next iteration
			// re-reads and handles both.
			continue
		}
		return err
	}
	return errors.New("invite code generation: too many collisions")
}
