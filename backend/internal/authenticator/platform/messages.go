package platform

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
)

type Message struct {
	ID           uuid.UUID  `json:"id"`
	Request      uuid.UUID  `json:"request_id"`
	Kind         string     `json:"kind"`
	RequestKind  string     `json:"request_kind"`
	Organization string     `json:"organization"`
	Side         string     `json:"side,omitempty"`
	StepOrg      uuid.UUID  `json:"step_org_id"`
	ResultState  string     `json:"result_state,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	ReadAt       *time.Time `json:"read_at,omitempty"`
}

const messageFields = `SELECT m.id,e.request_id,e.kind,r.kind,COALESCE(o.name,''),e.side,s.org_id,
	COALESCE(e.result_state,''),m.created_at,m.read_at `

// All message entry points use the same live visibility predicate.
const messageScope = `FROM platform_message m
	JOIN platform_notification_event e ON e.id=m.event_id JOIN approval_request r ON r.id=e.request_id
	LEFT JOIN organization o ON o.id=r.target_org_id
	LEFT JOIN approval_step s ON s.request_id=e.request_id AND s.side=e.side
	WHERE m.recipient_id=? AND (
		(e.kind='invitation' AND r.subject_id=m.recipient_id)
		OR (e.kind='result' AND (r.subject_id=m.recipient_id OR r.initiator_id=m.recipient_id))
		OR (e.kind='approval' AND (
			(e.side='system' AND ?)
			OR (e.side<>'system' AND EXISTS(SELECT 1 FROM admin_duty d JOIN organization branch ON branch.id=d.org_id
				WHERE d.account_id=m.recipient_id AND d.org_id=s.org_id AND d.live_slot=1 AND branch.state='active')))))`

func scanMessage(row interface{ Scan(...any) error }) (Message, error) {
	var m Message
	err := row.Scan(&m.ID, &m.Request, &m.Kind, &m.RequestKind, &m.Organization, &m.Side, &m.StepOrg,
		&m.ResultState, &m.CreatedAt, &m.ReadAt)
	return m, operation.DomainError(err)
}

func (p *Service) Messages(ctx context.Context, a session.Actor, cursor string, unread bool) (Page[Message], error) {
	var page Page[Message]
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if err := session.LockActor(ctx, tx, a); err != nil {
		return page, err
	}
	scope := "message-page/" + a.ID.String() + "/" + strconv.FormatBool(unread)
	anchor, err := p.parsePageCursor(scope, cursor)
	if err != nil {
		return page, err
	}
	rows, err := tx.QueryContext(ctx, messageFields+messageScope+` AND (NOT ? OR m.read_at IS NULL)
		AND (? OR m.created_at<? OR (m.created_at=? AND m.id>?))
		ORDER BY m.created_at DESC,m.id LIMIT ?`, a.ID[:], a.System, unread, cursor == "", anchor.At, anchor.At, anchor.After[:], pageSize+1)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	page.Data = []Message{}
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return page, err
		}
		page.Data = append(page.Data, m)
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	rows.Close()
	if len(page.Data) > pageSize {
		page.Data = page.Data[:pageSize]
		last := page.Data[pageSize-1]
		anchor.At, anchor.After = last.CreatedAt, last.ID
		page.Next, err = p.sealPageCursor(scope, anchor)
		if err != nil {
			return page, err
		}
	}
	return page, tx.Commit()
}

func (p *Service) UnreadMessages(ctx context.Context, a session.Actor) (uint64, error) {
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := session.LockActor(ctx, tx, a); err != nil {
		return 0, err
	}
	var total uint64
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) "+messageScope+" AND m.read_at IS NULL", a.ID[:], a.System).Scan(&total); err != nil {
		return 0, err
	}
	return total, tx.Commit()
}

func (p *Service) Message(ctx context.Context, a session.Actor, id uuid.UUID, markRead bool) (Message, error) {
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return Message{}, err
	}
	defer tx.Rollback()
	if err := session.LockActor(ctx, tx, a); err != nil {
		return Message{}, err
	}
	read := func(tx *sql.Tx) (Message, error) {
		return scanMessage(tx.QueryRowContext(ctx, messageFields+messageScope+" AND m.id=?", a.ID[:], a.System, id[:]))
	}
	m, err := read(tx)
	if err != nil {
		return Message{}, err
	}
	if markRead && m.ReadAt == nil {
		if _, err := tx.ExecContext(ctx, "UPDATE platform_message SET read_at=UTC_TIMESTAMP(6) WHERE id=? AND recipient_id=? AND read_at IS NULL", id[:], a.ID[:]); err != nil {
			return Message{}, err
		}
		m, err = read(tx)
		if err != nil {
			return Message{}, err
		}
	}
	return m, tx.Commit()
}
