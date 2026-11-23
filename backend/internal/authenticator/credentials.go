package authenticator

import (
	"context"
	"database/sql"
	"errors"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/config"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

func normalizeAddress(raw string) (string, string, error) {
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

func (a Authority) FindLoginAddress(ctx context.Context, name string) (uuid.UUID, error) {
	var id uuid.UUID
	err := a.DB.QueryRowContext(ctx, "SELECT account_id FROM email_claim WHERE normalized=? AND kind='bound'", name).Scan(&id)
	return id, err
}

type CredentialRequest struct {
	Org      uuid.UUID `json:"acting_org_id"`
	Purpose  string    `json:"purpose"`
	Channel  string    `json:"channel"`
	Reason   string    `json:"reason"`
	Verified bool      `json:"identity_verified"`
	Password string    `json:"current_password"`
	Email    string    `json:"email"`
}

func (p *Platform) IssueCredential(ctx context.Context, a Actor, id uuid.UUID, key string, in CredentialRequest) (Result, error) {
	if a.ID == id || !reasonOK(in.Reason) || !in.Verified ||
		(in.Purpose != "activate" && in.Purpose != "reset" && in.Purpose != "change") ||
		(in.Channel != "email" && in.Channel != "in_person") || (in.Purpose == "change" && in.Channel != "email") ||
		(in.Purpose != "change" && in.Email != "") {
		return Result{}, engine.ErrInput
	}
	proof, err := p.engine.CheckCurrentPassword(ctx, a.ID, in.Password, "issue-credential")
	if err != nil {
		return Result{}, err
	}
	in.Password = ""
	return p.operation(ctx, a.ID.String(), "issue_credential", key, struct {
		Target uuid.UUID
		Input  CredentialRequest
	}{id, in}, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (Result, error) {
		if err := lockTargetAccounts(ctx, tx, id, a.ID, in.Org); err != nil {
			return Result{}, err
		}
		if err := recheckActor(ctx, tx, a); err != nil {
			return Result{}, err
		}
		duty, err := canManageAccount(ctx, tx, a, id, in.Org)
		if err != nil {
			return Result{}, err
		}
		if err := p.engine.CheckPasswordProof(ctx, tx, a.ID, proof); err != nil {
			return Result{}, err
		}
		result, err := p.newAction(ctx, tx, a, id, in.Org, duty, op, in.Purpose, in.Channel, in.Reason, in.Email)
		if err != nil {
			return Result{}, err
		}
		if err := writeAudit(ctx, tx, a, in.Org, id, uuid.Nil, op, "issue_"+in.Purpose, in.Reason); err != nil {
			return Result{}, err
		}
		return result, nil
	})
}

func lockTargetAccounts(ctx context.Context, tx *sql.Tx, id, actor, org uuid.UUID) error {
	var base uuid.UUID
	if err := tx.QueryRowContext(ctx, "SELECT home_base_id FROM account WHERE id=?", id[:]).Scan(&base); err != nil {
		return domainError(err)
	}
	if org != uuid.Nil {
		_, actingBase, err := lockOrganization(ctx, tx, org, true)
		if err != nil {
			return err
		}
		if actingBase != base {
			return ErrForbidden
		}
	} else if base != uuid.Nil {
		if _, _, err := lockOrganization(ctx, tx, base, true); err != nil {
			return err
		}
	}
	if err := lockAccounts(ctx, tx, id, actor); err != nil {
		return err
	}
	var current uuid.UUID
	if err := tx.QueryRowContext(ctx, "SELECT home_base_id FROM account WHERE id=?", id[:]).Scan(&current); err != nil {
		return err
	}
	if current != base {
		return ErrConflict
	}
	return nil
}

func canManageAccount(ctx context.Context, tx *sql.Tx, a Actor, target, org uuid.UUID) (uuid.UUID, error) {
	var systemTarget bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM system_admin WHERE account_id=?)", target[:]).Scan(&systemTarget); err != nil {
		return uuid.Nil, err
	}
	if systemTarget || a.ID == target || a.ID == uuid.Nil {
		return uuid.Nil, ErrForbidden
	}
	if a.System {
		return uuid.Nil, nil
	}
	duty, err := activeDuty(ctx, tx, a.ID, org)
	if err != nil {
		return uuid.Nil, err
	}
	var member, anywhere, holdsDuty, outside bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM membership WHERE account_id=? AND org_id=? AND live_slot=1),
		EXISTS(SELECT 1 FROM membership WHERE account_id=? AND live_slot=1),
		EXISTS(SELECT 1 FROM admin_duty WHERE account_id=? AND live_slot=1),
		EXISTS(SELECT 1 FROM admin_duty d JOIN organization o ON o.id=d.org_id
			WHERE d.account_id=? AND d.live_slot=1 AND (o.parent_id IS NULL OR o.parent_id<>?))`,
		target[:], org[:], target[:], target[:], target[:], org[:]).Scan(&member, &anywhere, &holdsDuty, &outside)
	if err != nil {
		return uuid.Nil, err
	}
	if outside || (anywhere && !member) || (!anywhere && !holdsDuty) {
		return uuid.Nil, ErrForbidden
	}
	return duty, nil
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
	return c, domainError(err)
}

func (p *Platform) newAction(ctx context.Context, tx *sql.Tx, a Actor, target, org, duty, op uuid.UUID, purpose, channel, reason, newEmail string) (Result, error) {
	state, err := readCredentialState(ctx, tx, target)
	if err != nil {
		return Result{}, err
	}
	if (state.state == "pending") != (purpose == "activate") {
		return Result{}, ErrConflict
	}
	var email string
	if purpose == "change" {
		var normalized string
		email, normalized, err = normalizeAddress(newEmail)
		if err != nil {
			return Result{}, err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM email_claim WHERE (account_id=? AND kind='reservation') OR (normalized=? AND expires_at<=UTC_TIMESTAMP(6))",
			target[:], normalized); err != nil {
			return Result{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO email_claim (normalized,display_email,kind,account_id,created_at,expires_at)
			VALUES (?,?,'reservation',?,UTC_TIMESTAMP(6),TIMESTAMPADD(MINUTE,30,UTC_TIMESTAMP(6)))`, normalized, email, target[:]); err != nil {
			return Result{}, err
		}
	} else if channel == "email" {
		kind := "bound"
		if purpose == "activate" {
			kind = "reservation"
		}
		if err := tx.QueryRowContext(ctx, `SELECT display_email FROM email_claim WHERE account_id=? AND kind=? AND
			(expires_at IS NULL OR expires_at>UTC_TIMESTAMP(6))`, target[:], kind).Scan(&email); err != nil {
			return Result{}, domainError(err)
		}
	} else if purpose == "activate" {
		var reserved bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM email_claim WHERE account_id=? AND kind='reservation' AND expires_at>UTC_TIMESTAMP(6))",
			target[:]).Scan(&reserved); err != nil {
			return Result{}, err
		}
		if reserved {
			return Result{}, ErrConflict
		}
	}
	id := uuid.New()
	code := opaque()
	fp := p.keys.Make("credential-action", code)
	if _, err := tx.ExecContext(ctx, "UPDATE credential_action SET cancelled_at=UTC_TIMESTAMP(6) WHERE account_id=? AND purpose=? AND live_slot=1", target[:], purpose); err != nil {
		return Result{}, err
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
		state.generation, dbx.NullableID(a.ID), dbx.NullableID(duty), nullableDutyOrg(duty, org), reasonArg, op[:], minutes); err != nil {
		return Result{}, err
	}
	result := Result{ID: id, State: "awaiting_recipient"}
	if channel == "email" {
		if err := p.enqueueMail(ctx, tx, op, target, state.emailVersion, "credential_action", email, id, code); err != nil {
			return Result{}, err
		}
		result.State = "mail_pending"
	} else {
		result.Action = code
	}
	return result, nil
}

