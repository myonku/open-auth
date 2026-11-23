package authenticator

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/google/uuid"
	"open-auth/internal/dbx"

	"open-auth/internal/engine"
)

type EmailRequest struct {
	Email    string `json:"email"`
	Password string `json:"current_password"`
	Code     string `json:"verification_code"`
}

func (p *Platform) StartEmail(ctx context.Context, a Actor, key string, in EmailRequest) (Result, error) {
	display, normalized, err := normalizeAddress(in.Email)
	if err != nil {
		return Result{}, err
	}
	purpose, scope := "register", "register-email:"+fingerprintHex(p.keys.Make("email-scope", normalized))
	var proof engine.PreparedPassword
	if a.ID != uuid.Nil {
		if a.System {
			return Result{}, ErrForbidden
		}
		purpose, scope = "bind", a.ID.String()
		proof, err = p.engine.CheckCurrentPassword(ctx, a.ID, in.Password, "verify-email")
		if err != nil {
			return Result{}, err
		}
	}
	return p.operation(ctx, scope, "verify_email", key, normalized, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (Result, error) {
		result := Result{ID: op, State: "accepted"}
		var emailVersion uint64
		var expected any
		if a.ID != uuid.Nil {
			if err := lockActor(ctx, tx, a); err != nil {
				return Result{}, err
			}
			if err := p.engine.CheckPasswordProof(ctx, tx, a.ID, proof); err != nil {
				return Result{}, err
			}
			if err := tx.QueryRowContext(ctx, "SELECT email_version FROM account WHERE id=?", a.ID[:]).Scan(&emailVersion); err != nil {
				return Result{}, err
			}
			expected = emailVersion
		}
		var unavailable, recent bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM email_claim WHERE normalized=? AND
			(expires_at IS NULL OR expires_at>UTC_TIMESTAMP(6))),
			EXISTS(SELECT 1 FROM email_challenge WHERE normalized=? AND purpose=? AND live_slot=1
				AND created_at>TIMESTAMPADD(MINUTE,-2,UTC_TIMESTAMP(6)))`, normalized, normalized, purpose).Scan(&unavailable, &recent); err != nil {
			return Result{}, err
		}
		if unavailable || recent {
			return result, nil
		}
		if _, err := tx.ExecContext(ctx, "UPDATE email_challenge SET cancelled_at=UTC_TIMESTAMP(6) WHERE normalized=? AND purpose=? AND live_slot=1", normalized, purpose); err != nil {
			return Result{}, err
		}
		id := uuid.New()
		code := opaque()
		fp := p.keys.Make("email-verification", code)
		_, err := tx.ExecContext(ctx, `INSERT INTO email_challenge (id,fingerprint_version,digest,purpose,normalized,account_id,expected_email_version,created_at,expires_at)
			VALUES (?,?,?,?,?,?,?,UTC_TIMESTAMP(6),TIMESTAMPADD(MINUTE,30,UTC_TIMESTAMP(6)))`, id[:], fp.Version, fp.Digest[:], purpose, normalized, dbx.NullableID(a.ID), expected)
		if domainError(err) == ErrConflict {
			return result, nil
		}
		if err != nil {
			return Result{}, err
		}
		if err := p.enqueueMail(ctx, tx, op, a.ID, emailVersion, "verify_address", display, id, code); err != nil {
			return Result{}, err
		}
		return result, writeAudit(ctx, tx, a, uuid.Nil, a.ID, uuid.Nil, op, "verify_email")
	})
}

func (p *Platform) findChallenge(ctx context.Context, tx *sql.Tx, code, purpose string, account uuid.UUID, version uint64) (uuid.UUID, string, error) {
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

func (p *Platform) SetEmail(ctx context.Context, a Actor, key string, in EmailRequest) (Result, error) {
	if a.System {
		return Result{}, ErrForbidden
	}
	proof, err := p.engine.CheckCurrentPassword(ctx, a.ID, in.Password, "set-email")
	if err != nil {
		return Result{}, err
	}
	input := struct{ Code, Email string }{fingerprintHex(p.keys.Make("email-request", in.Code)), in.Email}
	return p.operation(ctx, a.ID.String(), "set_email", key, input, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (Result, error) {
		if err := lockActor(ctx, tx, a); err != nil {
			return Result{}, err
		}
		if err := p.engine.CheckPasswordProof(ctx, tx, a.ID, proof); err != nil {
			return Result{}, err
		}
		state, err := readCredentialState(ctx, tx, a.ID)
		if err != nil {
			return Result{}, err
		}
		var old string
		err = tx.QueryRowContext(ctx, "SELECT display_email FROM email_claim WHERE account_id=? AND kind='bound' FOR UPDATE", a.ID[:]).Scan(&old)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return Result{}, err
		}
		var challenge uuid.UUID
		var display, normalized string
		if in.Code != "" || in.Email != "" {
			display, normalized, err = normalizeAddress(in.Email)
			if err != nil {
				return Result{}, err
			}
			var verified string
			challenge, verified, err = p.findChallenge(ctx, tx, in.Code, "bind", a.ID, state.emailVersion)
			if err != nil {
				return Result{}, err
			}
			if verified != normalized {
				return Result{}, engine.ErrGrant
			}
		} else if old == "" {
			return Result{ID: a.ID, State: "completed"}, nil
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM email_claim WHERE account_id=? AND kind='bound'", a.ID[:]); err != nil {
			return Result{}, err
		}
		if challenge != uuid.Nil {
			if _, err := tx.ExecContext(ctx, "DELETE FROM email_claim WHERE normalized=? AND expires_at<=UTC_TIMESTAMP(6)", normalized); err != nil {
				return Result{}, err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO email_claim (normalized,display_email,kind,account_id,created_at,verified_at)
				VALUES (?,?,'bound',?,UTC_TIMESTAMP(6),UTC_TIMESTAMP(6))`, normalized, display, a.ID[:]); err != nil {
				return Result{}, err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE email_challenge SET consumed_at=UTC_TIMESTAMP(6) WHERE id=?", challenge[:]); err != nil {
				return Result{}, err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE account SET email_version=email_version+1 WHERE id=?", a.ID[:]); err != nil {
			return Result{}, err
		}
		if err := endCredentials(ctx, tx, a.ID); err != nil {
			return Result{}, err
		}
		if old != "" {
			if err := p.enqueueMail(ctx, tx, op, a.ID, state.emailVersion+1, "address_changed", old, uuid.Nil, ""); err != nil {
				return Result{}, err
			}
		}
		return Result{ID: a.ID, State: "completed"}, writeAudit(ctx, tx, a, uuid.Nil, a.ID, uuid.Nil, op, "set_email")
	})
}

