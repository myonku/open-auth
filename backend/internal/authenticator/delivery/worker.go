package delivery

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/dbx"
)

type Worker struct{ DB *sql.DB }

// Step advances only the next sequence of each ready registration. A failed
// registration is backed off independently of other registrations.
func (w Worker) Step(ctx context.Context) error {
	rows, err := w.DB.QueryContext(ctx, `SELECT e.registration_id FROM outbox_event e JOIN delivery_progress p
		ON p.registration_id=e.registration_id AND p.stream_epoch=e.stream_epoch AND GREATEST(p.materialized_seq,p.reconciled_seq)+1=e.seq
		WHERE e.materialized_at IS NULL AND e.next_attempt_at<=UTC_TIMESTAMP(6)
		ORDER BY e.next_attempt_at,e.registration_id LIMIT 32`)
	if err != nil {
		return err
	}
	var ready []uuid.UUID
	for rows.Next() {
		var reg uuid.UUID
		if err := rows.Scan(&reg); err != nil {
			rows.Close()
			return err
		}
		ready = append(ready, reg)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var failures error
	for _, reg := range ready {
		event, err := w.materialize(ctx, reg)
		if err == nil {
			continue
		}
		if event != uuid.Nil {
			_, retryErr := w.DB.ExecContext(ctx, `UPDATE outbox_event SET next_attempt_at=TIMESTAMPADD(SECOND,
				LEAST(300,POW(2,LEAST(attempts,9))),UTC_TIMESTAMP(6)),attempts=attempts+1,last_error_code='MATERIALIZATION_FAILED'
				WHERE event_id=? AND materialized_at IS NULL`, event[:])
			err = errors.Join(err, retryErr)
		}
		failures = errors.Join(failures, fmt.Errorf("materialize registration %s: %w", reg, err))
	}
	return failures
}

func (w Worker) materialize(ctx context.Context, reg uuid.UUID) (uuid.UUID, error) {
	tx, err := dbx.Begin(ctx, w.DB)
	if err != nil {
		return uuid.Nil, err
	}
	defer tx.Rollback()
	var marker int
	if err := tx.QueryRowContext(ctx, "SELECT 1 FROM app_registration WHERE id=? FOR UPDATE", reg[:]).Scan(&marker); err != nil {
		return uuid.Nil, err
	}
	p, err := ReadProgress(ctx, tx, reg)
	if err != nil {
		return uuid.Nil, err
	}
	e := Event{Registration: reg, Epoch: p.Epoch, Sequence: max(p.Materialized, p.Reconciled) + 1}
	var data []byte
	var scopeConfirmed bool
	err = tx.QueryRowContext(ctx, `SELECT event_id,event_type,safe_payload,committed_at,subject_scope_confirmed FROM outbox_event
		WHERE registration_id=? AND stream_epoch=? AND seq=? AND materialized_at IS NULL AND next_attempt_at<=UTC_TIMESTAMP(6)`,
		reg[:], p.Epoch[:], e.Sequence).Scan(&e.ID, &e.Type, &data, &e.CommittedAt, &scopeConfirmed)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, nil
	}
	if err != nil {
		return e.ID, err
	}
	if err := json.Unmarshal(data, &e.Payload); err != nil {
		return e.ID, err
	}
	if e.Mode == "immediate" {
		e.Mode = "instant"
	}
	// Legacy producers could queue a subject event after signing but before admission.
	// A prior admission in the same epoch proves visibility independently of machine clocks.
	if e.Scope == "subject" && !scopeConfirmed {
		var known bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM app_subject s JOIN admission a
			ON a.registration_id=s.registration_id AND a.account_id=s.account_id
			WHERE s.registration_id=? AND s.external_subject=? AND a.stream_epoch=? AND a.admitted_seq<?)`,
			reg[:], e.Subject, p.Epoch[:], e.Sequence).Scan(&known)
		if err != nil {
			return e.ID, err
		}
		if !known {
			e.HideSubject()
		}
	}
	data, err = json.Marshal(e.Payload)
	if err != nil {
		return e.ID, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO app_event
		(registration_id,stream_epoch,seq,event_id,event_type,public_payload,committed_at) VALUES (?,?,?,?,?,?,?)`,
		reg[:], p.Epoch[:], e.Sequence, e.ID[:], e.Type, data, e.CommittedAt); err != nil {
		return e.ID, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE outbox_event SET materialized_at=GREATEST(committed_at,UTC_TIMESTAMP(6)),last_error_code=NULL
		WHERE event_id=?`, e.ID[:]); err != nil {
		return e.ID, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE delivery_progress SET materialized_seq=? WHERE registration_id=?", e.Sequence, reg[:]); err != nil {
		return e.ID, err
	}
	return e.ID, tx.Commit()
}

// Maintain removes expired data in small batches. Pending outbox records are
// never deleted here, including pending work for a closed registration.
func (w Worker) Maintain(ctx context.Context) error {
	for _, query := range []string{
		"DELETE FROM app_event WHERE committed_at<=TIMESTAMPADD(DAY,-7,UTC_TIMESTAMP(6)) ORDER BY committed_at LIMIT 500",
		`DELETE FROM outbox_event WHERE materialized_at<=TIMESTAMPADD(DAY,-14,UTC_TIMESTAMP(6))
			AND NOT (event_type='registration_changed' AND safe_payload->>'$.registration_state' <=> 'closed')
			ORDER BY materialized_at LIMIT 500`,
		"DELETE FROM reconcile_batch WHERE expires_at<=UTC_TIMESTAMP(6) ORDER BY expires_at LIMIT 500",
		"DELETE FROM audit_entry WHERE retain_until<=UTC_TIMESTAMP(6) ORDER BY retain_until LIMIT 500",
	} {
		if _, err := w.DB.ExecContext(ctx, query); err != nil {
			return err
		}
	}
	return nil
}

func (w Worker) Run(ctx context.Context, closeDue func(context.Context) error) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	nextMaintenance := time.Now()
	for ctx.Err() == nil {
		work, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := w.Step(work)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Warn("event materialization deferred", "result", "MATERIALIZATION_FAILED")
		}
		work, cancel = context.WithTimeout(ctx, 3*time.Second)
		err = closeDue(work)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Warn("scheduled registration closure deferred", "result", "CLOSURE_FAILED")
		}
		if !time.Now().Before(nextMaintenance) {
			work, cancel = context.WithTimeout(ctx, 3*time.Second)
			err := w.Maintain(work)
			cancel()
			if err != nil && ctx.Err() == nil {
				slog.Warn("delivery retention deferred", "result", "RETENTION_FAILED")
			}
			nextMaintenance = time.Now().Add(time.Minute)
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}
