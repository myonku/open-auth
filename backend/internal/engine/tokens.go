package engine

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/google/uuid"
	"open-auth/internal/engine/internal/signing"
)

type tokenClaims struct {
	jwt.Claims
	Kind       string `json:"token_use"`
	ClientID   string `json:"client_id"`
	SessionID  string `json:"sid"`
	AuthTime   int64  `json:"auth_time"`
	Nonce      string `json:"nonce,omitempty"`
	AccessHash string `json:"at_hash,omitempty"`
}

func makeTokenClaims(issuer string, c client, state sessionState, now time.Time) tokenClaims {
	expires := now.Add(5 * time.Minute)
	if state.expiresAt.Before(expires) {
		expires = state.expiresAt
	}
	return tokenClaims{Claims: jwt.Claims{Issuer: issuer, Subject: state.subject, Audience: []string{c.audience},
		ID: uuid.New().String(), IssuedAt: jwt.NewNumericDate(now), Expiry: jwt.NewNumericDate(expires)},
		Kind: "access", ClientID: c.id, SessionID: state.id.String(), AuthTime: state.authenticatedAt.Unix()}
}

func (c tokenClaims) ExpiresAt() time.Time { return c.Expiry.Time() }

func (s *Service) sign(claims tokenClaims) (string, error) {
	return s.signing.Sign(claims)
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// BindingEvidence is safe process-local metadata used by the platform gate.
type BindingEvidence struct {
	Issuance
	AccountID, RegistrationID, RefreshID uuid.UUID
	PreviousIssuanceID                   uuid.UUID
	FamilyEnded, SessionEnded            bool
	CurrentClientVersion                 uint64
	CurrentCredentialEpoch               uint64
	CurrentGeneration                    uint64
	ClientEnabled                        bool
	kid                                  string
	issuedAt                             time.Time
	version, refreshVersion              uint16
	nonce                                string
}

const evidenceQuery = `SELECT i.id,e.issuer,e.subject,i.client_id,c.audience,c.registration_id,i.sid,s.account_id,
		i.access_jti,r.family_id,i.refresh_id,i.previous_refresh_id,p.id,s.auth_epoch,s.credential_epoch,
		s.recovery_generation,i.client_config_version,s.authenticated_at,s.expires_at,i.expires_at,i.issued_at,
		i.fingerprint_version,i.access_digest,i.id_token_digest,r.fingerprint_version,r.digest,
		f.ended_at IS NOT NULL,s.ended_at IS NOT NULL,c.config_version,e.credential_epoch,g.generation,c.enabled,
		i.kid,COALESCE(q.nonce,'')
	FROM token_issuance i JOIN oidc_client c ON c.id=i.client_id JOIN sso_session s ON s.sid=i.sid
	JOIN engine_subject e ON e.account_id=s.account_id JOIN recovery_state g ON g.singleton=1
	JOIN refresh_token r ON r.id=i.refresh_id JOIN refresh_family f ON f.id=r.family_id
	LEFT JOIN token_issuance p ON p.refresh_id=i.previous_refresh_id
	LEFT JOIN authorization_code a ON a.id=i.code_id LEFT JOIN oidc_authorization_request q ON q.id=a.request_id WHERE `

func evidence(row scanner) (BindingEvidence, error) {
	var b BindingEvidence
	var id, sid, token, family, previous uuid.UUID
	var accessDigest, idDigest, refreshDigest []byte
	err := row.Scan(&id, &b.Issuer, &b.Subject, &b.ClientID, &b.Audience, &b.RegistrationID, &sid, &b.AccountID,
		&token, &family, &b.RefreshID, &previous, &b.PreviousIssuanceID, &b.AuthEpoch, &b.CredentialEpoch,
		&b.RecoveryGeneration, &b.ClientConfigVersion, &b.AuthenticatedAt, &b.SessionExpiresAt, &b.AccessExpiresAt, &b.issuedAt,
		&b.version, &accessDigest, &idDigest, &b.refreshVersion, &refreshDigest, &b.FamilyEnded, &b.SessionEnded,
		&b.CurrentClientVersion, &b.CurrentCredentialEpoch, &b.CurrentGeneration, &b.ClientEnabled, &b.kid, &b.nonce)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrGrant
	}
	if err != nil {
		return b, err
	}
	b.ID, b.SessionID, b.TokenID, b.RefreshFamilyID = id.String(), sid.String(), token.String(), family.String()
	if previous != uuid.Nil {
		b.RefreshPredecessor = previous.String()
	}
	b.RefreshExpiresAt = b.SessionExpiresAt
	if idDigest != nil {
		b.IDExpiresAt = b.AccessExpiresAt
	}
	copy(b.AccessDigest[:], accessDigest)
	copy(b.IDDigest[:], idDigest)
	copy(b.RefreshDigest[:], refreshDigest)
	return b, nil
}

