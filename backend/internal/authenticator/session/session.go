package session

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/account"
	"open-auth/internal/dbx"
)

type Actor struct {
	ID, Session, SID uuid.UUID
	System           bool
}

const onlineSession = `SELECT m.id,m.account_id,m.sid,m.csrf_fingerprint_version,m.csrf_digest,EXISTS(SELECT 1 FROM system_admin sa WHERE sa.account_id=a.id)
	FROM management_session m JOIN account a ON a.id=m.account_id JOIN recovery_state g ON g.singleton=1
	JOIN sso_session s ON s.sid=m.sid AND s.account_id=a.id
	WHERE m.ended_at IS NULL AND m.expires_at>UTC_TIMESTAMP(6) AND s.ended_at IS NULL AND s.expires_at>UTC_TIMESTAMP(6)
	AND m.session_epoch=a.session_epoch AND m.recovery_generation=g.generation AND a.state='active' AND NOT a.frozen AND `

func (p *Service) Authenticate(ctx context.Context, cookie, csrf string, write bool) (Actor, error) {
	if len(cookie) != 43 {
		return Actor{}, authenticator.ErrSession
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
		dbx.RequestAudit(ctx).Actor = a.ID
		if write && (len(csrf) != 43 || !p.keys.Matches(version, digest, "management-csrf", csrf)) {
			return Actor{}, authenticator.ErrForbidden
		}
		return a, nil
	}
	return Actor{}, authenticator.ErrSession
}

func LockActor(ctx context.Context, tx *sql.Tx, a Actor) error {
	if a.ID == uuid.Nil || a.Session == uuid.Nil {
		return authenticator.ErrSession
	}
	if err := account.Lock(ctx, tx, a.ID); err != nil {
		return err
	}
	return RecheckActor(ctx, tx, a)
}

func RecheckActor(ctx context.Context, tx *sql.Tx, a Actor) error {
	var current Actor
	var version uint16
	var digest []byte
	err := tx.QueryRowContext(ctx, onlineSession+"m.id=? AND m.account_id=?", a.Session[:], a.ID[:]).
		Scan(&current.Session, &current.ID, &current.SID, &version, &digest, &current.System)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && a != current) {
		return authenticator.ErrSession
	}
	return err
}

func (p *Service) Logout(ctx context.Context, a Actor) error {
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := LockActor(ctx, tx, a); err != nil {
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
