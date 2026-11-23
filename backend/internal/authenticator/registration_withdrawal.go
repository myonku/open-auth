package authenticator

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
	"open-auth/internal/engine"
)

func (p *Platform) WithdrawRegistration(ctx context.Context, code, key string) (Result, error) {
	current, err := p.RegistrationResult(ctx, code)
	if err != nil {
		return Result{}, err
	}
	return p.operation(ctx, "registration:"+fingerprintHex(p.keys.Make("registration-scope", code)), "withdraw_registration", key, current.ID,
		func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (Result, error) {
			r, err := loadApproval(ctx, tx, current.ID, false)
			if err != nil {
				return Result{}, err
			}
			if _, _, err := lockOrganization(ctx, tx, r.target, false); err != nil {
				return Result{}, err
			}
			r, err = loadApproval(ctx, tx, r.id, true)
			if err != nil {
				return Result{}, err
			}
			if r.kind != "register" || r.state != "pending" || r.expired {
				return Result{}, ErrConflict
			}
			var live bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM registration_verification_session
			WHERE submitted_request_id=? AND expires_at>UTC_TIMESTAMP(6))`, r.id[:]).Scan(&live); err != nil {
				return Result{}, err
			}
			if !live {
				return Result{}, engine.ErrGrant
			}
			if _, err := tx.ExecContext(ctx, `UPDATE approval_request SET state='withdrawn',version=version+1,resolved_at=UTC_TIMESTAMP(6),
			resolution_code='withdrawn' WHERE id=?`, r.id[:]); err != nil {
				return Result{}, err
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM email_claim WHERE request_id=? AND kind='registration'", r.id[:]); err != nil {
				return Result{}, err
			}
			return Result{ID: r.id, State: "withdrawn"}, writeAudit(ctx, tx, Actor{}, r.target, uuid.Nil, uuid.Nil, op, "withdraw_registration")
		})
}
