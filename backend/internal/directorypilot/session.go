package directorypilot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/oauth2"
	"open-auth/appdirectory"
	"open-auth/appinbox"
	"open-auth/internal/config"
	"open-auth/internal/config/secret"
)

var loginSyntax = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,63}$`)
var errLocalSession = errors.New("local login state has changed")

const nonceDigestPrefix = "sha256:"

func nonceDigest(nonce string) string {
	hash := sha256.Sum256([]byte(nonce))
	return nonceDigestPrefix + base64.RawURLEncoding.EncodeToString(hash[:])
}

func validLogin(login, password string) bool {
	return loginSyntax.MatchString(login) && len(password) >= 15 && len(password) <= 72
}

type admission struct {
	appinbox.Admission
	Issuer      string `json:"issuer"`
	Reference   string `json:"admission_ref"`
	DisplayName string `json:"display_name"`
}

type person struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"display_name"`
}

type currentSession struct {
	person
	admission *admission
	digest    [32]byte
}

func (p *Service) cookie(w http.ResponseWriter, part, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: p.cookieName(part), Value: value, Path: "/", MaxAge: age, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: strings.HasPrefix(p.cfg.Origin, "https://")})
}

func (p *Service) cookieName(part string) string {
	prefix := "p06_"
	if strings.HasPrefix(p.cfg.Origin, "https://") {
		prefix = "__Host-" + prefix
	}
	return prefix + p.cfg.Preset + "_" + part
}

func (p *Service) start(w http.ResponseWriter, r *http.Request) {
	raw, state, nonce, verifier := secret.Opaque(), secret.Opaque(), secret.Opaque(), oauth2.GenerateVerifier()
	expectedNonce := nonce
	options := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier)}
	if refs, quick := r.URL.Query()[config.LaunchParameter]; quick {
		if len(refs) != 1 || len(refs[0]) != 43 {
			fail(w, http.StatusBadRequest)
			return
		}
		ref := refs[0]
		hash := sha256.Sum256([]byte(ref))
		nonce = "oa_launch." + base64.RawURLEncoding.EncodeToString(hash[:]) + "." + nonce
		expectedNonce = nonceDigest(nonce)
		options = append(options, oauth2.SetAuthURLParam("prompt", "none"), oauth2.SetAuthURLParam(config.LaunchParameter, ref))
	}
	digest := sha256.Sum256([]byte(raw))
	if _, err := p.db.ExecContext(r.Context(), `INSERT INTO pilot_flow VALUES (?,?,?,?,TIMESTAMPADD(MINUTE,5,UTC_TIMESTAMP(6)))`,
		digest[:], state, expectedNonce, verifier); err != nil {
		fail(w, 503)
		return
	}
	p.cookie(w, "flow", raw, 300)
	http.Redirect(w, r, p.oauth.AuthCodeURL(state, append(options, oidc.Nonce(nonce))...), http.StatusSeeOther)
}

func (p *Service) consumeFlow(ctx context.Context, raw, state string) (string, string, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback()
	digest := sha256.Sum256([]byte(raw))
	var nonce, verifier string
	if err := tx.QueryRowContext(ctx, `SELECT nonce,verifier FROM pilot_flow WHERE digest=? AND state=? AND expires>UTC_TIMESTAMP(6) FOR UPDATE`,
		digest[:], state).Scan(&nonce, &verifier); err != nil {
		return "", "", err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM pilot_flow WHERE digest=?", digest[:]); err != nil {
		return "", "", err
	}
	return nonce, verifier, tx.Commit()
}

