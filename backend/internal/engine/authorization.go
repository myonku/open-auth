package engine

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ory/fosite"
	"open-auth/internal/config/secret"
	"open-auth/internal/dbx"
	"open-auth/internal/engine/internal/password"
)

type AuthorizationRequest struct {
	ClientID, RedirectURI, ResponseType, Scope, State, Nonce, CodeChallenge, ChallengeMethod, Prompt string
	Launch                                                                                           LaunchProof
}

type AuthorizationResult struct {
	Redirect, Interaction, Session string
	Registration                   uuid.UUID
}

var (
	loginNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	ErrRateLimit     = errors.New("login rate limited")
)

type interaction struct {
	id                      uuid.UUID
	client, redirect, state string
	nonce                   string
	version, generation     uint64
	expires                 time.Time
}

func (s *Service) StartAuthorization(ctx context.Context, raw AuthorizationRequest, cookie string) (AuthorizationResult, error) {
	var result AuthorizationResult
	challenge, err := base64.RawURLEncoding.Strict().DecodeString(raw.CodeChallenge)
	if err != nil || len(challenge) != 32 || raw.ChallengeMethod != "S256" || raw.ResponseType != "code" || raw.Scope != "openid" ||
		len(raw.State) < 8 || len(raw.State) > 512 || len(raw.Nonce) < 8 || len(raw.Nonce) > 512 ||
		(raw.Prompt != "" && raw.Prompt != "login" && raw.Prompt != "none") ||
		(raw.Launch.Reference != "" && raw.Prompt != "none") || !validLaunchNonce(raw.Nonce, raw.Launch.Reference) {
		return result, ErrInput
	}
	c, err := scanClient(s.db.QueryRowContext(ctx, clientQuery, raw.ClientID))
	if err != nil {
		return result, err
	}
	if raw.RedirectURI != c.redirect || !validCallback(c.redirect) {
		return result, ErrInput
	}
	tx, err := dbx.Begin(ctx, s.db)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	i := interaction{id: uuid.New(), client: c.id, version: c.version, redirect: c.redirect, state: raw.State, nonce: raw.Nonce}
	if err := tx.QueryRowContext(ctx, "SELECT generation FROM recovery_state WHERE singleton=1").Scan(&i.generation); err != nil {
		return result, err
	}
	i.expires = time.Now().UTC().Truncate(time.Microsecond).Add(10 * time.Minute)
	secret := secret.Opaque()
	fp := s.keys.Make("oidc-interaction", secret)
	_, err = tx.ExecContext(ctx, `INSERT INTO oidc_authorization_request (id,client_id,client_config_version,fingerprint_version,
		interaction_digest,redirect_uri,oauth_state,nonce,pkce_s256,recovery_generation,created_at,expires_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, i.id[:], c.id, c.version, fp.Version, fp.Digest[:], c.redirect,
		raw.State, raw.Nonce, challenge, i.generation, i.expires.Add(-10*time.Minute), i.expires)
	if err != nil {
		return result, err
	}
	if err := tx.Commit(); err != nil {
		return result, err
	}
	if raw.Prompt != "login" && cookie != "" {
		result, err = s.finishAuthorization(ctx, secret, cookie, uuid.Nil, "", "", raw.Launch)
		if !errors.Is(err, ErrGrant) {
			return result, err
		}
	}
	if raw.Prompt == "none" {
		return AuthorizationResult{Redirect: callback(i, "error", ErrLogin.Error())}, nil
	}
	return AuthorizationResult{Interaction: secret, Registration: c.registration}, nil
}

// InteractionRegistration resolves only a live browser interaction issued by
// this engine for the still-configured client and exact callback.
func (s *Service) InteractionRegistration(ctx context.Context, tx *sql.Tx, raw string) (uuid.UUID, error) {
	if len(raw) != 43 {
		return uuid.Nil, ErrGrant
	}
	i, err := s.findInteraction(ctx, tx, raw, time.Now())
	if err != nil {
		return uuid.Nil, err
	}
	c, err := scanClient(tx.QueryRowContext(ctx, clientQuery, i.client))
	if err != nil {
		return uuid.Nil, err
	}
	var generation uint64
	if err := tx.QueryRowContext(ctx, "SELECT generation FROM recovery_state WHERE singleton=1").Scan(&generation); err != nil {
		return uuid.Nil, err
	}
	if generation != i.generation || c.version != i.version || c.redirect != i.redirect || !validCallback(c.redirect) {
		return uuid.Nil, ErrGrant
	}
	return c.registration, nil
}

func (s *Service) Login(ctx context.Context, interactionSecret, name, rawPassword, ip string) (AuthorizationResult, error) {
	var result AuthorizationResult
	if len(interactionSecret) != 43 || len(rawPassword) == 0 || len(rawPassword) > 512 {
		return result, ErrGrant
	}
	if _, err := s.findInteraction(ctx, s.db, interactionSecret, time.Now()); err != nil {
		return result, err
	}
	name = strings.TrimSpace(name)
	if !loginNamePattern.MatchString(name) && (!strings.Contains(name, "@") || len(name) > 254) {
		name = ""
	}
	name = strings.ToLower(name)
	id, err := s.authority.FindLogin(ctx, name)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	key := "unknown/" + ip
	if id != uuid.Nil {
		key = id.String()
	}
	limited, err := s.loginLimit(ctx, ip, "login-account", key)
	if err != nil {
		return result, err
	}
	var encoded string
	if id != uuid.Nil && !limited {
		err = s.db.QueryRowContext(ctx, "SELECT password_hash FROM password_credential WHERE account_id=?", id[:]).Scan(&encoded)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return result, err
		}
	}
	select {
	case s.hashSlots <- struct{}{}:
	default:
		return result, ErrRateLimit
	}
	matches := password.Verify(rawPassword, encoded)
	<-s.hashSlots
	if !matches || id == uuid.Nil || limited {
		tx, err := dbx.Begin(ctx, s.db)
		if err != nil {
			return result, err
		}
		defer tx.Rollback()
		if err := dbx.Audit(ctx, tx, id, uuid.Nil, "login", "denied", "INVALID_GRANT"); err != nil {
			return result, err
		}
		if err := tx.Commit(); err != nil {
			return result, err
		}
		return result, ErrGrant
	}
	return s.finishAuthorization(ctx, interactionSecret, "", id, name, encoded, LaunchProof{})
}

func (s *Service) loginLimit(ctx context.Context, ip, purpose, key string) (bool, error) {
	tx, err := dbx.Begin(ctx, s.db)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	limited := false
	for _, bucket := range []struct {
		purpose, key string
		window       time.Duration
		max          uint32
	}{
		{"login-ip", ip, time.Minute, 60}, {purpose, key, 15 * time.Minute, 5},
	} {
		fp := s.keys.Make(bucket.purpose, bucket.key)
		start := time.Now().UTC().Truncate(bucket.window)
		_, err := tx.ExecContext(ctx, `INSERT INTO rate_limit_bucket (purpose,fingerprint_version,bucket_digest,window_start,expires_at,attempts)
			VALUES (?,?,?,?,?,1) ON DUPLICATE KEY UPDATE attempts=IF(window_start=?,LEAST(attempts+1,?),1),
			window_start=?,expires_at=?`, bucket.purpose, fp.Version, fp.Digest[:], start, start.Add(bucket.window),
			start, bucket.max+1, start, start.Add(bucket.window))
		if err != nil {
			return false, err
		}
		var count uint32
		if err := tx.QueryRowContext(ctx, `SELECT attempts FROM rate_limit_bucket WHERE purpose=? AND fingerprint_version=? AND bucket_digest=?`,
			bucket.purpose, fp.Version, fp.Digest[:]).Scan(&count); err != nil {
			return false, err
		}
		if count > bucket.max {
			if bucket.purpose == "login-ip" {
				if err := tx.Commit(); err != nil {
					return false, err
				}
				return false, ErrRateLimit
			}
			limited = true
		}
	}
	return limited, tx.Commit()
}

func (s *Service) findInteraction(ctx context.Context, q queryer, secret string, now time.Time) (interaction, error) {
	var i interaction
	for _, fp := range s.keys.Candidates("oidc-interaction", secret) {
		err := q.QueryRowContext(ctx, `SELECT id,client_id,redirect_uri,oauth_state,nonce,client_config_version,recovery_generation,expires_at
			FROM oidc_authorization_request WHERE fingerprint_version=? AND interaction_digest=? AND consumed_at IS NULL AND expires_at>?`,
			fp.Version, fp.Digest[:], now).Scan(&i.id, &i.client, &i.redirect, &i.state, &i.nonce, &i.version, &i.generation, &i.expires)
		if !errors.Is(err, sql.ErrNoRows) {
			return i, err
		}
	}
	return i, ErrGrant
}

func (s *Service) findSession(ctx context.Context, tx *sql.Tx, cookie string) (sessionState, error) {
	if len(cookie) != 43 {
		return sessionState{}, ErrGrant
	}
	for _, fp := range s.keys.Candidates("engine-sso", cookie) {
		state, err := readSession(tx.QueryRowContext(ctx, sessionQuery+"s.fingerprint_version=? AND s.cookie_digest=?", s.issuer, fp.Version, fp.Digest[:]))
		if !errors.Is(err, ErrGrant) {
			return state, err
		}
	}
	return sessionState{}, ErrGrant
}

func (s *Service) finishAuthorization(ctx context.Context, secret, cookie string, account uuid.UUID, loginName, passwordHash string, launch LaunchProof) (AuthorizationResult, error) {
	var result AuthorizationResult
	tx, err := dbx.Begin(ctx, s.db)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	i, err := s.findInteraction(ctx, tx, secret, time.Now())
	if err != nil {
		return result, err
	}
	var state sessionState
	if cookie != "" {
		state, err = s.findSession(ctx, tx, cookie)
		if err != nil {
			return result, err
		}
		account = state.account
	}
	epoch, active, err := s.authority.LockAccount(ctx, tx, account)
	if err != nil {
		return result, err
	}
	if !active {
		return result, ErrGrant
	}
	c, err := scanClient(tx.QueryRowContext(ctx, clientQuery+" FOR UPDATE", i.client))
	if err != nil {
		return result, err
	}
	if c.version != i.version || c.redirect != i.redirect {
		return result, ErrGrant
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if !i.expires.After(now) {
		return result, ErrGrant
	}
	if cookie == "" {
		if err := s.authority.CheckLogin(ctx, tx, loginName, account); err != nil {
			return result, err
		}
		state, result.Session, err = s.startSession(ctx, tx, account, epoch, now, passwordHash)
	} else {
		state, err = readSession(tx.QueryRowContext(ctx, sessionQuery+"s.sid=?", s.issuer, state.id[:]))
		if err == nil {
			err = s.currentSession(ctx, tx, state, epoch, now)
		}
	}
	if err != nil {
		return AuthorizationResult{}, err
	}
	if state.generation != i.generation {
		return AuthorizationResult{}, ErrGrant
	}
	if cookie != "" && c.registration == uuid.Nil {
		eligible, err := s.authority.PlatformLoginEligible(ctx, tx, account)
		if err != nil {
			return AuthorizationResult{}, err
		}
		if !eligible {
			return AuthorizationResult{}, ErrGrant
		}
	}
	if launch.Reference != "" {
		if err := s.consumeLaunch(ctx, tx, launch, state, c.registration, now); err != nil {
			return AuthorizationResult{}, err
		}
	}
	if err := consume(ctx, tx, `UPDATE oidc_authorization_request SET consumed_at=? WHERE id=? AND consumed_at IS NULL`, now, i.id); err != nil {
		return AuthorizationResult{}, err
	}
	code, signature, err := s.opaque.GenerateAuthorizeCode(ctx, fosite.NewRequest())
	if err != nil {
		return AuthorizationResult{}, err
	}
	codeID := uuid.New()
	fp := s.keys.Make("code-index", signature)
	_, err = tx.ExecContext(ctx, `INSERT INTO authorization_code (id,request_id,sid,fingerprint_version,digest,created_at,expires_at)
		VALUES (?,?,?,?,?,?,?)`, codeID[:], i.id[:], state.id[:], fp.Version, fp.Digest[:], now, now.Add(time.Minute))
	if err != nil {
		return AuthorizationResult{}, err
	}
	if err := dbx.Audit(ctx, tx, account, c.registration, "authorize", "success", "OK"); err != nil {
		return AuthorizationResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return AuthorizationResult{}, err
	}
	result.Redirect = callback(i, "code", code)
	return result, nil
}

func (s *Service) startSession(ctx context.Context, tx *sql.Tx, account uuid.UUID, epoch uint64, now time.Time, expectedHash string) (sessionState, string, error) {
	state := sessionState{id: uuid.New(), account: account, authEpoch: epoch, authenticatedAt: now, expiresAt: now.Add(12 * time.Hour)}
	var passwordHash string
	err := tx.QueryRowContext(ctx, `SELECT e.subject,e.credential_epoch,r.generation,p.password_hash FROM engine_subject e
		JOIN password_credential p ON p.account_id=e.account_id JOIN recovery_state r ON r.singleton=1 WHERE e.account_id=? AND e.issuer=?`,
		account[:], s.issuer).Scan(&state.subject, &state.credentialEpoch, &state.generation, &passwordHash)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && expectedHash != passwordHash) {
		return state, "", ErrGrant
	}
	if err != nil {
		return state, "", err
	}
	secret := secret.Opaque()
	fp := s.keys.Make("engine-sso", secret)
	_, err = tx.ExecContext(ctx, `INSERT INTO sso_session (sid,account_id,fingerprint_version,cookie_digest,auth_epoch,
		credential_epoch,recovery_generation,authenticated_at,expires_at) VALUES (?,?,?,?,?,?,?,?,?)`, state.id[:], account[:],
		fp.Version, fp.Digest[:], epoch, state.credentialEpoch, state.generation, now, state.expiresAt)
	return state, secret, err
}

func callback(i interaction, param, value string) string {
	target, _ := url.Parse(i.redirect)
	query := target.Query()
	query.Set(param, value)
	query.Set("state", i.state)
	target.RawQuery = query.Encode()
	return target.String()
}

func validCallback(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" || len(raw) > 2048 {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	return u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())
}
