package platform

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type Task struct {
	ID           uuid.UUID `json:"id"`
	Operation    uuid.UUID `json:"operation_id"`
	Registration uuid.UUID `json:"registration_id,omitempty"`
	Kind         string    `json:"kind"`
	State        string    `json:"state"`
	Version      uint64    `json:"target_version,string"`
	Attempts     uint32    `json:"attempts"`
	Next         time.Time `json:"next_attempt_at"`
	Code         string    `json:"last_error_code,omitempty"`
}

func readTask(ctx context.Context, tx *sql.Tx, id uuid.UUID) (Task, error) {
	out := Task{ID: id, Kind: "event"}
	err := tx.QueryRowContext(ctx, `SELECT e.operation_id,e.registration_id,e.seq,CASE
		WHEN e.materialized_at IS NOT NULL THEN 'materialized'
		WHEN e.stream_epoch=p.stream_epoch AND e.seq<=p.reconciled_seq THEN 'reconciled' ELSE 'pending' END,
		e.attempts,e.next_attempt_at,COALESCE(e.last_error_code,'') FROM outbox_event e
		JOIN delivery_progress p ON p.registration_id=e.registration_id WHERE e.event_id=?`, id[:]).
		Scan(&out.Operation, &out.Registration, &out.Version, &out.State, &out.Attempts, &out.Next, &out.Code)
	if errors.Is(err, sql.ErrNoRows) {
		out.Kind = "mail"
		err = tx.QueryRowContext(ctx, `SELECT operation_id,COALESCE(expected_email_version,0),state,attempts,next_attempt_at,COALESCE(last_error_code,'')
			FROM mail_delivery WHERE id=?`, id[:]).Scan(&out.Operation, &out.Version, &out.State, &out.Attempts, &out.Next, &out.Code)
	}
	return out, operation.DomainError(err)
}

func (p *Service) Task(ctx context.Context, a session.Actor, id, org uuid.UUID) (Task, error) {
	var out Task
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err := session.LockActor(ctx, tx, a); err != nil {
		return out, err
	}
	out, err = readTask(ctx, tx, id)
	if err != nil {
		return out, err
	}
	if !a.System {
		if err := canReadOperation(ctx, tx, a, out.Operation, org); err != nil {
			return out, err
		}
	}
	if err := dbx.AuditRead(ctx, tx, a.ID, org, uuid.Nil, out.Registration, "task_status"); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

type TaskRetry struct {
	Org     uuid.UUID `json:"acting_org_id"`
	Version *uint64   `json:"expected_version,string"`
}

func (p *Service) RetryTask(ctx context.Context, a session.Actor, id uuid.UUID, key string, in TaskRetry) (operation.Result, error) {
	if in.Version == nil {
		return operation.Result{}, engine.ErrInput
	}
	var task Task
	return p.Operations.RunChecked(ctx, a.ID.String(), "retry_task", key, struct {
		ID    uuid.UUID
		Input TaskRetry
	}{id, in},
		func(ctx context.Context, tx *sql.Tx) error {
			if err := session.LockActor(ctx, tx, a); err != nil {
				return err
			}
			var err error
			task, err = readTask(ctx, tx, id)
			if err != nil {
				return err
			}
			if !a.System {
				return canReadOperation(ctx, tx, a, task.Operation, in.Org)
			}
			return nil
		}, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
			if task.State != "pending" || task.Version != *in.Version {
				return operation.Result{}, authenticator.ErrVersion
			}
			var res sql.Result
			var err error
			if task.Kind == "event" {
				var marker int
				if err := tx.QueryRowContext(ctx, "SELECT 1 FROM app_registration WHERE id=? FOR UPDATE", task.Registration[:]).Scan(&marker); err != nil {
					return operation.Result{}, err
				}
				// Only the current stream's next event can be retried.
				res, err = tx.ExecContext(ctx, `UPDATE outbox_event e JOIN delivery_progress p ON p.registration_id=e.registration_id
					SET e.next_attempt_at=GREATEST(UTC_TIMESTAMP(6),e.committed_at)
					WHERE e.event_id=? AND e.stream_epoch=p.stream_epoch AND e.seq=GREATEST(p.materialized_seq,p.reconciled_seq)+1
					AND e.materialized_at IS NULL`, id[:])
			} else {
				res, err = p.Credentials.RetryMail(ctx, tx, id)
			}
			if err != nil {
				return operation.Result{}, err
			}
			affected, err := res.RowsAffected()
			if err != nil {
				return operation.Result{}, err
			}
			if affected != 1 {
				return operation.Result{}, authenticator.ErrVersion
			}
			return operation.Result{ID: id, State: "pending"}, operation.Audit(ctx, tx, a.ID, in.Org, uuid.Nil, task.Registration, op, "retry_task")
		})
}