func (p *Service) callback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	flow, err := r.Cookie(p.cookieName("flow"))
	if err != nil || len(flow.Value) != 43 || len(q["state"]) != 1 || len(q["code"]) != 1 || q.Has("error") {
		fail(w, 401)
		return
	}
	p.cookie(w, "flow", "", -1)
	expectedNonce, pkce, err := p.consumeFlow(ctx, flow.Value, q.Get("state"))
	if err != nil {
		fail(w, 401)
		return
	}
	token, err := p.oauth.Exchange(oidc.ClientContext(ctx, p.http), q.Get("code"), oauth2.VerifierOption(pkce))
	if err != nil {
		fail(w, 401)
		return
	}
	raw, _ := token.Extra("id_token").(string)
	identity, err := p.verify.Verify(ctx, raw)
	if err != nil {
		fail(w, 401)
		return
	}
	actualNonce := identity.Nonce
	if strings.HasPrefix(expectedNonce, nonceDigestPrefix) {
		actualNonce = nonceDigest(actualNonce)
	}
	if actualNonce != expectedNonce {
		fail(w, 401)
		return
	}
	var granted admission
	if err := p.call(ctx, "/admissions", map[string]any{"access_token": token.AccessToken, "ttl_seconds": 3600}, &granted); err != nil ||
		granted.Registration != p.cfg.Registration.String() || granted.Subject != identity.Subject || granted.Issuer != identity.Issuer {
		fail(w, 403)
		return
	}
	id, err := p.mapOIDC(ctx, granted)
	if err != nil {
		fail(w, 403)
		return
	}
	if err := p.saveSession(w, r, id, &granted, nil); err != nil {
		fail(w, 503)
		return
	}
	http.Redirect(w, r, "/protected", http.StatusSeeOther)
}