func (s *Service) readIssuance(ctx context.Context, q queryer, id uuid.UUID) (Issuance, error) {
	b, err := evidence(q.QueryRowContext(ctx, evidenceQuery+"i.id=?", id[:]))
	return b.Issuance, err
}

func (s *Service) QueryIssuanceStatus(ctx context.Context, issuanceID string) (Issuance, error) {
	id, err := uuid.Parse(issuanceID)
	if err != nil {
		return Issuance{}, ErrGrant
	}
	return s.readIssuance(ctx, s.db, id)
}

// Evidence re-reads the signed issuance. The caller holds authority locks when
// it makes an authorization decision using this metadata.
func (s *Service) Evidence(ctx context.Context, tx *sql.Tx, id uuid.UUID) (BindingEvidence, error) {
	return evidence(tx.QueryRowContext(ctx, evidenceQuery+"i.id=?", id[:]))
}

func (s *Service) RefreshEvidence(ctx context.Context, tx *sql.Tx, id uuid.UUID) (BindingEvidence, error) {
	return evidence(tx.QueryRowContext(ctx, evidenceQuery+"i.refresh_id=?", id[:]))
}

func (s *Service) VerifyResult(ctx context.Context, tx *sql.Tx, b BindingEvidence, result ExchangeResult) error {
	if b.Issuance != result.Issuance {
		return ErrGrant
	}
	if err := s.verifyBoundAccess(ctx, tx, b, result.Tokens.AccessToken); err != nil {
		return err
	}
	token := result.Tokens.RefreshToken
	index := s.opaque.RefreshTokenSignature(ctx, token)
	if index == "" || !s.keys.Matches(b.refreshVersion, b.RefreshDigest[:], "refresh-index", index) {
		return ErrGrant
	}
	// The full token, not just its signature component, must be authentic.
	req := material{deadline: b.RefreshExpiresAt}.request(client{id: b.ClientID}, sessionState{subject: b.Subject})
	if err := s.opaque.ValidateRefreshToken(ctx, req, token); err != nil {
		return ErrGrant
	}
	if b.IDExpiresAt.IsZero() {
		if result.Tokens.IDToken != "" {
			return ErrGrant
		}
		return nil
	}
	claims, kid, err := s.verify(ctx, tx, result.Tokens.IDToken)
	if err != nil {
		return err
	}
	hash := sha256.Sum256([]byte(result.Tokens.AccessToken))
	if claims.Kind != "id" || kid != b.kid || !matchesClaims(claims, b, b.ClientID) || claims.Nonce != b.nonce ||
		claims.AccessHash != base64.RawURLEncoding.EncodeToString(hash[:16]) ||
		!s.keys.Matches(b.version, b.IDDigest[:], "issued-id", result.Tokens.IDToken) {
		return ErrGrant
	}
	return nil
}

