package engine

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"errors"

	"github.com/google/uuid"
	"open-auth/internal/config/secret"
	"open-auth/internal/dbx"
)

// EndCentralSession ends only the session represented by this browser cookie.
func (s *Service) EndCentralSession(ctx context.Context, cookie string) error {
	tx, err := dbx.Begin(ctx, s.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ss, err := s.findSession(ctx, tx, cookie)
	if errors.Is(err, ErrGrant) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, _, err := s.authority.LockAccount(ctx, tx, ss.account); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE sso_session SET ended_at=UTC_TIMESTAMP(6) WHERE sid=? AND ended_at IS NULL", ss.id[:]); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE management_session SET ended_at=UTC_TIMESTAMP(6) WHERE sid=? AND ended_at IS NULL", ss.id[:]); err != nil {
		return err
	}
	if err := dbx.Audit(ctx, tx, ss.account, uuid.Nil, "central_logout", "success", "OK"); err != nil {
		return err
	}
	return tx.Commit()
}

// LogoutFormToken binds the confirmation form to the HttpOnly central cookie.
func (s *Service) LogoutFormToken(cookie string) string {
	fp := s.keys.Make("central-logout", cookie)
	return base64.RawURLEncoding.EncodeToString(fp.Digest[:])
}

func (s *Service) CheckLogoutForm(cookie, raw string) bool {
	if len(cookie) != 43 || len(raw) != 43 {
		return false
	}
	for _, fp := range s.keys.Candidates("central-logout", cookie) {
		if proofEqual(fp, raw) {
			return true
		}
	}
	return false
}

func proofEqual(fp secret.Fingerprint, raw string) bool {
	return subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(fp.Digest[:])), []byte(raw)) == 1
}
