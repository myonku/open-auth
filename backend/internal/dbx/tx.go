package dbx

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
)

func Begin(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	return db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
}

type requestKey struct{}

func WithRequestID(ctx context.Context, id uuid.UUID) context.Context {
	return context.WithValue(ctx, requestKey{}, id)
}

func RequestID(ctx context.Context) uuid.UUID {
	id, _ := ctx.Value(requestKey{}).(uuid.UUID)
	return id
}

func Audit(ctx context.Context, tx *sql.Tx, account, registration uuid.UUID, action, outcome, code string) error {
	id := uuid.New()
	request := RequestID(ctx)
	_, err := tx.ExecContext(ctx, `INSERT INTO audit_entry
		(id,occurred_at,retain_until,category,subject_id,registration_id,action,outcome,result_code,request_id)
		VALUES (?,UTC_TIMESTAMP(6),TIMESTAMPADD(DAY,365,UTC_TIMESTAMP(6)),'security',?,?,?,?,?,?)`,
		id[:], NullableID(account), NullableID(registration), action, outcome, code, NullableID(request))
	return err
}

func NullableID(id uuid.UUID) any {
	if id == uuid.Nil {
		return nil
	}
	return id[:]
}
