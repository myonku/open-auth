package platform

import (
	"context"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type RosterMember struct {
	ID      uuid.UUID `json:"id"`
	Display string    `json:"display_name"`
	Email   string    `json:"email"`
	State   string    `json:"state"`
}

type RosterPage struct {
	Data []RosterMember `json:"data"`
	Next string         `json:"next_cursor,omitempty"`
}

func (p *Service) Roster(ctx context.Context, a session.Actor, org uuid.UUID, cursor string) (RosterPage, error) {
	var page RosterPage
	if org == uuid.Nil {
		return page, engine.ErrInput
	}
	dbx.RequestAudit(ctx).ScopeOrg = org
	scope := "roster-cursor/" + a.ID.String() + "/" + org.String()
	anchor, err := p.parseMemberCursor(scope, cursor)
	if err != nil {
		return page, err
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if err := session.LockActor(ctx, tx, a); err != nil {
		return page, err
	}
	var allowed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM membership m JOIN organization o ON o.id=m.org_id
		WHERE m.account_id=? AND m.org_id=? AND m.live_slot=1 AND m.started_at<=UTC_TIMESTAMP(6) AND o.state='active')`,
		a.ID[:], org[:]).Scan(&allowed); err != nil {
		return page, err
	}
	if !allowed {
		return page, authenticator.ErrForbidden
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.id,a.display_name,COALESCE(e.display_email,''),IF(a.frozen,'frozen',a.state)
		FROM membership m JOIN account a ON a.id=m.account_id LEFT JOIN email_claim e ON e.bound_account_id=a.id
		WHERE m.org_id=? AND m.live_slot=1 AND m.started_at<=UTC_TIMESTAMP(6) AND m.account_id>?
		ORDER BY m.account_id LIMIT ?`, org[:], anchor.After[:], memberPageSize+1)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	page.Data = []RosterMember{}
	for rows.Next() {
		var member RosterMember
		if err := rows.Scan(&member.ID, &member.Display, &member.Email, &member.State); err != nil {
			return page, err
		}
		page.Data = append(page.Data, member)
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	if len(page.Data) > memberPageSize {
		page.Data = page.Data[:memberPageSize]
		anchor.After = page.Data[memberPageSize-1].ID
		page.Next, err = p.sealMemberCursor(scope, anchor)
		if err != nil {
			return page, err
		}
	}
	if err := dbx.AuditRead(ctx, tx, a.ID, org, a.ID, uuid.Nil, "roster_query"); err != nil {
		return page, err
	}
	return page, tx.Commit()
}