func (s *Service) verifyBoundAccess(ctx context.Context, query queryer, b BindingEvidence, token string) error {
	claims, kid, err := s.verify(ctx, query, token)
	if err != nil {
		return err
	}
	if claims.Kind != "access" || kid != b.kid || !matchesClaims(claims, b, b.Audience) ||
		!s.keys.Matches(b.version, b.AccessDigest[:], "issued-access", token) {
		return ErrGrant
	}
	return nil
}

func matchesClaims(c tokenClaims, b BindingEvidence, audience string) bool {
	return c.Issuer == b.Issuer && c.Subject == b.Subject && c.ClientID == b.ClientID && c.SessionID == b.SessionID &&
		c.AuthTime == b.AuthenticatedAt.Unix() && c.ID == b.TokenID && slices.Equal(c.Audience, []string{audience}) &&
		c.ExpiresAt().Equal(b.AccessExpiresAt) && c.IssuedAt.Time().Unix() == b.issuedAt.Unix()
}

// AccessEvidence validates a bearer and finds its committed engine issuance.
// A verified token still needs a platform binding and current authority.
func (s *Service) AccessEvidence(ctx context.Context, tx *sql.Tx, raw string) (BindingEvidence, error) {
	claims, kid, err := s.verify(ctx, tx, raw)
	if err != nil {
		return BindingEvidence{}, err
	}
	id, parseErr := uuid.Parse(claims.ID)
	if claims.Kind != "access" || parseErr != nil {
		return BindingEvidence{}, ErrGrant
	}
	b, err := evidence(tx.QueryRowContext(ctx, evidenceQuery+"i.access_jti=?", id[:]))
	if err != nil {
		return b, err
	}
	if kid != b.kid || !matchesClaims(claims, b, b.Audience) || !s.keys.Matches(b.version, b.AccessDigest[:], "issued-access", raw) {
		return b, ErrGrant
	}
	return b, nil
}

func (s *Service) verify(ctx context.Context, q queryer, raw string) (tokenClaims, string, error) {
	var claims tokenClaims
	if len(raw) > 8192 {
		return claims, "", ErrGrant
	}
	token, err := jwt.ParseSigned(raw, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil || len(token.Headers) != 1 || !signing.ValidKeyID(token.Headers[0].KeyID) {
		return claims, "", ErrGrant
	}
	kid := token.Headers[0].KeyID
	var data []byte
	err = q.QueryRowContext(ctx, `SELECT public_jwk FROM signing_key WHERE kid=? AND state IN ('active','retiring')
		AND published_at<=UTC_TIMESTAMP(6) AND (retire_after IS NULL OR retire_after>UTC_TIMESTAMP(6))`, kid).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return claims, "", ErrGrant
	}
	if err != nil {
		return claims, "", err
	}
	var key jose.JSONWebKey
	if json.Unmarshal(data, &key) != nil || key.KeyID != kid || !key.IsPublic() || token.Claims(key.Key, &claims) != nil {
		return claims, "", ErrGrant
	}
	now := time.Now().UTC()
	if claims.Issuer != s.issuer || claims.IssuedAt == nil || claims.Expiry == nil || !claims.ExpiresAt().After(now) ||
		claims.IssuedAt.Time().After(now.Add(30*time.Second)) {
		return claims, "", ErrGrant
	}
	return claims, kid, nil
}

func (s *Service) JWKS(ctx context.Context) ([]jsontext.Value, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT public_jwk FROM signing_key WHERE state IN ('published','active','retiring')
		AND published_at<=UTC_TIMESTAMP(6) AND (retire_after IS NULL OR retire_after>UTC_TIMESTAMP(6)) ORDER BY kid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := make([]jsontext.Value, 0)
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var public jose.JSONWebKey
		if json.Unmarshal(data, &public) != nil || !public.IsPublic() || public.Algorithm != "RS256" || public.Use != "sig" {
			return nil, errors.New("invalid published signing key")
		}
		keys = append(keys, jsontext.Value(data))
	}
	return keys, rows.Err()
}

func (b BindingEvidence) AuthorizationNonce() string { return b.nonce }
