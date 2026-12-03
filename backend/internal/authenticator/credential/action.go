package credential

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/mail"
	"strings"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/account"
	"open-auth/internal/authenticator/directory"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/organization"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/config/secret"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type Service struct {
	db           *sql.DB
	engine       *engine.Service
	keys         secret.Fingerprints
	cipher       secret.PayloadCipher
	operations   *operation.Store
	actionOrigin string
}

func New(db *sql.DB, e *engine.Service, keys secret.Fingerprints, cipher secret.PayloadCipher, operations *operation.Store, actionOrigin string) *Service {
	return &Service{db: db, engine: e, keys: keys, cipher: cipher, operations: operations, actionOrigin: actionOrigin}
}

func NormalizeAddress(raw string) (string, string, error) {
	s := strings.TrimSpace(raw)
	m, err := mail.ParseAddress(s)
	if err != nil || m.Address != s || len(s) > 254 || strings.ContainsAny(s, "\r\n\t ") {
		return "", "", engine.ErrInput
	}
	for _, c := range s {
		if c < 33 || c > 126 {
			return "", "", engine.ErrInput
		}
	}
	return s, strings.ToLower(s), nil
}

type CredentialRequest struct {
	Org      uuid.UUID `json:"acting_org_id"`
	Purpose  string    `json:"purpose"`
	Channel  string    `json:"channel"`
	Reason   string    `json:"reason"`
	Verified bool      `json:"identity_verified"`
	Password string    `json:"current_password"`
	Email    string    `json:"email"`
	Version  *uint64   `json:"expected_version,string,omitempty"`
}

func (p *Service) IssueCredential(ctx context.Context, a session.Actor, id uuid.UUID, key string, in CredentialRequest) (operation.Result, error) {
	audit := dbx.RequestAudit(ctx)
	audit.ActingOrg, audit.ScopeOrg, audit.Subject = in.Org, in.Org, id
	if a.ID == id || !operation.ValidReason(in.Reason) || !in.Verified ||
		(in.Purpose != "activate" && in.Purpose != "reset" && in.Purpose != "change") ||
		(in.Channel != "email" && in.Channel != "in_person") || (in.Purpose == "change" && in.Channel != "email") ||
		(in.Purpose != "change" && in.Email != "") {
		return operation.Result{}, engine.ErrInput
	}
	proof, err := p.engine.CheckCurrentPassword(ctx, a.ID, in.Password, "issue-credential")
	if err != nil {
		return operation.Result{}, err
	}
	in.Password = ""
	var duty uuid.UUID
	return p.operations.RunChecked(ctx, a.ID.String(), "issue_credential", key, struct {
		Target uuid.UUID
		Input  CredentialRequest
	}{id, in}, func(ctx context.Context, tx *sql.Tx) error {
		if err := organization.LockTargetAccounts(ctx, tx, id, a.ID, in.Org); err != nil {
			return err
		}
		if err := session.RecheckActor(ctx, tx, a); err != nil {
			return err
		}
		duty, err = organization.CanManageAccount(ctx, tx, a, id, in.Org)
		if err != nil {
			return err
		}
		return p.engine.CheckPasswordProof(ctx, tx, a.ID, proof)
	}, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		if in.Version != nil {
			state, err := readCredentialState(ctx, tx, id)
			if err != nil {
				return operation.Result{}, err
			}
			if state.accountVersion != *in.Version {
				return operation.Result{}, authenticator.ErrVersion
			}
		}
		result, err := p.CreateAction(ctx, tx, a, id, in.Org, duty, op, in.Purpose, in.Channel, in.Reason, in.Email)
		if err != nil {
			return operation.Result{}, err
		}
		if err := operation.Audit(ctx, tx, a.ID, in.Org, id, uuid.Nil, op, "issue_"+in.Purpose, in.Reason); err != nil {
			return operation.Result{}, err
		}
		return result, nil
	})
}

type credentialState struct {
	state                                                                string
	accountVersion, emailVersion, authEpoch, credentialEpoch, generation uint64
}

func readCredentialState(ctx context.Context, tx *sql.Tx, id uuid.UUID) (credentialState, error) {
	var c credentialState
	err := tx.QueryRowContext(ctx, `SELECT a.state,a.version,a.email_version,a.auth_epoch,e.credential_epoch,g.generation FROM account a
		JOIN engine_subject e ON e.account_id=a.id JOIN recovery_state g ON g.singleton=1 WHERE a.id=?`,
		id[:]).Scan(&c.state, &c.accountVersion, &c.emailVersion, &c.authEpoch, &c.credentialEpoch, &c.generation)
	return c, operation.DomainError(err)
}