type Registration struct {
	Org     uuid.UUID `json:"organization_id"`
	Display string    `json:"display_name"`
	Code    string    `json:"verification_code"`
}

func (p *Platform) Register(ctx context.Context, key string, in Registration) (Result, error) {
	in.Display = strings.TrimSpace(in.Display)
	if in.Display == "" || len([]rune(in.Display)) > 160 || len(in.Code) != 43 {
		return Result{}, engine.ErrInput
	}
	scope := p.keys.Make("registration-scope", in.Code)
	inHash := struct {
		Org     uuid.UUID
		Display string
	}{in.Org, in.Display}
	return p.operation(ctx, "registration:"+stringHex(scope.Digest[:]), "register", key, inHash, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (Result, error) {
		org, base, err := lockOrganization(ctx, tx, in.Org, true)
		if err != nil {
			return Result{}, err
		}
		if org.Kind != "department" {
			return Result{}, ErrForbidden
		}
		challenge, normalized, err := p.findChallenge(ctx, tx, in.Code, "register", uuid.Nil, 0)
		if err != nil {
			return Result{}, err
		}
		id := uuid.New()
		if _, err := tx.ExecContext(ctx, `INSERT INTO approval_request (id,kind,declared_base_id,requested_display_name,target_org_id,state,created_at,expires_at)
			VALUES (?,'register',?,?,?,'pending',UTC_TIMESTAMP(6),TIMESTAMPADD(DAY,7,UTC_TIMESTAMP(6)))`,
			id[:], base[:], in.Display, org.ID[:]); err != nil {
			return Result{}, err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM email_claim WHERE normalized=? AND expires_at<=UTC_TIMESTAMP(6)", normalized); err != nil {
			return Result{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO email_claim (normalized,display_email,kind,request_id,created_at,verified_at,expires_at)
			VALUES (?,?,'registration',?,UTC_TIMESTAMP(6),UTC_TIMESTAMP(6),TIMESTAMPADD(DAY,7,UTC_TIMESTAMP(6)))`, normalized, normalized, id[:]); err != nil {
			return Result{}, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE email_challenge SET consumed_at=UTC_TIMESTAMP(6) WHERE id=?", challenge[:]); err != nil {
			return Result{}, err
		}
		flow := uuid.New()
		fp := p.keys.Make("registration-result", in.Code)
		if _, err := tx.ExecContext(ctx, `INSERT INTO registration_verification_session (id,challenge_id,fingerprint_version,digest,submitted_request_id,created_at,expires_at)
			VALUES (?,?,?,?,?,UTC_TIMESTAMP(6),TIMESTAMPADD(MINUTE,30,UTC_TIMESTAMP(6)))`, flow[:], challenge[:], fp.Version, fp.Digest[:], id[:]); err != nil {
			return Result{}, err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO approval_step (request_id,side,org_id) VALUES (?,'target',?)", id[:], org.ID[:]); err != nil {
			return Result{}, err
		}
		return Result{ID: id, State: "pending"}, writeAudit(ctx, tx, Actor{}, org.ID, uuid.Nil, uuid.Nil, op, "register")
	})
}

func (p *Platform) RegistrationResult(ctx context.Context, code string) (Result, error) {
	var result Result
	if len(code) != 43 {
		return result, ErrMissing
	}
	for _, fp := range p.keys.Candidates("registration-result", code) {
		err := p.db.QueryRowContext(ctx, `SELECT r.id,IF(r.state='pending' AND r.expires_at<=UTC_TIMESTAMP(6),'expired',r.state)
			FROM registration_verification_session s JOIN approval_request r ON r.id=s.submitted_request_id
			WHERE s.fingerprint_version=? AND s.digest=? AND s.expires_at>UTC_TIMESTAMP(6)`, fp.Version, fp.Digest[:]).Scan(&result.ID, &result.State)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		return result, err
	}
	return result, ErrMissing
}

func (p *Platform) OpenRegistration(ctx context.Context) ([]Organization, error) {
	rows, err := p.db.QueryContext(ctx, `SELECT o.id,o.parent_id,o.kind,o.name,o.state,o.version FROM organization o
		LEFT JOIN organization b ON b.id=o.parent_id WHERE o.state='active' AND (o.kind='base' OR (o.kind='department' AND b.state='active'))
		ORDER BY o.name,o.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanOrganizations(rows)
}

func scanOrganizations(rows *sql.Rows) ([]Organization, error) {
	result := []Organization{}
	for rows.Next() {
		var o Organization
		if err := rows.Scan(&o.ID, &o.Parent, &o.Kind, &o.Name, &o.State, &o.Version); err != nil {
			return nil, err
		}
		result = append(result, o)
	}
	return result, rows.Err()
}
