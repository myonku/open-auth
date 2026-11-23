package session

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/authenticator/account"
	"open-auth/internal/config/secret"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type LoginStart struct{ Cookie, State, Nonce, Challenge string }

func (p *Service) StartLogin(ctx context.Context, returnPath string) (LoginStart, error) {
	var result LoginStart
	id := uuid.New()
	cookie, state, nonce, verifier := secret.Opaque(), secret.Opaque(), secret.Opaque(), secret.Opaque()
	sealed, err := p.cipher.Seal("platform-login/"+id.String(), verifier)
	if err != nil {
		return result, err
	}
	fp := p.keys.Make("platform-login", cookie)
	stateFP := p.keys.Make("platform-state", state)
	nonceFP := p.keys.Make("platform-nonce", nonce)
	_, err = p.db.ExecContext(ctx, `INSERT INTO platform_login_transaction (id,fingerprint_version,transaction_digest,state_digest,nonce_digest,pkce_envelope,
		return_path,recovery_generation,created_at,expires_at) SELECT ?,?,?,?,?,?,?,generation,UTC_TIMESTAMP(6),TIMESTAMPADD(MINUTE,10,UTC_TIMESTAMP(6))
		FROM recovery_state WHERE singleton=1`, id[:], fp.Version, fp.Digest[:], stateFP.Digest[:], nonceFP.Digest[:], sealed, returnPath)
	challenge := sha256.Sum256([]byte(verifier))
	return LoginStart{cookie, state, nonce, base64.RawURLEncoding.EncodeToString(challenge[:])}, err
}

type LoginFinish struct {
	Request     engine.ExchangeRequest
	ReturnPath  string
	Version     uint16
	NonceDigest []byte
	Generation  uint64
}

func (p *Service) ConsumeLogin(ctx context.Context, cookie, state, code string) (LoginFinish, error) {
	var result LoginFinish
	if len(cookie) != 43 || len(state) != 43 || len(code) > 2048 || code == "" {
		return result, engine.ErrGrant
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	for _, fp := range p.keys.Candidates("platform-login", cookie) {
		var id uuid.UUID
		var stateDigest, sealed []byte
		err := tx.QueryRowContext(ctx, `SELECT t.id,t.state_digest,t.nonce_digest,t.pkce_envelope,t.return_path,t.recovery_generation FROM platform_login_transaction t
			JOIN recovery_state g ON g.singleton=1 AND g.generation=t.recovery_generation WHERE t.fingerprint_version=? AND t.transaction_digest=?
			AND t.consumed_at IS NULL AND t.expires_at>UTC_TIMESTAMP(6) FOR UPDATE OF t`, fp.Version, fp.Digest[:]).
			Scan(&id, &stateDigest, &result.NonceDigest, &sealed, &result.ReturnPath, &result.Generation)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return result, err
		}
		if !p.keys.Matches(fp.Version, stateDigest, "platform-state", state) {
			return result, engine.ErrGrant
		}
		verifier, err := p.cipher.Open("platform-login/"+id.String(), sealed)
		if err != nil {
			return result, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE platform_login_transaction SET consumed_at=UTC_TIMESTAMP(6),pkce_envelope=NULL WHERE id=?", id[:]); err != nil {
			return result, err
		}
		result.Version = fp.Version
		result.Request = engine.ExchangeRequest{Kind: engine.AuthorizationCode, ClientID: p.settings.OIDC.PlatformClientID,
			ClientSecret: p.clientSecret, RedirectURI: p.settings.OIDC.PlatformRedirect, Code: code, CodeVerifier: verifier}
		return result, tx.Commit()
	}
	return result, engine.ErrGrant
}

type BrowserSession struct {
	Cookie, CSRF string
	Expires      time.Time
}

func (p *Service) StartSession(ctx context.Context, login LoginFinish, result engine.ExchangeResult) (BrowserSession, error) {
	var session BrowserSession
	issued, err := uuid.Parse(result.Issuance.ID)
	if err != nil {
		return session, engine.ErrGrant
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return session, err
	}
	defer tx.Rollback()
	e, err := p.engine.Evidence(ctx, tx, issued)
	if err != nil {
		return session, err
	}
	epoch, active, err := (account.Authority{DB: p.db}).LockAccount(ctx, tx, e.AccountID)
	if err != nil {
		return session, err
	}
	e, err = p.engine.Evidence(ctx, tx, issued)
	if err != nil {
		return session, err
	}
	c := p.settings.OIDC
	if !active || epoch != e.AuthEpoch || e.RegistrationID != uuid.Nil || e.ClientID != c.PlatformClientID || e.Audience != c.PlatformAudience ||
		e.RecoveryGeneration != login.Generation || e.RecoveryGeneration != e.CurrentGeneration || e.SessionEnded || e.FamilyEnded ||
		e.CredentialEpoch != e.CurrentCredentialEpoch || !e.ClientEnabled || e.ClientConfigVersion != e.CurrentClientVersion ||
		!p.keys.Matches(login.Version, login.NonceDigest, "platform-nonce", e.AuthorizationNonce()) {
		return session, engine.ErrGrant
	}
	if err := p.engine.VerifyResult(ctx, tx, e, result); err != nil {
		return session, err
	}
	var bound int
	if err := tx.QueryRowContext(ctx, "SELECT 1 FROM issued_binding WHERE issuance_id=? AND account_id=? AND registration_id IS NULL", issued[:], e.AccountID[:]).Scan(&bound); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return BrowserSession{}, engine.ErrGrant
		}
		return session, err
	}
	var sessionEpoch uint64
	if err := tx.QueryRowContext(ctx, "SELECT session_epoch FROM account WHERE id=?", e.AccountID[:]).Scan(&sessionEpoch); err != nil {
		return session, err
	}
	sid, err := uuid.Parse(e.SessionID)
	if err != nil {
		return session, err
	}
	id := uuid.New()
	session = BrowserSession{secret.Opaque(), secret.Opaque(), e.SessionExpiresAt}
	fp, csrf := p.keys.Make("management-session", session.Cookie), p.keys.Make("management-csrf", session.CSRF)
	_, err = tx.ExecContext(ctx, `INSERT INTO management_session (id,account_id,sid,issuance_id,fingerprint_version,cookie_digest,csrf_fingerprint_version,csrf_digest,
		session_epoch,recovery_generation,authenticated_at,created_at,expires_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP(6),?)`,
		id[:], e.AccountID[:], sid[:], issued[:], fp.Version, fp.Digest[:], csrf.Version, csrf.Digest[:], sessionEpoch, e.RecoveryGeneration, e.AuthenticatedAt, session.Expires)
	if err != nil {
		return BrowserSession{}, err
	}
	if err := dbx.Audit(ctx, tx, e.AccountID, uuid.Nil, "platform_login", "success", "OK"); err != nil {
		return BrowserSession{}, err
	}
	return session, tx.Commit()
}
