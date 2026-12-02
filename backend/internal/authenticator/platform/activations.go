package platform

import (
	"context"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/authenticator/organization"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type PendingActivation struct {
	Person
	Kind            string     `json:"kind"`
	ActivationState string     `json:"activation_state"`
	Channel         string     `json:"channel,omitempty"`
	MailState       string     `json:"mail_state,omitempty"`
	ActionExpiresAt *time.Time `json:"action_expires_at,omitempty"`
}

func (p *Service) PendingActivations(ctx context.Context, a session.Actor, org uuid.UUID, cursor, state string) (Page[PendingActivation], error) {
	var page Page[PendingActivation]
	if !enumFilter(state, "needs_action", "mail_pending", "awaiting_recipient") {
		return page, engine.ErrInput
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if err := checkAuditScope(ctx, tx, a, org); err != nil {
		return page, err
	}
	scope := "activation-page/" + a.ID.String() + "/" + org.String() + "/" + state
	anchor, err := p.parsePageCursor(scope, cursor)
	if err != nil {
		return page, err
	}
	// Treat actions from issuers who have lost authority as absent.
	rows, err := tx.QueryContext(ctx, `WITH pending AS (
		SELECT target.id,target.login_name,target.display_name,target.state,target.frozen,target.version,target.kind,
			CASE WHEN ca.channel='in_person' OR mail.state='sent' THEN 'awaiting_recipient'
			WHEN mail.state='pending' THEN 'mail_pending' ELSE 'needs_action' END AS activation_state,
			COALESCE(ca.channel,'') AS channel,COALESCE(mail.state,'') AS mail_state,ca.expires_at
		FROM account target JOIN engine_subject e ON e.account_id=target.id JOIN recovery_state g ON g.singleton=1
		LEFT JOIN credential_action ca ON ca.account_id=target.id AND ca.purpose='activate' AND ca.live_slot=1
			AND ca.expires_at>UTC_TIMESTAMP(6) AND ca.expected_account_version=target.version
			AND ca.expected_email_version=target.email_version AND ca.expected_auth_epoch=target.auth_epoch
			AND ca.expected_credential_epoch=e.credential_epoch AND ca.recovery_generation=g.generation
			AND (ca.actor_id IS NULL OR EXISTS(
				SELECT 1 FROM account issuer LEFT JOIN system_admin sa ON sa.account_id=issuer.id
				WHERE issuer.id=ca.actor_id AND issuer.state='active' AND NOT issuer.frozen
				AND CASE WHEN sa.account_id IS NOT NULL THEN ca.actor_duty_id IS NULL
					ELSE EXISTS(SELECT 1 FROM admin_duty issued_duty JOIN organization issued_org ON issued_org.id=issued_duty.org_id
						WHERE issued_duty.id=ca.actor_duty_id AND issued_duty.account_id=issuer.id
						AND issued_duty.org_id=ca.acting_org_id AND issued_duty.live_slot=1 AND issued_org.state='active'
						AND `+organization.ManageAccountScope("issued_duty.org_id")+`)
				END))
		LEFT JOIN mail_delivery mail ON mail.action_id=ca.id
		WHERE target.id>? AND target.state='pending' AND NOT target.frozen AND target.id<>?
		AND NOT EXISTS(SELECT 1 FROM system_admin WHERE account_id=target.id)
		AND ((? AND ? IS NULL) OR EXISTS(SELECT 1 FROM membership m WHERE m.account_id=target.id AND m.org_id=? AND m.live_slot=1))
		AND (? OR (target.kind='standard' AND `+organization.ManageAccountScope("?")+`))
	) SELECT id,login_name,display_name,state,frozen,version,kind,activation_state,channel,mail_state,expires_at
	FROM pending WHERE (?='' OR activation_state=?) ORDER BY id LIMIT ?`,
		anchor.After[:], a.ID[:], a.System, dbx.NullableID(org), org[:], a.System, org[:], org[:], state, state, pageSize+1)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	page.Data = []PendingActivation{}
	for rows.Next() {
		var item PendingActivation
		if err := rows.Scan(&item.ID, &item.Login, &item.Display, &item.State, &item.Frozen, &item.Version, &item.Kind,
			&item.ActivationState, &item.Channel, &item.MailState, &item.ActionExpiresAt); err != nil {
			return page, err
		}
		page.Data = append(page.Data, item)
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	rows.Close()
	if len(page.Data) > pageSize {
		page.Data = page.Data[:pageSize]
		anchor.After = page.Data[pageSize-1].ID
		page.Next, err = p.sealPageCursor(scope, anchor)
		if err != nil {
			return page, err
		}
	}
	if err := dbx.AuditRead(ctx, tx, a.ID, org, uuid.Nil, uuid.Nil, "pending_activations"); err != nil {
		return page, err
	}
	return page, tx.Commit()
}
