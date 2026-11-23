package entitlement

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
)

const EffectiveSources = `WITH RECURSIVE live AS (
	SELECT s.id,s.kind,s.holder_org_id,s.membership_id FROM grant_source s
	JOIN organization o ON o.id=s.holder_org_id WHERE s.registration_id=? AND s.kind='root_distribution' AND s.ended_at IS NULL AND o.state='active'
	UNION ALL
	SELECT s.id,s.kind,s.holder_org_id,s.membership_id FROM live parent JOIN grant_edge e ON e.upstream_id=parent.id
	JOIN grant_source s ON s.id=e.child_id JOIN organization o ON o.id=s.holder_org_id
	WHERE s.ended_at IS NULL AND o.state='active'
)`

func Eligible(ctx context.Context, tx *sql.Tx, account, registration, base uuid.UUID) (bool, error) {
	var yes bool
	err := tx.QueryRowContext(ctx, EffectiveSources+` SELECT
		EXISTS(SELECT 1 FROM membership m WHERE m.account_id=? AND m.org_id=? AND m.live_slot=1 AND m.started_at<=UTC_TIMESTAMP(6))
		OR EXISTS(SELECT 1 FROM admin_duty d JOIN organization o ON o.id=d.org_id JOIN account a ON a.id=d.account_id
			WHERE d.account_id=? AND d.live_slot=1 AND o.state='active' AND a.home_base_id=? AND
			((o.kind='base' AND o.id=?) OR (o.kind='department' AND o.parent_id=?)))
		OR EXISTS(SELECT 1 FROM live s JOIN membership m ON m.org_id=s.holder_org_id AND m.live_slot=1
			WHERE m.account_id=? AND (s.kind='org_use' OR (s.kind='member_use' AND m.id=s.membership_id)))`,
		registration[:], account[:], base[:], account[:], base[:], base[:], base[:], account[:]).Scan(&yes)
	return yes, err
}

func LockRegistration(ctx context.Context, tx *sql.Tx, id, base uuid.UUID) error {
	var actual uuid.UUID
	err := tx.QueryRowContext(ctx, "SELECT base_id FROM app_registration WHERE id=? AND state<>'closed' FOR UPDATE", id[:]).Scan(&actual)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && actual != base) {
		return authenticator.ErrMissing
	}
	return err
}

func LockBaseRegistrations(ctx context.Context, tx *sql.Tx, base uuid.UUID) ([]uuid.UUID, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id FROM app_registration WHERE base_id=? AND state<>'closed' ORDER BY id FOR UPDATE", base[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func Snapshot(ctx context.Context, tx *sql.Tx, registration, base uuid.UUID) (map[uuid.UUID]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT account_id FROM app_subject WHERE registration_id=? ORDER BY account_id`, registration[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[uuid.UUID]bool)
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for _, id := range ids {
		ok, err := Eligible(ctx, tx, id, registration, base)
		if err != nil {
			return nil, err
		}
		result[id] = ok
	}
	return result, nil
}

func PublishChanges(ctx context.Context, tx *sql.Tx, before map[uuid.UUID]bool, op, registration, base uuid.UUID, immediate bool) error {
	for id, old := range before {
		current, err := Eligible(ctx, tx, id, registration, base)
		if err != nil {
			return err
		}
		if current == old {
			continue
		}
		if err := Publish(ctx, tx, op, registration, id, current, immediate && !current); err != nil {
			return err
		}
	}
	return nil
}

func Publish(ctx context.Context, tx *sql.Tx, operation, registration, account uuid.UUID, allowed, immediate bool) error {
	var stream uuid.UUID
	var seq uint64
	var subject string
	err := tx.QueryRowContext(ctx, `SELECT d.stream_epoch,d.committed_seq,s.external_subject FROM delivery_progress d
		JOIN app_subject s ON s.registration_id=d.registration_id WHERE d.registration_id=? AND s.account_id=?`, registration[:], account[:]).
		Scan(&stream, &seq, &subject)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	seq++
	if _, err := tx.ExecContext(ctx, "UPDATE delivery_progress SET committed_seq=? WHERE registration_id=?", seq, registration[:]); err != nil {
		return err
	}
	mode := "normal"
	if immediate {
		mode = "immediate"
		if _, err := tx.ExecContext(ctx, "UPDATE app_subject SET instant_cutoff=? WHERE registration_id=? AND account_id=?", seq, registration[:], account[:]); err != nil {
			return err
		}
	}
	id := uuid.New()
	kind := "eligibility_changed"
	var cutoff any
	if immediate {
		kind = "access_revoked"
		cutoff = seq
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO outbox_event (event_id,operation_id,registration_id,stream_epoch,seq,event_type,safe_payload,committed_at,next_attempt_at)
		VALUES (?,?,?,?,?,?,JSON_OBJECT('scope','subject','subject',?,'eligibility',CAST(? AS JSON),'revocation_mode',?,'instant_cutoff',CAST(? AS CHAR)),
			UTC_TIMESTAMP(6),UTC_TIMESTAMP(6))`,
		id[:], operation[:], registration[:], stream[:], seq, kind, subject, strconv.FormatBool(allowed), mode, cutoff)
	return err
}

func ForAccount(ctx context.Context, tx *sql.Tx, id, base uuid.UUID, apps []uuid.UUID) (map[uuid.UUID]bool, error) {
	result := make(map[uuid.UUID]bool)
	for _, app := range apps {
		ok, err := Eligible(ctx, tx, id, app, base)
		if err != nil {
			return nil, err
		}
		result[app] = ok
	}
	return result, nil
}

func PublishAccountChanges(ctx context.Context, tx *sql.Tx, before map[uuid.UUID]bool, op, id, base uuid.UUID, apps []uuid.UUID) error {
	for _, app := range apps {
		ok, err := Eligible(ctx, tx, id, app, base)
		if err != nil {
			return err
		}
		if before[app] != ok {
			if err := Publish(ctx, tx, op, app, id, ok, false); err != nil {
				return err
			}
		}
	}
	return nil
}