func nullableDutyOrg(duty, org uuid.UUID) any {
	if duty == uuid.Nil {
		return nil
	}
	return org[:]
}

func (p *Platform) RecoverByEmail(ctx context.Context, email, key string) error {
	_, normalized, err := normalizeAddress(email)
	if err != nil {
		return err
	}
	scope := p.keys.Make("recovery-scope", normalized)
	_, err = p.operation(ctx, "recovery:"+stringHex(scope.Digest[:]), "email_recovery", key, struct{}{}, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (Result, error) {
		out := Result{ID: op, State: "accepted"}
		var id uuid.UUID
		err := tx.QueryRowContext(ctx, `SELECT c.account_id FROM email_claim c JOIN account a ON a.id=c.account_id WHERE c.normalized=? AND c.kind='bound'
			AND a.state<>'pending' AND NOT EXISTS(SELECT 1 FROM system_admin WHERE account_id=a.id)`, normalized).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return out, nil
		}
		if err != nil {
			return Result{}, err
		}
		if err := lockAccountRow(ctx, tx, id); err != nil {
			return Result{}, err
		}
		var verified bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM email_claim WHERE normalized=? AND kind='bound' AND account_id=?)",
			normalized, id[:]).Scan(&verified); err != nil {
			return Result{}, err
		}
		if !verified {
			return out, nil
		}
		var recent bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM credential_action WHERE account_id=? AND purpose='reset' AND channel='email'
			AND live_slot=1 AND created_at>TIMESTAMPADD(MINUTE,-2,UTC_TIMESTAMP(6)))`, id[:]).Scan(&recent); err != nil {
			return Result{}, err
		}
		if recent {
			return out, nil
		}
		if _, err := p.newAction(ctx, tx, Actor{}, id, uuid.Nil, uuid.Nil, op, "reset", "email", "", ""); err != nil {
			return Result{}, err
		}
		return out, writeAudit(ctx, tx, Actor{}, uuid.Nil, id, uuid.Nil, op, "email_recovery")
	})
	return err
}

func fingerprintHex(fp config.Fingerprint) string { return stringHex(fp.Digest[:]) }

func stringHex(b []byte) string {
	const digits = "0123456789abcdef"
	var s strings.Builder
	s.Grow(len(b) * 2)
	for _, v := range b {
		s.WriteByte(digits[v>>4])
		s.WriteByte(digits[v&15])
	}
	return s.String()
}

func (p *Platform) Redeem(ctx context.Context, code, password, key string) (Result, error) {
	if len(code) != 43 {
		return Result{}, engine.ErrGrant
	}
	prepared, err := p.engine.PreparePassword(ctx, password)
	if err != nil {
		return Result{}, err
	}
	return p.redeem(ctx, code, key, fingerprintHex(p.keys.Make("password-request", password)), prepared, false)
}

func (p *Platform) RedeemEmailChange(ctx context.Context, code, key string) (Result, error) {
	return p.redeem(ctx, code, key, "email", engine.PreparedPassword{}, true)
}

func (p *Platform) redeem(ctx context.Context, code, key, input string, prepared engine.PreparedPassword, emailChange bool) (Result, error) {
	if len(code) != 43 {
		return Result{}, engine.ErrGrant
	}
	scope := p.keys.Make("credential-receipt", code)
	return p.operation(ctx, "credential:"+stringHex(scope.Digest[:]), "redeem", key, input, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (Result, error) {
		for _, fp := range p.keys.Candidates("credential-action", code) {
			var action, target, actor, duty, org uuid.UUID
			err := tx.QueryRowContext(ctx, `SELECT id,account_id,actor_id,actor_duty_id,acting_org_id FROM credential_action
				WHERE fingerprint_version=? AND digest=?`, fp.Version, fp.Digest[:]).Scan(&action, &target, &actor, &duty, &org)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return Result{}, err
			}
			return p.consumeCredential(ctx, tx, action, target, actor, duty, org, op, prepared, emailChange)
		}
		return Result{}, engine.ErrGrant
	})
}

func (p *Platform) consumeCredential(ctx context.Context, tx *sql.Tx, id, target, actor, duty, org, op uuid.UUID, password engine.PreparedPassword, emailChange bool) (Result, error) {
	if err := lockTargetAccounts(ctx, tx, target, actor, org); err != nil {
		if errors.Is(err, ErrForbidden) || errors.Is(err, ErrConflict) || errors.Is(err, ErrMissing) {
			return Result{}, engine.ErrGrant
		}
		return Result{}, err
	}
	if actor != uuid.Nil {
		var a Actor
		a.ID = actor
		var active bool
		err := tx.QueryRowContext(ctx, `SELECT state='active' AND NOT frozen,EXISTS(SELECT 1 FROM system_admin WHERE account_id=a.id)
			FROM account a WHERE id=?`, actor[:]).Scan(&active, &a.System)
		if err != nil {
			return Result{}, err
		}
		if !active {
			return Result{}, engine.ErrGrant
		}
		current, err := canManageAccount(ctx, tx, a, target, org)
		if errors.Is(err, ErrForbidden) || (err == nil && current != duty) {
			return Result{}, engine.ErrGrant
		}
		if err != nil {
			return Result{}, err
		}
	}
	state, err := readCredentialState(ctx, tx, target)
	if err != nil {
		return Result{}, err
	}
	var purpose, channel, email string
	var expected credentialState
	err = tx.QueryRowContext(ctx, `SELECT purpose,channel,COALESCE(target_email,''),expected_account_version,expected_email_version,expected_auth_epoch,
		expected_credential_epoch,recovery_generation FROM credential_action WHERE id=? AND live_slot=1 AND expires_at>UTC_TIMESTAMP(6) FOR UPDATE`,
		id[:]).Scan(&purpose, &channel, &email, &expected.accountVersion, &expected.emailVersion, &expected.authEpoch, &expected.credentialEpoch, &expected.generation)
	if errors.Is(err, sql.ErrNoRows) {
		return Result{}, engine.ErrGrant
	}
	if err != nil {
		return Result{}, err
	}
	expected.state = state.state
	if expected != state || (state.state == "pending") != (purpose == "activate") || emailChange != (purpose == "change") {
		return Result{}, engine.ErrGrant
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
			return Result{}, engine.ErrGrant
		}
		if err != nil {
			return Result{}, err
		}
		if purpose == "activate" || emailChange {
			if emailChange {
				var old string
				err := tx.QueryRowContext(ctx, "SELECT display_email FROM email_claim WHERE kind='bound' AND account_id=? FOR UPDATE", target[:]).Scan(&old)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return Result{}, err
				}
				if old != "" {
					if _, err := tx.ExecContext(ctx, "DELETE FROM email_claim WHERE kind='bound' AND account_id=?", target[:]); err != nil {
						return Result{}, err
					}
					if err := p.enqueueMail(ctx, tx, op, target, state.emailVersion+1, "address_changed", old, uuid.Nil, ""); err != nil {
						return Result{}, err
					}
				}
			}
			if _, err := tx.ExecContext(ctx, `UPDATE email_claim SET kind='bound',verified_at=UTC_TIMESTAMP(6),expires_at=NULL WHERE normalized=?`, normalized); err != nil {
				return Result{}, err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE account SET email_version=email_version+1 WHERE id=?", target[:]); err != nil {
				return Result{}, err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE credential_action SET consumed_at=UTC_TIMESTAMP(6),consumed_by_operation_id=? WHERE id=?", op[:], id[:]); err != nil {
		return Result{}, err
	}
	if purpose == "activate" {
		if _, err := tx.ExecContext(ctx, "UPDATE account SET state='active' WHERE id=?", target[:]); err != nil {
			return Result{}, err
		}
	}
	if !emailChange {
		if err := p.engine.SetPassword(ctx, tx, target, password); err != nil {
			return Result{}, err
		}
	}
	if err := endCredentials(ctx, tx, target); err != nil {
		return Result{}, err
	}
	return Result{ID: target, State: "completed"}, writeAudit(ctx, tx, Actor{ID: actor}, org, target, uuid.Nil, op, "redeem_"+purpose)
}

type PasswordChange struct {
	Current string `json:"current_password"`
	New     string `json:"new_password"`
}

func (p *Platform) ChangePassword(ctx context.Context, a Actor, key string, in PasswordChange) (Result, error) {
	proof, err := p.engine.CheckCurrentPassword(ctx, a.ID, in.Current, "change-password")
	if err != nil {
		return Result{}, err
	}
	prepared, err := p.engine.PreparePassword(ctx, in.New)
	if err != nil {
		return Result{}, err
	}
	hash := p.keys.Make("password-request", in.New)
	return p.operation(ctx, a.ID.String(), "change_password", key, stringHex(hash.Digest[:]), func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (Result, error) {
		if err := lockActor(ctx, tx, a); err != nil {
			return Result{}, err
		}
		if a.System {
			return Result{}, ErrForbidden
		}
		if err := p.engine.CheckPasswordProof(ctx, tx, a.ID, proof); err != nil {
			return Result{}, err
		}
		if err := p.engine.SetPassword(ctx, tx, a.ID, prepared); err != nil {
			return Result{}, err
		}
		if err := endCredentials(ctx, tx, a.ID); err != nil {
			return Result{}, err
		}
		return Result{ID: a.ID, State: "completed"}, writeAudit(ctx, tx, a, uuid.Nil, a.ID, uuid.Nil, op, "change_password")
	})
}

func (p *Platform) enqueueMail(ctx context.Context, tx *sql.Tx, op, account uuid.UUID, emailVersion uint64, kind, recipient string, reference uuid.UUID, secret string) error {
	id := uuid.New()
	var sealed []byte
	var err error
	if secret != "" {
		sealed, err = p.cipher.Seal("mail/"+id.String(), secret)
		if err != nil {
			return err
		}
	}
	var action, challenge uuid.UUID
	var version any
	if account != uuid.Nil {
		version = emailVersion
	}
	if kind == "credential_action" {
		action = reference
	}
	if kind == "verify_address" {
		challenge = reference
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO mail_delivery (id,operation_id,kind,account_id,recipient,expected_email_version,action_id,challenge_id,
		template_key,secret_envelope,state,created_at,next_attempt_at) VALUES (?,?,?,?,?,?,?,?,?,?,'pending',UTC_TIMESTAMP(6),UTC_TIMESTAMP(6))`,
		id[:], op[:], kind, dbx.NullableID(account), recipient, version, dbx.NullableID(action), dbx.NullableID(challenge), kind, sealed)
	return err
}

