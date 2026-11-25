package dbx

import (
	"context"
	"database/sql"
	"strconv"

	"github.com/google/uuid"
)

func Begin(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	return db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
}

type requestKey struct{}

type request struct {
	id    uuid.UUID
	audit AuditFields
}

// AuditFields holds verified identity and the known objects of a single request.
type AuditFields struct {
	Actor, ActingOrg, Subject, Registration, ScopeOrg uuid.UUID
}

func WithRequestID(ctx context.Context, id uuid.UUID) context.Context {
	return context.WithValue(ctx, requestKey{}, &request{id: id})
}

func RequestID(ctx context.Context) uuid.UUID {
	if r, ok := ctx.Value(requestKey{}).(*request); ok {
		return r.id
	}
	return uuid.Nil
}

func RequestAudit(ctx context.Context) *AuditFields {
	if r, ok := ctx.Value(requestKey{}).(*request); ok {
		return &r.audit
	}
	return &AuditFields{}
}

func Audit(ctx context.Context, tx *sql.Tx, account, registration uuid.UUID, action, outcome, code string) error {
	fields := RequestAudit(ctx)
	if account != uuid.Nil {
		fields.Subject = account
	}
	if registration != uuid.Nil {
		fields.Registration = registration
	}
	return auditOutcome(ctx, tx, *fields, action, outcome, code)
}

func auditOutcome(ctx context.Context, tx *sql.Tx, fields AuditFields, action, outcome, code string) error {
	id := uuid.New()
	_, err := tx.ExecContext(ctx, `INSERT INTO audit_entry
		(id,occurred_at,retain_until,category,actor_id,acting_org_id,subject_id,registration_id,scope_org_id,action,outcome,result_code,request_id)
		VALUES (?,UTC_TIMESTAMP(6),TIMESTAMPADD(DAY,365,UTC_TIMESTAMP(6)),'security',?,?,?,?,?,?,?,?,?)`,
		id[:], NullableID(fields.Actor), NullableID(fields.ActingOrg), NullableID(fields.Subject), NullableID(fields.Registration),
		NullableID(fields.ScopeOrg), action, outcome, code, NullableID(RequestID(ctx)))
	return err
}

func NullableID(id uuid.UUID) any {
	if id == uuid.Nil {
		return nil
	}
	return id[:]
}

// AuditRead commits with a protected read. Denials and security results use Audit.
func AuditRead(ctx context.Context, tx *sql.Tx, actor, org, subject, registration uuid.UUID, action string) error {
	id := uuid.New()
	_, err := tx.ExecContext(ctx, `INSERT INTO audit_entry
		(id,occurred_at,retain_until,category,actor_id,acting_org_id,subject_id,registration_id,scope_org_id,action,outcome,result_code,request_id)
		VALUES (?,UTC_TIMESTAMP(6),TIMESTAMPADD(DAY,30,UTC_TIMESTAMP(6)),'routine_read',?,?,?,?,?,?,'success','OK',?)`,
		id[:], NullableID(actor), NullableID(org), NullableID(subject), NullableID(registration), NullableID(org), action, NullableID(RequestID(ctx)))
	return err
}

// AuditResponse records the returned outcome when no matching use-case audit exists.
func AuditResponse(ctx context.Context, db *sql.DB, action string, status int, code string) error {
	tx, err := Begin(ctx, db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id := RequestID(ctx)
	fields := *RequestAudit(ctx)
	var exists bool
	if status < 400 {
		err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM audit_entry WHERE request_id=?)", id[:]).Scan(&exists)
		if err == nil && !exists {
			err = AuditRead(ctx, tx, fields.Actor, fields.ScopeOrg, fields.Subject, fields.Registration, action)
		}
	} else {
		if code == "" {
			code = "HTTP_" + strconv.Itoa(status)
		}
		outcome := "denied"
		if status >= 500 {
			outcome = "error"
		}
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM audit_entry WHERE request_id=? AND outcome=? AND result_code=?
			AND actor_id <=> ? AND acting_org_id <=> ? AND subject_id <=> ? AND registration_id <=> ? AND scope_org_id <=> ?)`,
			id[:], outcome, code, NullableID(fields.Actor), NullableID(fields.ActingOrg), NullableID(fields.Subject),
			NullableID(fields.Registration), NullableID(fields.ScopeOrg)).Scan(&exists)
		if err == nil && !exists {
			err = auditOutcome(ctx, tx, fields, action, outcome, code)
		}
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
