package authenticator

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"regexp"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/config"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

var (
	ErrSession   = errors.New("SESSION_REQUIRED")
	ErrForbidden = errors.New("ACCESS_DENIED")
	ErrConflict  = errors.New("CONFLICT")
	ErrMissing   = errors.New("NOT_FOUND")
	ErrLastDuty  = errors.New("LAST_ADMINISTRATOR")
)

type Platform struct {
	db           *sql.DB
	engine       *engine.Service
	keys         config.Fingerprints
	cipher       config.PayloadCipher
	settings     config.Settings
	clientSecret string
}

func NewPlatform(db *sql.DB, e *engine.Service, keys config.Fingerprints, cipher config.PayloadCipher, settings config.Settings, secret string) *Platform {
	return &Platform{db: db, engine: e, keys: keys, cipher: cipher, settings: settings, clientSecret: secret}
}

var loginName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

func (p *Platform) Initialize(ctx context.Context, version uint64, login, password string) error {
	if version == 0 || !loginName.MatchString(login) || len(p.clientSecret) < 32 {
		return engine.ErrInput
	}
	prepared, err := p.engine.PreparePassword(ctx, password)
	if err != nil {
		return err
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var generation, prev uint64
	var id uuid.UUID
	var digest []byte
	if err := tx.QueryRowContext(ctx, "SELECT generation FROM recovery_state WHERE singleton=1 FOR UPDATE").Scan(&generation); err != nil {
		return err
	}
	adminConfig, err := json.Marshal([]string{login, password})
	if err != nil {
		return err
	}
	defer clear(adminConfig)
	err = tx.QueryRowContext(ctx, "SELECT account_id,config_version,config_digest FROM system_admin WHERE singleton=1 FOR UPDATE").Scan(&id, &prev, &digest)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if prev > version {
		return ErrConflict
	}
	cfg := p.keys.Make("administrator-config", string(adminConfig))
	if prev == version {
		same := false
		for _, fp := range p.keys.Candidates("administrator-config", string(adminConfig)) {
			same = same || p.keys.Matches(fp.Version, digest, "administrator-config", string(adminConfig))
		}
		if !same {
			return ErrConflict
		}
	}
	c := p.settings.OIDC
	if prev == 0 {
		id = uuid.New()
		if _, err := tx.ExecContext(ctx, `INSERT INTO account (id,login_name,display_name,state,created_at)
			VALUES (?,?,'系统管理员','active',UTC_TIMESTAMP(6))`, id[:], login); err != nil {
			return err
		}
		if err := p.engine.ProvisionSubject(ctx, tx, id); err != nil {
			return err
		}
		if err := p.engine.InitializeSigning(ctx, tx); err != nil {
			return err
		}
		if err := p.engine.ProvisionClient(ctx, tx, c.PlatformClientID, c.PlatformAudience, c.PlatformRedirect, p.clientSecret, uuid.Nil); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO system_admin VALUES (1,?,?,?)", id[:], version, cfg.Digest[:]); err != nil {
			return err
		}
	} else {
		if err := lockAccountRow(ctx, tx, id); err != nil {
			return err
		}
		if err := p.engine.CheckPlatform(ctx, tx, c.PlatformClientID, c.PlatformAudience, c.PlatformRedirect, p.clientSecret); err != nil {
			return err
		}
		if prev == version {
			return tx.Commit()
		}
		if _, err := tx.ExecContext(ctx, "UPDATE account SET login_name=? WHERE id=?", login, id[:]); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE system_admin SET config_version=?,config_digest=? WHERE singleton=1", version, cfg.Digest[:]); err != nil {
			return err
		}
	}
	if err := p.engine.SetPassword(ctx, tx, id, prepared); err != nil {
		return err
	}
	if err := endCredentials(ctx, tx, id); err != nil {
		return err
	}
	if err := dbx.Audit(ctx, tx, id, uuid.Nil, "system_admin_config", "success", "OK"); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Platform) CheckReady(ctx context.Context) error {
	if err := CheckInitialization(ctx, p.db); err != nil {
		return err
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	c := p.settings.OIDC
	if err := p.engine.CheckPlatform(ctx, tx, c.PlatformClientID, c.PlatformAudience, c.PlatformRedirect, p.clientSecret); err != nil {
		return errors.New("platform OIDC client unavailable")
	}
	return tx.Commit()
}

func endCredentials(ctx context.Context, tx *sql.Tx, id uuid.UUID) error {
	for _, query := range []string{
		"UPDATE account SET version=version+1,auth_epoch=auth_epoch+1,session_epoch=session_epoch+1 WHERE id=?",
		"UPDATE credential_action SET cancelled_at=UTC_TIMESTAMP(6) WHERE account_id=? AND live_slot=1",
		"UPDATE management_session SET ended_at=UTC_TIMESTAMP(6) WHERE account_id=? AND ended_at IS NULL",
		"UPDATE sso_session SET ended_at=UTC_TIMESTAMP(6) WHERE account_id=? AND ended_at IS NULL",
	} {
		if _, err := tx.ExecContext(ctx, query, id[:]); err != nil {
			return err
		}
	}
	return nil
}

type LoginStart struct{ Cookie, State, Nonce, Challenge string }

func (p *Platform) StartLogin(ctx context.Context, returnPath string) (LoginStart, error) {
	var result LoginStart
	id := uuid.New()
	cookie, state, nonce, verifier := opaque(), opaque(), opaque(), opaque()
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

func (p *Platform) ConsumeLogin(ctx context.Context, cookie, state, code string) (LoginFinish, error) {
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

func (p *Platform) StartSession(ctx context.Context, login LoginFinish, result engine.ExchangeResult) (BrowserSession, error) {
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
	epoch, active, err := (Authority{p.db}).LockAccount(ctx, tx, e.AccountID)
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
	if _, err := getBinding(ctx, tx, issued); err != nil {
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
	session = BrowserSession{opaque(), opaque(), e.SessionExpiresAt}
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

type Actor struct {
	ID, Session, SID uuid.UUID
	System           bool
}

const onlineSession = `SELECT m.id,m.account_id,m.sid,m.csrf_fingerprint_version,m.csrf_digest,EXISTS(SELECT 1 FROM system_admin sa WHERE sa.account_id=a.id)
	FROM management_session m JOIN account a ON a.id=m.account_id JOIN recovery_state g ON g.singleton=1
	JOIN sso_session s ON s.sid=m.sid AND s.account_id=a.id
	WHERE m.ended_at IS NULL AND m.expires_at>UTC_TIMESTAMP(6) AND s.ended_at IS NULL AND s.expires_at>UTC_TIMESTAMP(6)
	AND m.session_epoch=a.session_epoch AND m.recovery_generation=g.generation AND a.state='active' AND NOT a.frozen AND `

func (p *Platform) Authenticate(ctx context.Context, cookie, csrf string, write bool) (Actor, error) {
	if len(cookie) != 43 {
		return Actor{}, ErrSession
	}
	for _, fp := range p.keys.Candidates("management-session", cookie) {
		var a Actor
		var version uint16
		var digest []byte
		err := p.db.QueryRowContext(ctx, onlineSession+"m.fingerprint_version=? AND m.cookie_digest=?", fp.Version, fp.Digest[:]).
			Scan(&a.Session, &a.ID, &a.SID, &version, &digest, &a.System)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return Actor{}, err
		}
		if write && (len(csrf) != 43 || !p.keys.Matches(version, digest, "management-csrf", csrf)) {
			return Actor{}, ErrForbidden
		}
		return a, nil
	}
	return Actor{}, ErrSession
}

func lockActor(ctx context.Context, tx *sql.Tx, a Actor) error {
	if a.ID == uuid.Nil || a.Session == uuid.Nil {
		return ErrSession
	}
	if err := lockAccountRow(ctx, tx, a.ID); err != nil {
		return err
	}
	return recheckActor(ctx, tx, a)
}

func lockAccountRow(ctx context.Context, tx *sql.Tx, id uuid.UUID) error {
	var marker int
	err := tx.QueryRowContext(ctx, "SELECT 1 FROM account WHERE id=? FOR UPDATE", id[:]).Scan(&marker)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrMissing
	}
	return err
}

func recheckActor(ctx context.Context, tx *sql.Tx, a Actor) error {
	var current Actor
	var version uint16
	var digest []byte
	err := tx.QueryRowContext(ctx, onlineSession+"m.id=? AND m.account_id=?", a.Session[:], a.ID[:]).
		Scan(&current.Session, &current.ID, &current.SID, &version, &digest, &current.System)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && a != current) {
		return ErrSession
	}
	return err
}

func (p *Platform) Logout(ctx context.Context, a Actor) error {
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := lockActor(ctx, tx, a); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE sso_session SET ended_at=UTC_TIMESTAMP(6) WHERE sid=? AND account_id=?", a.SID[:], a.ID[:]); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE management_session SET ended_at=UTC_TIMESTAMP(6) WHERE sid=? AND ended_at IS NULL", a.SID[:]); err != nil {
		return err
	}
	if err := dbx.Audit(ctx, tx, a.ID, uuid.Nil, "platform_logout", "success", "OK"); err != nil {
		return err
	}
	return tx.Commit()
}

func opaque() string {
	var value [32]byte
	rand.Read(value[:])
	return base64.RawURLEncoding.EncodeToString(value[:])
}
