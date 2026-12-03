package platform

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/organization"
	"open-auth/internal/config/secret"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type Registration struct {
	Org     uuid.UUID `json:"organization_id"`
	Display string    `json:"display_name"`
	Code    string    `json:"verification_code"`
}

func (p *Service) Register(ctx context.Context, key string, in Registration) (operation.Result, error) {
	in.Display = strings.TrimSpace(in.Display)
	if in.Display == "" || len([]rune(in.Display)) > 160 || len(in.Code) != 43 {
		return operation.Result{}, engine.ErrInput
	}
	scope := p.keys.Make("registration-scope", in.Code)
	inHash := struct {
		Org     uuid.UUID
		Display string
	}{in.Org, in.Display}
	return p.Operations.Run(ctx, "registration:"+hex.EncodeToString(scope.Digest[:]), "register", key, inHash, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		org, base, err := organization.LockCandidate(ctx, tx, in.Org)
		if err != nil {
			return operation.Result{}, err
		}
		if org.Kind != "department" {
			return operation.Result{}, authenticator.ErrForbidden
		}
		challenge, normalized, err := p.Credentials.LockVerifiedAddress(ctx, tx, in.Code, "register", uuid.Nil, 0)
		if err != nil {
			return operation.Result{}, err
		}
		id := uuid.New()
		if _, err := tx.ExecContext(ctx, `INSERT INTO approval_request (id,kind,declared_base_id,requested_display_name,target_org_id,state,created_at,expires_at)
			VALUES (?,'register',?,?,?,'pending',UTC_TIMESTAMP(6),TIMESTAMPADD(DAY,7,UTC_TIMESTAMP(6)))`,
			id[:], base[:], in.Display, org.ID[:]); err != nil {
			return operation.Result{}, err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM email_claim WHERE normalized=? AND expires_at<=UTC_TIMESTAMP(6)", normalized); err != nil {
			return operation.Result{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO email_claim (normalized,display_email,kind,request_id,created_at,verified_at,expires_at)
			VALUES (?,?,'registration',?,UTC_TIMESTAMP(6),UTC_TIMESTAMP(6),TIMESTAMPADD(DAY,7,UTC_TIMESTAMP(6)))`, normalized, normalized, id[:]); err != nil {
			var duplicate *mysql.MySQLError
			if !errors.As(err, &duplicate) || duplicate.Number != 1062 {
				return operation.Result{}, err
			}
			// Preserve the anonymous response for occupied addresses and record a replayable receipt.
			if _, err := tx.ExecContext(ctx, "DELETE FROM approval_request WHERE id=?", id[:]); err != nil {
				return operation.Result{}, err
			}
			return operation.Result{State: "accepted"}, nil
		}
		if err := p.saveRegistrationSession(ctx, tx, id, challenge, in.Code); err != nil {
			return operation.Result{}, err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO approval_step (request_id,side,org_id) VALUES (?,'target',?)", id[:], org.ID[:]); err != nil {
			return operation.Result{}, err
		}
		if err := enqueueNotification(ctx, tx, id, 1, "approval", "target", ""); err != nil {
			return operation.Result{}, err
		}
		return operation.Result{ID: id, State: "pending"}, operation.Audit(ctx, tx, uuid.Nil, org.ID, uuid.Nil, uuid.Nil, op, "register")
	})
}

func (p *Service) RegistrationResult(ctx context.Context, code string) (operation.Result, error) {
	result, err := p.lookupRegistration(ctx, p.db, code)
	if len(code) != 43 || !errors.Is(err, authenticator.ErrMissing) {
		return result, err
	}
	result, err = p.refreshRegistrationSession(ctx, code)
	if errors.Is(err, engine.ErrGrant) {
		// A concurrent query may have consumed the same challenge and saved its session.
		return p.lookupRegistration(ctx, p.db, code)
	}
	return result, err
}

type registrationQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (p *Service) lookupRegistration(ctx context.Context, q registrationQuery, code string) (operation.Result, error) {
	var result operation.Result
	if len(code) != 43 {
		return result, authenticator.ErrMissing
	}
	for _, fp := range p.keys.Candidates("registration-result", code) {
		err := q.QueryRowContext(ctx, `SELECT r.id,IF(r.state='pending' AND r.expires_at<=UTC_TIMESTAMP(6),'expired',r.state)
			FROM registration_verification_session s JOIN approval_request r ON r.id=s.submitted_request_id
			WHERE s.fingerprint_version=? AND s.digest=? AND s.expires_at>UTC_TIMESTAMP(6)`, fp.Version, fp.Digest[:]).Scan(&result.ID, &result.State)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		return result, err
	}
	return result, authenticator.ErrMissing
}

func (p *Service) refreshRegistrationSession(ctx context.Context, code string) (operation.Result, error) {
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return operation.Result{}, err
	}
	defer tx.Rollback()
	challenge, normalized, err := p.Credentials.LockVerifiedAddress(ctx, tx, code, "register", uuid.Nil, 0)
	if err != nil {
		return operation.Result{}, err
	}
	var id, org uuid.UUID
	err = tx.QueryRowContext(ctx, `SELECT r.id,r.target_org_id FROM email_claim c JOIN approval_request r ON r.id=c.request_id
		WHERE c.normalized=? AND c.kind='registration' AND c.expires_at>UTC_TIMESTAMP(6)
		AND r.kind='register' AND r.state='pending' AND r.expires_at>UTC_TIMESTAMP(6) FOR UPDATE OF r`, normalized).Scan(&id, &org)
	if err != nil {
		return operation.Result{}, operation.DomainError(err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM registration_verification_session WHERE submitted_request_id=?", id[:]); err != nil {
		return operation.Result{}, err
	}
	if err := p.saveRegistrationSession(ctx, tx, id, challenge, code); err != nil {
		return operation.Result{}, err
	}
	if err := operation.Audit(ctx, tx, uuid.Nil, org, uuid.Nil, uuid.Nil, uuid.Nil, "refresh_registration_session"); err != nil {
		return operation.Result{}, err
	}
	return operation.Result{ID: id, State: "pending"}, tx.Commit()
}

func (p *Service) saveRegistrationSession(ctx context.Context, tx *sql.Tx, id, challenge uuid.UUID, code string) error {
	updated, err := tx.ExecContext(ctx, `UPDATE email_challenge SET consumed_at=UTC_TIMESTAMP(6)
		WHERE id=? AND live_slot=1 AND expires_at>UTC_TIMESTAMP(6)`, challenge[:])
	if err != nil {
		return err
	}
	n, err := updated.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return engine.ErrGrant
	}
	flow := uuid.New()
	fp := p.keys.Make("registration-result", code)
	_, err = tx.ExecContext(ctx, `INSERT INTO registration_verification_session (id,challenge_id,fingerprint_version,digest,submitted_request_id,created_at,expires_at)
		VALUES (?,?,?,?,?,UTC_TIMESTAMP(6),TIMESTAMPADD(MINUTE,30,UTC_TIMESTAMP(6)))`, flow[:], challenge[:], fp.Version, fp.Digest[:], id[:])
	return err
}

func (p *Service) OpenRegistration(ctx context.Context) ([]organization.Organization, error) {
	rows, err := p.db.QueryContext(ctx, `SELECT o.id,o.parent_id,o.kind,o.name,o.state,o.version FROM organization o
		LEFT JOIN organization b ON b.id=o.parent_id WHERE o.state='active' AND (o.kind='base' OR (o.kind='department' AND b.state='active'))
		ORDER BY o.name,o.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return organization.Scan(rows)
}

func (p *Service) WithdrawRegistration(ctx context.Context, code, key string) (operation.Result, error) {
	current, err := p.lookupRegistration(ctx, p.db, code)
	if err != nil {
		return operation.Result{}, err
	}
	return p.Operations.Run(ctx, "registration:"+secret.FingerprintHex(p.keys.Make("registration-scope", code)), "withdraw_registration", key, current.ID,
		func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
			r, err := loadApproval(ctx, tx, current.ID, false)
			if err != nil {
				return operation.Result{}, err
			}
			if _, _, err := organization.Lock(ctx, tx, r.target, false); err != nil {
				return operation.Result{}, err
			}
			r, err = loadApproval(ctx, tx, r.id, true)
			if err != nil {
				return operation.Result{}, err
			}
			if r.kind != "register" || r.state != "pending" || r.expired {
				return operation.Result{}, authenticator.ErrConflict
			}
			verified, err := p.lookupRegistration(ctx, tx, code)
			if err != nil {
				return operation.Result{}, err
			}
			if verified.ID != r.id {
				return operation.Result{}, authenticator.ErrMissing
			}
			if _, err := tx.ExecContext(ctx, `UPDATE approval_request SET state='withdrawn',version=version+1,resolved_at=UTC_TIMESTAMP(6),
			resolution_code='withdrawn' WHERE id=?`, r.id[:]); err != nil {
				return operation.Result{}, err
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM email_claim WHERE request_id=? AND kind='registration'", r.id[:]); err != nil {
				return operation.Result{}, err
			}
			return operation.Result{ID: r.id, State: "withdrawn"}, operation.Audit(ctx, tx, uuid.Nil, r.target, uuid.Nil, uuid.Nil, op, "withdraw_registration")
		})
}
