package credential

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/account"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/config/secret"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type EmailRequest struct {
	Email    string `json:"email"`
	Password string `json:"current_password"`
	Code     string `json:"verification_code"`
}

func (p *Service) StartEmail(ctx context.Context, a session.Actor, key string, in EmailRequest) (operation.Result, error) {
	display, normalized, err := NormalizeAddress(in.Email)
	if err != nil {
		return operation.Result{}, err
	}
	purpose, scope := "register", "register-email:"+secret.FingerprintHex(p.keys.Make("email-scope", normalized))
	var proof engine.PreparedPassword
	if a.ID != uuid.Nil {
		if a.System {
			return operation.Result{}, authenticator.ErrForbidden
		}
		purpose, scope = "bind", a.ID.String()
		proof, err = p.engine.CheckCurrentPassword(ctx, a.ID, in.Password, "verify-email")
		if err != nil {
			return operation.Result{}, err
		}
	}
	return p.operations.Run(ctx, scope, "verify_email", key, normalized, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		result := operation.Result{ID: op, State: "accepted"}
		var emailVersion uint64
		var expected any
		if a.ID != uuid.Nil {
			if err := session.LockActor(ctx, tx, a); err != nil {
				return operation.Result{}, err
			}
			if err := p.engine.CheckPasswordProof(ctx, tx, a.ID, proof); err != nil {
				return operation.Result{}, err
			}
			if err := tx.QueryRowContext(ctx, "SELECT email_version FROM account WHERE id=?", a.ID[:]).Scan(&emailVersion); err != nil {
				return operation.Result{}, err
			}
			expected = emailVersion
		}
		var unavailable, recent bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM email_claim WHERE normalized=?
			AND (expires_at IS NULL OR expires_at>UTC_TIMESTAMP(6)) AND (?<>'register' OR kind<>'registration')),
			EXISTS(SELECT 1 FROM email_challenge WHERE normalized=? AND purpose=? AND live_slot=1
				AND created_at>TIMESTAMPADD(MINUTE,-2,UTC_TIMESTAMP(6)))`, normalized, purpose, normalized, purpose).Scan(&unavailable, &recent); err != nil {
			return operation.Result{}, err
		}
		if unavailable || recent {
			return result, nil
		}
		if _, err := tx.ExecContext(ctx, "UPDATE email_challenge SET cancelled_at=UTC_TIMESTAMP(6) WHERE normalized=? AND purpose=? AND live_slot=1", normalized, purpose); err != nil {
			return operation.Result{}, err
		}
		id := uuid.New()
		code := secret.Opaque()
		fp := p.keys.Make("email-verification", code)
		_, err := tx.ExecContext(ctx, `INSERT INTO email_challenge (id,fingerprint_version,digest,purpose,normalized,account_id,expected_email_version,created_at,expires_at)
			VALUES (?,?,?,?,?,?,?,UTC_TIMESTAMP(6),TIMESTAMPADD(MINUTE,30,UTC_TIMESTAMP(6)))`, id[:], fp.Version, fp.Digest[:], purpose, normalized, dbx.NullableID(a.ID), expected)
		if operation.DomainError(err) == authenticator.ErrConflict {
			return result, nil
		}
		if err != nil {
			return operation.Result{}, err
		}
		if err := p.enqueueMail(ctx, tx, op, a.ID, emailVersion, "verify_address", display, id, code); err != nil {
			return operation.Result{}, err
		}
		return result, operation.Audit(ctx, tx, a.ID, uuid.Nil, a.ID, uuid.Nil, op, "verify_email")
	})
}

func (p *Service) LockVerifiedAddress(ctx context.Context, tx *sql.Tx, code, purpose string, account uuid.UUID, version uint64) (uuid.UUID, string, error) {
	if len(code) != 43 {
		return uuid.Nil, "", engine.ErrGrant
	}
	for _, fp := range p.keys.Candidates("email-verification", code) {
		var id, target uuid.UUID
		var address string
		var expected sql.Null[uint64]
		err := tx.QueryRowContext(ctx, `SELECT id,normalized,account_id,expected_email_version FROM email_challenge WHERE fingerprint_version=? AND digest=? AND purpose=?
			AND live_slot=1 AND expires_at>UTC_TIMESTAMP(6) FOR UPDATE`, fp.Version, fp.Digest[:], purpose).Scan(&id, &address, &target, &expected)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return uuid.Nil, "", err
		}
		if account != target || (expected.Valid && expected.V != version) {
			return uuid.Nil, "", engine.ErrGrant
		}
		return id, address, nil
	}
	return uuid.Nil, "", engine.ErrGrant
}

func (p *Service) SetEmail(ctx context.Context, a session.Actor, key string, in EmailRequest) (operation.Result, error) {
	if a.System {
		return operation.Result{}, authenticator.ErrForbidden
	}
	proof, err := p.engine.CheckCurrentPassword(ctx, a.ID, in.Password, "set-email")
	if err != nil {
		return operation.Result{}, err
	}
	input := struct{ Code, Email string }{secret.FingerprintHex(p.keys.Make("email-request", in.Code)), in.Email}
	return p.operations.Run(ctx, a.ID.String(), "set_email", key, input, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		if err := session.LockActor(ctx, tx, a); err != nil {
			return operation.Result{}, err
		}
		if err := p.engine.CheckPasswordProof(ctx, tx, a.ID, proof); err != nil {
			return operation.Result{}, err
		}
		state, err := readCredentialState(ctx, tx, a.ID)
		if err != nil {
			return operation.Result{}, err
		}
		var old string
		err = tx.QueryRowContext(ctx, "SELECT display_email FROM email_claim WHERE account_id=? AND kind='bound' FOR UPDATE", a.ID[:]).Scan(&old)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return operation.Result{}, err
		}
		var challenge uuid.UUID
		var display, normalized string
		if in.Code != "" || in.Email != "" {
			display, normalized, err = NormalizeAddress(in.Email)
			if err != nil {
				return operation.Result{}, err
			}
			var verified string
			challenge, verified, err = p.LockVerifiedAddress(ctx, tx, in.Code, "bind", a.ID, state.emailVersion)
			if err != nil {
				return operation.Result{}, err
			}
			if verified != normalized {
				return operation.Result{}, engine.ErrGrant
			}
		} else if old == "" {
			return operation.Result{ID: a.ID, State: "completed"}, nil
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM email_claim WHERE account_id=? AND kind='bound'", a.ID[:]); err != nil {
			return operation.Result{}, err
		}
		if challenge != uuid.Nil {
			if _, err := tx.ExecContext(ctx, "DELETE FROM email_claim WHERE normalized=? AND expires_at<=UTC_TIMESTAMP(6)", normalized); err != nil {
				return operation.Result{}, err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO email_claim (normalized,display_email,kind,account_id,created_at,verified_at)
				VALUES (?,?,'bound',?,UTC_TIMESTAMP(6),UTC_TIMESTAMP(6))`, normalized, display, a.ID[:]); err != nil {
				return operation.Result{}, err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE email_challenge SET consumed_at=UTC_TIMESTAMP(6) WHERE id=?", challenge[:]); err != nil {
				return operation.Result{}, err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE account SET email_version=email_version+1 WHERE id=?", a.ID[:]); err != nil {
			return operation.Result{}, err
		}
		if err := account.InvalidateCredentials(ctx, tx, a.ID); err != nil {
			return operation.Result{}, err
		}
		if old != "" {
			if err := p.enqueueMail(ctx, tx, op, a.ID, state.emailVersion+1, "address_changed", old, uuid.Nil, ""); err != nil {
				return operation.Result{}, err
			}
		}
		return operation.Result{ID: a.ID, State: "completed"}, operation.Audit(ctx, tx, a.ID, uuid.Nil, a.ID, uuid.Nil, op, "set_email")
	})
}
