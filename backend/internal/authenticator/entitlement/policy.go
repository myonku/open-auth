package entitlement

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/delivery"
)

const EffectiveSources = effectiveSourcesStart + "s.registration_id=?" + effectiveSourcesEnd
const EffectiveBaseSources = effectiveSourcesStart + "s.registration_id IN (SELECT id FROM app_registration WHERE base_id=?)" + effectiveSourcesEnd

const effectiveSourcesStart = `WITH RECURSIVE live AS (
	SELECT s.id,s.registration_id,s.kind,s.holder_org_id,s.membership_id FROM grant_source s
	JOIN organization o ON o.id=s.holder_org_id WHERE `
const effectiveSourcesEnd = ` AND s.kind='root_distribution' AND s.ended_at IS NULL AND o.state='active'
	UNION ALL
	SELECT s.id,s.registration_id,s.kind,s.holder_org_id,s.membership_id FROM live parent JOIN grant_edge e ON e.upstream_id=parent.id
	JOIN grant_source s ON s.id=e.child_id JOIN organization o ON o.id=s.holder_org_id
	WHERE s.ended_at IS NULL AND o.state='active'
)`

// These predicates use account a, base o, effective source s and membership m.
const BaseMember = `EXISTS(SELECT 1 FROM membership m WHERE m.account_id=a.id AND m.org_id=o.id AND m.live_slot=1 AND m.started_at<=UTC_TIMESTAMP(6))`
const BaseDuty = `EXISTS(SELECT 1 FROM admin_duty d JOIN organization duty_org ON duty_org.id=d.org_id
	WHERE d.account_id=a.id AND d.live_slot=1 AND duty_org.state='active' AND a.home_base_id=o.id AND
	((duty_org.kind='base' AND duty_org.id=o.id) OR (duty_org.kind='department' AND duty_org.parent_id=o.id)))`
const GrantedUse = `m.org_id=s.holder_org_id AND m.live_slot=1 AND (s.kind='org_use' OR (s.kind='member_use' AND m.id=s.membership_id))`
const RegistrationAvailable = `r.state='active' AND r.credential_expires_at>UTC_TIMESTAMP(6)
	AND (r.close_at IS NULL OR r.close_at>UTC_TIMESTAMP(6)) AND o.state='active'`

const EligibilityPredicate = `(a.kind='cross_base' OR ` + BaseMember + ` OR ` + BaseDuty +
	` OR EXISTS(SELECT 1 FROM live s JOIN membership m ON ` + GrantedUse + ` WHERE m.account_id=a.id))`

func Eligible(ctx context.Context, tx *sql.Tx, account, registration, base uuid.UUID) (bool, error) {
	var yes bool
	err := tx.QueryRowContext(ctx, EffectiveSources+` SELECT COALESCE((SELECT `+EligibilityPredicate+`
		FROM account a JOIN organization o ON o.id=? WHERE a.id=?),FALSE)`, registration[:], base[:], account[:]).Scan(&yes)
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

type RegistrationScope struct {
	ID, Base uuid.UUID
}

// LockStatusRegistrations finds registrations affected by a locked account's status.
func LockStatusRegistrations(ctx context.Context, tx *sql.Tx, base, account uuid.UUID, crossBase bool) ([]RegistrationScope, error) {
	condition, scope := "r.base_id=?", base
	if crossBase {
		condition, scope = `EXISTS(SELECT 1 FROM app_subject s WHERE s.account_id=? AND s.registration_id=r.id)`, account
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.id,r.base_id FROM app_registration r WHERE `+condition+` AND r.state<>'closed' ORDER BY r.id FOR UPDATE`, scope[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RegistrationScope
	for rows.Next() {
		var registration RegistrationScope
		if err := rows.Scan(&registration.ID, &registration.Base); err != nil {
			return nil, err
		}
		out = append(out, registration)
	}
	return out, rows.Err()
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
	var subject string
	var admitted, active bool
	err := tx.QueryRowContext(ctx, `SELECT s.external_subject,s.first_admitted_at IS NOT NULL,a.state='active' AND NOT a.frozen
		FROM app_subject s JOIN account a ON a.id=s.account_id WHERE s.registration_id=? AND s.account_id=?`,
		registration[:], account[:]).Scan(&subject, &admitted, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	allowed = allowed && active
	payload := delivery.Payload{Scope: "subject", Subject: subject, Eligibility: &allowed, Mode: "normal"}
	kind := "eligibility_changed"
	if immediate {
		kind, payload.Mode = "access_revoked", "instant"
	}
	// A bound token may already require a cutoff even if no subject has been exposed.
	if !admitted {
		kind, payload = "watermark", delivery.Payload{Scope: "registration"}
	}
	seq, err := delivery.Publish(ctx, tx, operation, registration, kind, payload, immediate && admitted)
	if err != nil {
		return err
	}
	if immediate {
		_, err = tx.ExecContext(ctx, "UPDATE app_subject SET instant_cutoff=? WHERE registration_id=? AND account_id=?", seq, registration[:], account[:])
	}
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