type DeliveryMail struct {
	ID                       uuid.UUID
	Recipient, Subject, Body string
	valid                    bool
}

func (p *Platform) PendingMail(ctx context.Context) (DeliveryMail, error) {
	var m DeliveryMail
	var kind, purpose string
	var sealed []byte
	err := p.db.QueryRowContext(ctx, `SELECT m.id,m.kind,m.recipient,m.secret_envelope,COALESCE(c.purpose,a.purpose,''),
		CASE m.kind WHEN 'verify_address' THEN c.live_slot=1 AND c.expires_at>UTC_TIMESTAMP(6)
		WHEN 'credential_action' THEN a.live_slot=1 AND a.expires_at>UTC_TIMESTAMP(6)
		ELSE TRUE END AND (m.kind='address_changed' OR m.account_id IS NULL OR m.expected_email_version=u.email_version)
		FROM mail_delivery m LEFT JOIN credential_action a ON a.id=m.action_id LEFT JOIN email_challenge c ON c.id=m.challenge_id
		LEFT JOIN account u ON u.id=m.account_id WHERE m.state='pending' AND m.next_attempt_at<=UTC_TIMESTAMP(6)
		ORDER BY m.next_attempt_at,m.id LIMIT 1`).Scan(&m.ID, &kind, &m.Recipient, &sealed, &purpose, &m.valid)
	if errors.Is(err, sql.ErrNoRows) {
		return m, nil
	}
	if err != nil || !m.valid {
		return m, err
	}
	base := p.settings.SMTP.ActionOrigin
	switch kind {
	case "address_changed":
		m.Subject = "OpenAuth 邮箱更新通知"
		m.Body = "您的 OpenAuth 邮箱绑定已变更。如非本人操作，请联系管理员。"
	default:
		code, err := p.cipher.Open("mail/"+m.ID.String(), sealed)
		if err != nil {
			return m, err
		}
		path := "/credentials/action"
		m.Subject = "OpenAuth 凭据操作"
		if purpose == "change" && kind == "credential_action" {
			path = "/credentials/email-confirm"
			m.Subject = "OpenAuth 确认新邮箱"
		}
		if kind == "verify_address" {
			path = "/register"
			if purpose != "register" {
				path = "/credentials/email"
			}
			m.Subject = "OpenAuth 邮箱验证"
		}
		m.Body = "请打开以下链接继续操作。链接中的代码仅在有效期内使用。\r\n" + base + path + "#code=" + code
	}
	return m, nil
}

func (p *Platform) FinishMail(ctx context.Context, m DeliveryMail, sendErr error) error {
	if m.ID == uuid.Nil {
		return nil
	}
	if !m.valid || sendErr == nil {
		state := "sent"
		if !m.valid {
			state = "cancelled"
		}
		_, err := p.db.ExecContext(ctx, `UPDATE mail_delivery SET state=?,completed_at=UTC_TIMESTAMP(6),secret_envelope=NULL,attempts=attempts+1
			WHERE id=? AND state='pending'`, state, m.ID[:])
		return err
	}
	_, err := p.db.ExecContext(ctx, `UPDATE mail_delivery SET attempts=attempts+1,next_attempt_at=?,last_error_code='SMTP_UNAVAILABLE'
		WHERE id=? AND state='pending'`, time.Now().UTC().Add(time.Minute), m.ID[:])
	return err
}

func (m DeliveryMail) Sendable() bool { return m.valid && m.ID != uuid.Nil }
