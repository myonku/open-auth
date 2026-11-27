package platform

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/organization"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type AuditFilter struct {
	Org             uuid.UUID
	From, To        time.Time
	Action, Outcome string
	Cursor          string
	Limit           int
	Export          bool
}

type AuditEntry struct {
	ID           uuid.UUID  `json:"id"`
	At           time.Time  `json:"occurred_at"`
	Actor        *uuid.UUID `json:"actor_id,omitempty"`
	Subject      *uuid.UUID `json:"subject_id,omitempty"`
	Org          *uuid.UUID `json:"scope_org_id,omitempty"`
	Registration *uuid.UUID `json:"registration_id,omitempty"`
	Action       string     `json:"action"`
	Outcome      string     `json:"outcome"`
	Result       string     `json:"result_code"`
	Request      *uuid.UUID `json:"request_id,omitempty"`
	Operation    *uuid.UUID `json:"operation_id,omitempty"`
}

type AuditPage struct {
	Data []AuditEntry `json:"data"`
	Next string       `json:"next_cursor,omitempty"`
}

type auditCursor struct {
	From, To, At time.Time
	ID           uuid.UUID
	Expires      time.Time
}

func (p *Service) AuditPage(ctx context.Context, a session.Actor, filter AuditFilter) (AuditPage, error) {
	page := AuditPage{Data: []AuditEntry{}}
	if filter.Limit == 0 {
		filter.Limit = 50
	}
	if filter.Limit < 1 || filter.Limit > 100 || len(filter.Action) > 96 || (filter.Outcome != "" && filter.Outcome != "success" &&
		filter.Outcome != "denied" && filter.Outcome != "error") || len(filter.Cursor) > 1024 {
		return page, engine.ErrInput
	}
	now := time.Now().UTC()
	cursor := auditCursor{From: filter.From, To: filter.To, Expires: now.Add(15 * time.Minute)}
	scope := strings.Join([]string{"audit-cursor", a.ID.String(), filter.Org.String(), filter.Action, filter.Outcome}, "/")
	if filter.Export {
		scope += "/export"
	}
	if filter.Cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(filter.Cursor)
		if err != nil {
			return page, engine.ErrInput
		}
		data, err := p.cipher.Open(scope, raw)
		if err != nil || json.Unmarshal([]byte(data), &cursor) != nil || !cursor.Expires.After(now) ||
			(!filter.From.IsZero() && !filter.From.Equal(cursor.From)) || (!filter.To.IsZero() && !filter.To.Equal(cursor.To)) {
			return page, engine.ErrInput
		}
	}
	if cursor.To.IsZero() {
		cursor.To = now
	}
	if cursor.From.IsZero() {
		cursor.From = cursor.To.Add(-30 * 24 * time.Hour)
	}
	maxDays := 365
	if filter.Export {
		maxDays = 30
	}
	if !cursor.From.Before(cursor.To) || cursor.To.Sub(cursor.From) > time.Duration(maxDays)*24*time.Hour {
		return page, engine.ErrInput
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if err := checkAuditScope(ctx, tx, a, filter.Org); err != nil {
		return page, err
	}
	query := `SELECT id,occurred_at,actor_id,subject_id,scope_org_id,registration_id,action,outcome,result_code,request_id,operation_id
		FROM audit_entry WHERE retain_until>UTC_TIMESTAMP(6) AND occurred_at>=? AND occurred_at<=?`
	args := []any{cursor.From, cursor.To}
	if filter.Org != uuid.Nil {
		query += " AND scope_org_id=?"
		args = append(args, filter.Org[:])
	}
	if !a.System {
		query += " AND category='business_write'"
	}
	if filter.Action != "" {
		query += " AND action=?"
		args = append(args, filter.Action)
	}
	if filter.Outcome != "" {
		query += " AND outcome=?"
		args = append(args, filter.Outcome)
	}
	if cursor.ID != uuid.Nil {
		query += " AND (occurred_at<? OR (occurred_at=? AND id<?))"
		args = append(args, cursor.At, cursor.At, cursor.ID[:])
	}
	rows, err := tx.QueryContext(ctx, query+" ORDER BY occurred_at DESC,id DESC LIMIT ?", append(args, filter.Limit+1)...)
	if err != nil {
		return page, err
	}
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.At, &e.Actor, &e.Subject, &e.Org, &e.Registration, &e.Action, &e.Outcome, &e.Result, &e.Request, &e.Operation); err != nil {
			rows.Close()
			return page, err
		}
		if !a.System {
			e.Request = nil
		}
		page.Data = append(page.Data, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return page, err
	}
	if len(page.Data) > filter.Limit {
		page.Data = page.Data[:filter.Limit]
		last := page.Data[len(page.Data)-1]
		cursor.At, cursor.ID = last.At, last.ID
		data, err := json.Marshal(cursor)
		if err != nil {
			return page, err
		}
		encoded, err := p.cipher.Seal(scope, string(data))
		if err != nil {
			return page, err
		}
		page.Next = base64.RawURLEncoding.EncodeToString(encoded)
	}
	action := "audit_query"
	if filter.Export {
		action = "audit_export"
	}
	if err := dbx.AuditRead(ctx, tx, a.ID, filter.Org, uuid.Nil, uuid.Nil, action); err != nil {
		return page, err
	}
	return page, tx.Commit()
}

