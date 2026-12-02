package engine

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"strings"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/config/secret"
)

const launchNoncePrefix = "oa_launch."

type LaunchProof struct {
	Reference         string
	ManagementSession uuid.UUID
}

// A verified RP nonce proves that the returned ID token used the same launch
// context, including when a browser sends a modified authorization request.
func validLaunchNonce(nonce, ref string) bool {
	if ref == "" {
		return !strings.HasPrefix(nonce, launchNoncePrefix)
	}
	bytes, err := base64.RawURLEncoding.Strict().DecodeString(ref)
	if err != nil || len(bytes) != 32 {
		return false
	}
	hash := sha256.Sum256([]byte(ref))
	entropy, ok := strings.CutPrefix(nonce, launchNoncePrefix+base64.RawURLEncoding.EncodeToString(hash[:])+".")
	random, err := base64.RawURLEncoding.Strict().DecodeString(entropy)
	return ok && err == nil && len(random) >= 16
}

func (s *Service) CreateLaunch(ctx context.Context, tx *sql.Tx, account, sid, management, registration uuid.UUID) (string, error) {
	ref := secret.Opaque()
	fp := s.keys.Make("oidc-launch", ref)
	_, err := tx.ExecContext(ctx, `INSERT INTO oidc_launch_context
		(fingerprint_version,digest,account_id,sid,management_session_id,registration_id,created_at,expires_at)
		VALUES (?,?,?,?,?,?,UTC_TIMESTAMP(6),TIMESTAMPADD(MINUTE,2,UTC_TIMESTAMP(6)))`,
		fp.Version, fp.Digest[:], account[:], sid[:], management[:], registration[:])
	if err != nil {
		return "", err
	}
	return ref, nil
}

func (s *Service) consumeLaunch(ctx context.Context, tx *sql.Tx, proof LaunchProof, session sessionState, registration uuid.UUID, now time.Time) error {
	if proof.ManagementSession == uuid.Nil || registration == uuid.Nil {
		return ErrGrant
	}
	for _, fp := range s.keys.Candidates("oidc-launch", proof.Reference) {
		res, err := tx.ExecContext(ctx, `UPDATE oidc_launch_context SET consumed_at=?
			WHERE fingerprint_version=? AND digest=? AND account_id=? AND sid=? AND management_session_id=? AND registration_id=?
			AND consumed_at IS NULL AND created_at<=? AND expires_at>?`,
			now, fp.Version, fp.Digest[:], session.account[:], session.id[:], proof.ManagementSession[:], registration[:], now, now)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 1 {
			return err
		}
	}
	return ErrGrant
}

func (s *Service) PruneLaunches(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM oidc_launch_context WHERE expires_at<=UTC_TIMESTAMP(6) ORDER BY expires_at LIMIT 500")
	return err
}