func (p *Service) CreateAction(ctx context.Context, tx *sql.Tx, a session.Actor, target, org, duty, op uuid.UUID, purpose, channel, reason, newEmail string) (operation.Result, error) {
	state, err := readCredentialState(ctx, tx, target)
	if err != nil {
		return operation.Result{}, err
	}
	if (state.state == "pending") != (purpose == "activate") {
		return operation.Result{}, authenticator.ErrConflict
	}
	if channel == "email" {
		var allowed bool
		if err := tx.QueryRowContext(ctx, "SELECT kind='standard' FROM account WHERE id=?", target[:]).Scan(&allowed); err != nil {
			return operation.Result{}, err
		}
		if !allowed {
			return operation.Result{}, authenticator.ErrForbidden
		}
	}
	var email string
	if purpose == "change" {
		var normalized string
		email, normalized, err = NormalizeAddress(newEmail)
		if err != nil {
			return operation.Result{}, err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM email_claim WHERE (account_id=? AND kind='reservation') OR (normalized=? AND expires_at<=UTC_TIMESTAMP(6))",
			target[:], normalized); err != nil {
			return operation.Result{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO email_claim (normalized,display_email,kind,account_id,created_at,expires_at)
			VALUES (?,?,'reservation',?,UTC_TIMESTAMP(6),TIMESTAMPADD(MINUTE,30,UTC_TIMESTAMP(6)))`, normalized, email, target[:]); err != nil {
			return operation.Result{}, err
		}
	} else if channel == "email" {
		kind := "bound"
		if purpose == "activate" {
			kind = "reservation"
		}
		if err := tx.QueryRowContext(ctx, `SELECT display_email FROM email_claim WHERE account_id=? AND kind=? AND
			(expires_at IS NULL OR expires_at>UTC_TIMESTAMP(6))`, target[:], kind).Scan(&email); err != nil {
			return operation.Result{}, operation.DomainError(err)
		}
	} else if purpose == "activate" {
		var reserved bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM email_claim WHERE account_id=? AND kind='reservation' AND expires_at>UTC_TIMESTAMP(6))",
			target[:]).Scan(&reserved); err != nil {
			return operation.Result{}, err
		}
		if reserved {
			return operation.Result{}, authenticator.ErrConflict
		}
	}
	id := uuid.New()
	code := secret.Opaque()
	fp := p.keys.Make("credential-action", code)
	if _, err := tx.ExecContext(ctx, "UPDATE credential_action SET cancelled_at=UTC_TIMESTAMP(6) WHERE account_id=? AND purpose=? AND live_slot=1", target[:], purpose); err != nil {
		return operation.Result{}, err
	}
	minutes := 30
	if purpose == "activate" {
		minutes = 1440
	}
	var reasonArg any
	if a.ID != uuid.Nil {
		reasonArg = reason
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO credential_action (id,account_id,purpose,channel,fingerprint_version,digest,target_email,
		expected_account_version,expected_email_version,expected_auth_epoch,expected_credential_epoch,recovery_generation,actor_id,actor_duty_id,acting_org_id,
		reason,issued_by_operation_id,created_at,expires_at) VALUES (?,?,?,?,?,?,NULLIF(?,''),?,?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP(6),TIMESTAMPADD(MINUTE,?,UTC_TIMESTAMP(6)))`,
		id[:], target[:], purpose, channel, fp.Version, fp.Digest[:], email, state.accountVersion, state.emailVersion, state.authEpoch, state.credentialEpoch,
		state.generation, dbx.NullableID(a.ID), dbx.NullableID(duty), organization.NullableDutyOrg(duty, org), reasonArg, op[:], minutes); err != nil {
		return operation.Result{}, err
	}
	result := operation.Result{ID: id, State: "awaiting_recipient"}
	if channel == "email" {
		if err := p.enqueueMail(ctx, tx, op, target, state.emailVersion, "credential_action", email, id, code); err != nil {
			return operation.Result{}, err
		}
		result.State = "mail_pending"
	} else {
		result.Action = code
	}
	return result, nil
}

func (p *Service) RecoverByEmail(ctx context.Context, email, key string) error {
	_, normalized, err := NormalizeAddress(email)
	if err != nil {
		return err
	}
	scope := p.keys.Make("recovery-scope", normalized)
	_, err = p.operations.Run(ctx, "recovery:"+hex.EncodeToString(scope.Digest[:]), "email_recovery", key, struct{}{}, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		out := operation.Result{ID: op, State: "accepted"}
		var id uuid.UUID
		err := tx.QueryRowContext(ctx, `SELECT c.account_id FROM email_claim c JOIN account a ON a.id=c.account_id WHERE c.normalized=? AND c.kind='bound'
			AND a.kind='standard' AND a.state<>'pending' AND NOT EXISTS(SELECT 1 FROM system_admin WHERE account_id=a.id)`, normalized).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return out, nil
		}
		if err != nil {
			return operation.Result{}, err
		}
		if err := account.Lock(ctx, tx, id); err != nil {
			return operation.Result{}, err
		}
		var verified bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM email_claim WHERE normalized=? AND kind='bound' AND account_id=?)",
			normalized, id[:]).Scan(&verified); err != nil {
			return operation.Result{}, err
		}
		if !verified {
			return out, nil
		}
		var recent bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM credential_action WHERE account_id=? AND purpose='reset' AND channel='email'
			AND live_slot=1 AND created_at>TIMESTAMPADD(MINUTE,-2,UTC_TIMESTAMP(6)))`, id[:]).Scan(&recent); err != nil {
			return operation.Result{}, err
		}
		if recent {
			return out, nil
		}
		if _, err := p.CreateAction(ctx, tx, session.Actor{}, id, uuid.Nil, uuid.Nil, op, "reset", "email", "", ""); err != nil {
			return operation.Result{}, err
		}
		return out, operation.Audit(ctx, tx, uuid.Nil, uuid.Nil, id, uuid.Nil, op, "email_recovery")
	})
	return err
}

func (p *Service) Redeem(ctx context.Context, code, password, key string) (operation.Result, error) {
	if len(code) != 43 {
		return operation.Result{}, engine.ErrGrant
	}
	prepared, err := p.engine.PreparePassword(ctx, password)
	if err != nil {
		return operation.Result{}, err
	}
	return p.redeem(ctx, code, key, secret.FingerprintHex(p.keys.Make("password-request", password)), prepared, false)
}

func (p *Service) RedeemEmailChange(ctx context.Context, code, key string) (operation.Result, error) {
	return p.redeem(ctx, code, key, "email", engine.PreparedPassword{}, true)
}

func (p *Service) redeem(ctx context.Context, code, key, input string, prepared engine.PreparedPassword, emailChange bool) (operation.Result, error) {
	if len(code) != 43 {
		return operation.Result{}, engine.ErrGrant
	}
	scope := p.keys.Make("credential-receipt", code)
	return p.operations.Run(ctx, "credential:"+hex.EncodeToString(scope.Digest[:]), "redeem", key, input, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		for _, fp := range p.keys.Candidates("credential-action", code) {
			var action, target, actor, duty, org uuid.UUID
			err := tx.QueryRowContext(ctx, `SELECT id,account_id,actor_id,actor_duty_id,acting_org_id FROM credential_action
				WHERE fingerprint_version=? AND digest=?`, fp.Version, fp.Digest[:]).Scan(&action, &target, &actor, &duty, &org)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return operation.Result{}, err
			}
			return p.consumeCredential(ctx, tx, action, target, actor, duty, org, op, prepared, emailChange)
		}
		return operation.Result{}, engine.ErrGrant
	})
}

func (p *Service) consumeCredential(ctx context.Context, tx *sql.Tx, id, target, actor, duty, org, op uuid.UUID, password engine.PreparedPassword, emailChange bool) (operation.Result, error) {
	if err := organization.LockTargetAccounts(ctx, tx, target, actor, org); err != nil {
		if errors.Is(err, authenticator.ErrForbidden) || errors.Is(err, authenticator.ErrConflict) || errors.Is(err, authenticator.ErrMissing) {
			return operation.Result{}, engine.ErrGrant
		}
		return operation.Result{}, err
	}
	if actor != uuid.Nil {
		var a session.Actor
		a.ID = actor
		var active bool
		err := tx.QueryRowContext(ctx, `SELECT state='active' AND NOT frozen,EXISTS(SELECT 1 FROM system_admin WHERE account_id=a.id)
			FROM account a WHERE id=?`, actor[:]).Scan(&active, &a.System)
		if err != nil {
			return operation.Result{}, err
		}
		if !active {
			return operation.Result{}, engine.ErrGrant
		}
		current, err := organization.CanManageAccount(ctx, tx, a, target, org)
		if errors.Is(err, authenticator.ErrForbidden) || (err == nil && current != duty) {
			return operation.Result{}, engine.ErrGrant
		}
		if err != nil {
			return operation.Result{}, err
		}
	}
	state, err := readCredentialState(ctx, tx, target)
	if err != nil {
		return operation.Result{}, err
	}
	var purpose, channel, email string
	var expected credentialState
	err = tx.QueryRowContext(ctx, `SELECT purpose,channel,COALESCE(target_email,''),expected_account_version,expected_email_version,expected_auth_epoch,
		expected_credential_epoch,recovery_generation FROM credential_action WHERE id=? AND live_slot=1 AND expires_at>UTC_TIMESTAMP(6) FOR UPDATE`,
		id[:]).Scan(&purpose, &channel, &email, &expected.accountVersion, &expected.emailVersion, &expected.authEpoch, &expected.credentialEpoch, &expected.generation)
	if errors.Is(err, sql.ErrNoRows) {
		return operation.Result{}, engine.ErrGrant
	}
	if err != nil {
		return operation.Result{}, err
	}
	expected.state = state.state
	if expected != state || (state.state == "pending") != (purpose == "activate") || emailChange != (purpose == "change") {
		return operation.Result{}, engine.ErrGrant
	}
	if channel == "email" {
		kind := "bound"
		if purpose == "activate" || emailChange {
			kind = "reservation"
		}
		var normalized string
		err := tx.QueryRowContext(ctx, `SELECT normalized FROM email_claim WHERE account_id=? AND kind=? AND display_email=? AND
			(expires_at IS NULL OR expires_at>UTC_TIMESTAMP(6)) FOR UPDATE`, target[:], kind, email).Scan(&normalized)
		if errors.Is(err, sql.ErrNoRows) {
			return operation.Result{}, engine.ErrGrant
		}
		if err != nil {
			return operation.Result{}, err
		}
		if purpose == "activate" || emailChange {
			if emailChange {
				var old string
				err := tx.QueryRowContext(ctx, "SELECT display_email FROM email_claim WHERE kind='bound' AND account_id=? FOR UPDATE", target[:]).Scan(&old)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return operation.Result{}, err
				}
				if old != "" {
					if _, err := tx.ExecContext(ctx, "DELETE FROM email_claim WHERE kind='bound' AND account_id=?", target[:]); err != nil {
						return operation.Result{}, err
					}
					if err := p.enqueueMail(ctx, tx, op, target, state.emailVersion+1, "address_changed", old, uuid.Nil, ""); err != nil {
						return operation.Result{}, err
					}
				}
			}
			if _, err := tx.ExecContext(ctx, `UPDATE email_claim SET kind='bound',verified_at=UTC_TIMESTAMP(6),expires_at=NULL WHERE normalized=?`, normalized); err != nil {
				return operation.Result{}, err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE account SET email_version=email_version+1 WHERE id=?", target[:]); err != nil {
				return operation.Result{}, err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE credential_action SET consumed_at=UTC_TIMESTAMP(6),consumed_by_operation_id=? WHERE id=?", op[:], id[:]); err != nil {
		return operation.Result{}, err
	}
	if purpose == "activate" {
		if _, err := tx.ExecContext(ctx, "UPDATE account SET state='active' WHERE id=?", target[:]); err != nil {
			return operation.Result{}, err
		}
	}
	if !emailChange {
		if err := p.engine.SetPassword(ctx, tx, target, password); err != nil {
			return operation.Result{}, err
		}
	}
	if err := account.InvalidateCredentials(ctx, tx, target); err != nil {
		return operation.Result{}, err
	}
	result := operation.Result{ID: target, State: "completed"}
	if err := operation.Audit(ctx, tx, actor, org, target, uuid.Nil, op, "redeem_"+purpose); err != nil {
		return result, err
	}
	if purpose == "activate" {
		return result, directory.Publish(ctx, tx, op, uuid.Nil, directory.AffectedPerson{ID: target})
	}
	return result, nil
}