func (p *Service) mapOIDC(ctx context.Context, a admission) (string, error) {
	var id string
	if p.cfg.Preset == Administrative {
		status, ok := p.activePolicy(ctx)
		if !ok || !status.Ready || status.Permission != "mirror" {
			return "", errors.New("directory projection unavailable")
		}
		err := p.db.QueryRowContext(ctx, `SELECT m.id FROM pilot_person m
			JOIN open_auth_directory_person p ON p.issuer=m.issuer AND p.subject=m.subject
			JOIN open_auth_directory_state d ON d.registration_id=p.registration_id
			WHERE p.registration_id=? AND d.epoch=? AND d.active AND p.state='active' AND NOT p.frozen
			AND m.kind='mapped' AND m.issuer=? AND m.subject=? AND m.enabled`,
			p.cfg.Registration.String(), status.Epoch.String(), a.Issuer, a.Subject).Scan(&id)
		return id, err
	}
	name := a.DisplayName
	if name == "" {
		name = "OpenAuth user"
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO pilot_person (id,kind,display_name,issuer,subject) VALUES (?,'mapped',?,?,?)
		ON DUPLICATE KEY UPDATE id=id`, uuid.NewString(), name, a.Issuer, a.Subject)
	if err != nil {
		return "", err
	}
	if err := tx.QueryRowContext(ctx, `SELECT id FROM pilot_person WHERE issuer=? AND subject=? AND kind='mapped' AND enabled`, a.Issuer, a.Subject).Scan(&id); err != nil {
		return "", err
	}
	if _, ok := p.activePolicy(ctx); !ok {
		return "", errors.New("production personnel policy unavailable")
	}
	return id, tx.Commit()
}

func (p *Service) localLogin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in struct{ Login, Password string }
	if !read(w, r, &in) || !validLogin(in.Login, in.Password) {
		fail(w, 401)
		return
	}
	var id, kind string
	var hash []byte
	err := p.db.QueryRowContext(ctx, `SELECT id,kind,password_hash FROM pilot_person WHERE login=? AND kind IN ('unmapped','maintenance') AND enabled`,
		in.Login).Scan(&id, &kind, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		hash = p.dummyHash
	}
	verified := bcrypt.CompareHashAndPassword(hash, []byte(in.Password)) == nil
	allowed := err == nil && verified && (kind == "maintenance" || p.unmappedAllowed(ctx))
	if allowed {
		err = p.saveSession(w, r, id, nil, hash)
		if err == nil {
			reply(w, 200, map[string]string{"id": id})
			return
		}
		if !errors.Is(err, errLocalSession) {
			fail(w, 503)
			return
		}
	}
	if err := pilotAudit(ctx, p.db, "", id, "local_login", "denied"); err != nil {
		fail(w, 503)
		return
	}
	fail(w, 401)
}

func (p *Service) unmappedAllowed(ctx context.Context) bool {
	if p.cfg.Preset != Production {
		return false
	}
	state, ok := p.activePolicy(ctx)
	return ok && state.LocalAccounts == "unmapped"
}

func (p *Service) saveSession(w http.ResponseWriter, r *http.Request, id string, granted *admission, localHash []byte) error {
	expires := time.Now().UTC().Add(time.Hour)
	var data []byte
	if granted != nil {
		expires = granted.ExpiresAt
		var err error
		data, err = json.Marshal(granted)
		if err != nil {
			return err
		}
	}
	ctx := r.Context()
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if granted == nil {
		var current []byte
		err := tx.QueryRowContext(ctx, `SELECT password_hash FROM pilot_person
			WHERE id=? AND kind IN ('unmapped','maintenance') AND enabled FOR UPDATE`, id).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && !bytes.Equal(current, localHash)) {
			return errLocalSession
		}
		if err != nil {
			return err
		}
		if err := pilotAudit(ctx, tx, id, id, "local_login", "allowed"); err != nil {
			return err
		}
	}
	if old, err := r.Cookie(p.cookieName("session")); err == nil {
		digest := sha256.Sum256([]byte(old.Value))
		if _, err := tx.ExecContext(ctx, "DELETE FROM pilot_session WHERE digest=?", digest[:]); err != nil {
			return err
		}
	}
	raw := secret.Opaque()
	digest := sha256.Sum256([]byte(raw))
	if _, err := tx.ExecContext(ctx, `INSERT INTO pilot_session VALUES (?,?,?,?)`, digest[:], id, data, expires); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	p.cookie(w, "session", raw, max(1, int(time.Until(expires).Seconds())))
	return nil
}

func (p *Service) current(w http.ResponseWriter, r *http.Request) (currentSession, bool) {
	ctx := r.Context()
	var current currentSession
	raw, err := r.Cookie(p.cookieName("session"))
	if err != nil || len(raw.Value) != 43 {
		fail(w, 401)
		return current, false
	}
	if p.directory.CredentialRejected() {
		fail(w, 403)
		return current, false
	}
	current.digest = sha256.Sum256([]byte(raw.Value))
	var data []byte
	var identity appdirectory.Identity
	err = p.db.QueryRowContext(ctx, `SELECT a.id,a.kind,a.display_name,COALESCE(a.issuer,''),COALESCE(a.subject,''),s.admission FROM pilot_session s
		JOIN pilot_person a ON a.id=s.person_id AND a.enabled WHERE s.digest=? AND s.expires>UTC_TIMESTAMP(6)`, current.digest[:]).
		Scan(&current.ID, &current.Kind, &current.Name, &identity.Issuer, &identity.Subject, &data)
	if err != nil {
		status := 503
		if errors.Is(err, sql.ErrNoRows) {
			status = 401
		}
		fail(w, status)
		return current, false
	}
	if current.Kind == "mapped" {
		var value admission
		if json.Unmarshal(data, &value) != nil || value.Issuer != identity.Issuer || value.Subject != identity.Subject {
			fail(w, 403)
			return current, false
		}
		allowed, err := p.inbox.Allows(ctx, value.Admission)
		if err != nil || !allowed {
			fail(w, 403)
			return current, false
		}
		current.admission = &value
	} else if current.Kind == "unmapped" && !p.unmappedAllowed(ctx) {
		fail(w, 403)
		return current, false
	}
	return current, true
}

func (p *Service) protected(w http.ResponseWriter, r *http.Request) {
	if current, ok := p.current(w, r); ok {
		reply(w, 200, current.person)
	}
}

func (p *Service) renew(w http.ResponseWriter, r *http.Request) {
	current, ok := p.current(w, r)
	if !ok {
		return
	}
	var next admission
	if current.admission == nil || p.call(r.Context(), "/admissions/renew", map[string]string{"admission_ref": current.admission.Reference}, &next) != nil ||
		next.Issuer != current.admission.Issuer || next.Subject != current.admission.Subject || next.Registration != p.cfg.Registration.String() {
		fail(w, 403)
		return
	}
	if err := p.saveSession(w, r, current.ID, &next, nil); err != nil {
		fail(w, 503)
		return
	}
	reply(w, 200, current.person)
}

func pilotAudit(ctx context.Context, q interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, actor, person, action, outcome string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO pilot_audit (id,actor_id,person_id,action,outcome,occurred_at)
		VALUES (?,NULLIF(?,''),NULLIF(?,''),?,?,UTC_TIMESTAMP(6))`, uuid.NewString(), actor, person, action, outcome)
	return err
}
