package credential

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/dbx"
)

func (p *Service) enqueueMail(ctx context.Context, tx *sql.Tx, op, account uuid.UUID, emailVersion uint64, kind, recipient string, reference uuid.UUID, secret string) error {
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

const currentMail = `CASE m.kind WHEN 'verify_address' THEN c.live_slot=1 AND c.expires_at>UTC_TIMESTAMP(6)
	WHEN 'credential_action' THEN a.live_slot=1 AND a.expires_at>UTC_TIMESTAMP(6)
	ELSE TRUE END AND (m.kind='address_changed' OR m.account_id IS NULL OR m.expected_email_version=u.email_version)`

const mailSources = `mail_delivery m LEFT JOIN credential_action a ON a.id=m.action_id LEFT JOIN email_challenge c ON c.id=m.challenge_id
	LEFT JOIN account u ON u.id=m.account_id`

func (p *Service) RetryMail(ctx context.Context, tx *sql.Tx, id uuid.UUID) (sql.Result, error) {
	return tx.ExecContext(ctx, `UPDATE `+mailSources+` SET m.next_attempt_at=GREATEST(m.created_at,UTC_TIMESTAMP(6))
		WHERE m.id=? AND m.state='pending' AND (`+currentMail+`)`, id[:])
}

func (p *Service) PendingMail(ctx context.Context) (DeliveryMail, error) {
	var m DeliveryMail
	var kind, purpose string
	var sealed []byte
	err := p.db.QueryRowContext(ctx, `SELECT m.id,m.kind,m.recipient,m.secret_envelope,COALESCE(c.purpose,a.purpose,''),`+
		currentMail+` FROM `+mailSources+` WHERE m.state='pending' AND m.next_attempt_at<=UTC_TIMESTAMP(6)
		ORDER BY m.next_attempt_at,m.id LIMIT 1`).Scan(&m.ID, &kind, &m.Recipient, &sealed, &purpose, &m.valid)
	if errors.Is(err, sql.ErrNoRows) {
		return m, nil
	}
	if err != nil || !m.valid {
		return m, err
	}
	base := p.actionOrigin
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

func (p *Service) FinishMail(ctx context.Context, m DeliveryMail, sendErr error) error {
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