func checkAuditScope(ctx context.Context, tx *sql.Tx, a session.Actor, org uuid.UUID) error {
	if err := session.LockActor(ctx, tx, a); err != nil {
		return err
	}
	if a.System {
		return nil
	}
	_, err := organization.ActiveDuty(ctx, tx, a.ID, org)
	return err
}

type OperationStatus struct {
	operation.Result `json:",inline"`
	Delivery         *OperationDelivery `json:"delivery,omitempty"`
}

type OperationDelivery struct {
	Events        uint64       `json:"committed_events"`
	Materialized  uint64       `json:"materialized_events"`
	Delivered     uint64       `json:"delivered_events"`
	Acked         uint64       `json:"acked_events"`
	Reconciled    uint64       `json:"reconciled_events"`
	Unconfirmed   uint64       `json:"unconfirmed_closed_events"`
	Mail          []MailStatus `json:"mail,omitempty"`
	PendingEvents []uuid.UUID  `json:"pending_event_tasks,omitempty"`
}

type MailStatus struct {
	ID       uuid.UUID `json:"id"`
	State    string    `json:"state"`
	Attempts uint32    `json:"attempts"`
	Code     string    `json:"last_error_code,omitempty"`
}

func (p *Service) OperationStatus(ctx context.Context, a session.Actor, id, org uuid.UUID, key string, workspace bool) (OperationStatus, error) {
	var out OperationStatus
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err := session.LockActor(ctx, tx, a); err != nil {
		return out, err
	}
	if key != "" {
		out.Result, err = operation.LookupByKey(ctx, tx, a.ID, key)
		id = out.Operation
	} else {
		var safe []byte
		var owner string
		err = tx.QueryRowContext(ctx, "SELECT actor_scope,safe_result FROM operation_receipt WHERE operation_id=?", id[:]).Scan(&owner, &safe)
		if err == nil && (workspace || owner != a.ID.String()) && !a.System {
			if err = canReadOperation(ctx, tx, a, id, org); err != nil {
				return out, err
			}
		}
		if err == nil {
			err = json.Unmarshal(safe, &out.Result)
		}
	}
	if err != nil {
		return out, operation.DomainError(err)
	}
	d, err := operationDelivery(ctx, tx, id)
	if err != nil {
		return out, err
	}
	if d.Events > 0 || len(d.Mail) > 0 {
		out.Delivery = &d
	}
	if err := dbx.AuditRead(ctx, tx, a.ID, org, uuid.Nil, uuid.Nil, "operation_status"); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func canReadOperation(ctx context.Context, tx *sql.Tx, a session.Actor, id, org uuid.UUID) error {
	if _, err := organization.ActiveDuty(ctx, tx, a.ID, org); err != nil {
		if errors.Is(err, authenticator.ErrForbidden) {
			return authenticator.ErrMissing
		}
		return err
	}
	var visible bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM audit_entry WHERE operation_id=?
		AND scope_org_id=? AND category='business_write' AND retain_until>UTC_TIMESTAMP(6))`, id[:], org[:]).Scan(&visible)
	if err == nil && !visible {
		err = authenticator.ErrMissing
	}
	return err
}

func operationDelivery(ctx context.Context, tx *sql.Tx, id uuid.UUID) (OperationDelivery, error) {
	var d OperationDelivery
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(e.materialized_at IS NOT NULL),0),
		COALESCE(SUM(e.event_delivered),0),COALESCE(SUM(e.event_acked),0),
		COALESCE(SUM(e.stream_epoch=p.stream_epoch AND e.seq<=p.reconciled_seq),0),
		COALESCE(SUM(e.event_type='registration_changed' AND e.safe_payload->>'$.registration_state'='closed'
			AND NOT e.event_acked),0)
		FROM outbox_event e JOIN delivery_progress p ON p.registration_id=e.registration_id WHERE e.operation_id=?`, id[:]).
		Scan(&d.Events, &d.Materialized, &d.Delivered, &d.Acked, &d.Reconciled, &d.Unconfirmed)
	if err != nil {
		return d, err
	}
	pending, err := tx.QueryContext(ctx, `SELECT event_id FROM outbox_event WHERE operation_id=? AND materialized_at IS NULL
		ORDER BY registration_id,seq LIMIT 100`, id[:])
	if err != nil {
		return d, err
	}
	for pending.Next() {
		var task uuid.UUID
		if err := pending.Scan(&task); err != nil {
			pending.Close()
			return d, err
		}
		d.PendingEvents = append(d.PendingEvents, task)
	}
	err = pending.Err()
	pending.Close()
	if err != nil {
		return d, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,state,attempts,COALESCE(last_error_code,'') FROM mail_delivery
		WHERE operation_id=? ORDER BY id LIMIT 100`, id[:])
	if err != nil {
		return d, err
	}
	defer rows.Close()
	for rows.Next() {
		var m MailStatus
		if err := rows.Scan(&m.ID, &m.State, &m.Attempts, &m.Code); err != nil {
			return d, err
		}
		d.Mail = append(d.Mail, m)
	}
	return d, rows.Err()
}
