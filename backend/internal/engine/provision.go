package engine

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"unicode/utf8"

	"github.com/google/uuid"
	"open-auth/internal/dbx"
)

// PreparedPassword can only be produced by the engine's password policy.
type PreparedPassword struct{ hash string }

func (s *Service) PreparePassword(ctx context.Context, password string) (PreparedPassword, error) {
	if !utf8.ValidString(password) || utf8.RuneCountInString(password) < 15 || utf8.RuneCountInString(password) > 128 {
		return PreparedPassword{}, ErrInput
	}
	select {
	case <-ctx.Done():
		return PreparedPassword{}, ctx.Err()
	case s.hashSlots <- struct{}{}:
		defer func() { <-s.hashSlots }()
	default:
		return PreparedPassword{}, ErrRateLimit
	}
	return PreparedPassword{passwordHash(password)}, nil
}

func (s *Service) CheckCurrentPassword(ctx context.Context, account uuid.UUID, password, purpose string) (PreparedPassword, error) {
	if len(password) > 512 {
		return PreparedPassword{}, ErrGrant
	}
	if err := s.loginLimit(ctx, "reauth:"+account.String(), purpose+":"+account.String()); err != nil {
		return PreparedPassword{}, err
	}
	var proof PreparedPassword
	if err := s.db.QueryRowContext(ctx, "SELECT password_hash FROM password_credential WHERE account_id=?", account[:]).Scan(&proof.hash); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return PreparedPassword{}, ErrGrant
		}
		return PreparedPassword{}, err
	}
	select {
	case s.hashSlots <- struct{}{}:
		defer func() { <-s.hashSlots }()
	default:
		return PreparedPassword{}, ErrRateLimit
	}
	if !checkPassword(password, proof.hash) {
		return PreparedPassword{}, ErrGrant
	}
	return proof, nil
}

func (s *Service) CheckPasswordProof(ctx context.Context, tx *sql.Tx, account uuid.UUID, proof PreparedPassword) error {
	var stored string
	err := tx.QueryRowContext(ctx, "SELECT password_hash FROM password_credential WHERE account_id=? FOR UPDATE", account[:]).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (proof.hash == "" || proof.hash != stored)) {
		return ErrGrant
	}
	return err
}

func (s *Service) ProvisionSubject(ctx context.Context, tx *sql.Tx, id uuid.UUID) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO engine_subject (account_id,issuer,subject) VALUES (?,?,?)", id[:], s.issuer, id.String())
	return err
}

// SetPassword is called with the authority account lock already held.
func (s *Service) SetPassword(ctx context.Context, tx *sql.Tx, id uuid.UUID, password PreparedPassword) error {
	if password.hash == "" {
		return ErrInput
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO password_credential (account_id,password_hash,hash_version,updated_at)
		VALUES (?,?,1,UTC_TIMESTAMP(6)) ON DUPLICATE KEY UPDATE password_hash=?,hash_version=hash_version+1,updated_at=UTC_TIMESTAMP(6)`,
		id[:], password.hash, password.hash); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE engine_subject SET credential_epoch=credential_epoch+1 WHERE account_id=?", id[:])
	return err
}

func (s *Service) ProvisionClient(ctx context.Context, tx *sql.Tx, id, audience, redirect, secret string, registration uuid.UUID) error {
	if len(secret) < 32 || len(id) < 1 || len(id) > 255 || len(audience) < 1 || len(audience) > 255 || !validCallback(redirect) {
		return ErrInput
	}
	kind := "application"
	if registration == uuid.Nil {
		kind = "platform"
	}
	fp := s.keys.Make("oidc-client", secret)
	_, err := tx.ExecContext(ctx, `INSERT INTO oidc_client (id,audience,redirect_uri,registration_id,kind,config_version,
		secret_version,fingerprint_version,secret_digest,enabled) VALUES (?,?,?,?,?,1,1,?,?,1)`,
		id, audience, redirect, dbx.NullableID(registration), kind, fp.Version, fp.Digest[:])
	return err
}

// CheckPlatform verifies the deployment callback, audience and client secret.
func (s *Service) CheckPlatform(ctx context.Context, tx *sql.Tx, id, audience, redirect, secret string) error {
	c, err := scanClient(tx.QueryRowContext(ctx, clientQuery+" FOR UPDATE", id))
	if err != nil {
		return err
	}
	if c.registration != uuid.Nil || c.audience != audience || c.redirect != redirect ||
		!s.keys.Matches(c.fingerprintVersion, c.secret, "oidc-client", secret) {
		return ErrClient
	}
	return nil
}

func (s *Service) InitializeSigning(ctx context.Context, tx *sql.Tx) error {
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM signing_key").Scan(&count); err != nil {
		return err
	}
	if count != 0 {
		return errors.New("initialization requires an empty signing key table")
	}
	jwk, err := json.Marshal(map[string]string{"kty": "RSA", "kid": s.public.kid, "alg": "RS256", "use": "sig", "n": s.public.modulus, "e": s.public.exponent})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO signing_key (kid,public_jwk,state,published_at) VALUES (?,?,'active',UTC_TIMESTAMP(6))", s.public.kid, jwk)
	return err
}
