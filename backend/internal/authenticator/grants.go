package authenticator

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/google/uuid"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

const effectiveSources = `WITH RECURSIVE live AS (
	SELECT s.id,s.kind,s.holder_org_id,s.membership_id FROM grant_source s
	JOIN organization o ON o.id=s.holder_org_id WHERE s.registration_id=? AND s.kind='root_distribution' AND s.ended_at IS NULL AND o.state='active'
	UNION ALL
	SELECT s.id,s.kind,s.holder_org_id,s.membership_id FROM live parent JOIN grant_edge e ON e.upstream_id=parent.id
	JOIN grant_source s ON s.id=e.child_id JOIN organization o ON o.id=s.holder_org_id
	WHERE s.ended_at IS NULL AND o.state='active'
)`

func eligible(ctx context.Context, tx *sql.Tx, account, registration, base uuid.UUID) (bool, error) {
	var yes bool
	err := tx.QueryRowContext(ctx, effectiveSources+` SELECT
		EXISTS(SELECT 1 FROM membership m WHERE m.account_id=? AND m.org_id=? AND m.live_slot=1 AND m.started_at<=UTC_TIMESTAMP(6))
		OR EXISTS(SELECT 1 FROM admin_duty d JOIN organization o ON o.id=d.org_id JOIN account a ON a.id=d.account_id
			WHERE d.account_id=? AND d.live_slot=1 AND o.state='active' AND a.home_base_id=? AND
			((o.kind='base' AND o.id=?) OR (o.kind='department' AND o.parent_id=?)))
		OR EXISTS(SELECT 1 FROM live s JOIN membership m ON m.org_id=s.holder_org_id AND m.live_slot=1
			WHERE m.account_id=? AND (s.kind='org_use' OR (s.kind='member_use' AND m.id=s.membership_id)))`,
		registration[:], account[:], base[:], account[:], base[:], base[:], base[:], account[:]).Scan(&yes)
	return yes, err
}

type NewApplication struct {
	Base     uuid.UUID `json:"base_id"`
	Key      string    `json:"app_key"`
	Name     string    `json:"name"`
	Client   string    `json:"client_id"`
	Audience string    `json:"audience"`
	Redirect string    `json:"redirect_uri"`
	TTL      uint32    `json:"ttl_seconds"`
	Reason   string    `json:"reason"`
}

func (p *Platform) RegisterApplication(ctx context.Context, a Actor, key string, in NewApplication) (Result, error) {
	if !a.System {
		return Result{}, ErrForbidden
	}
	if in.Key == "" || len([]rune(in.Key)) > 128 || in.Name == "" || len([]rune(in.Name)) > 160 || in.TTL == 0 || !reasonOK(in.Reason) {
		return Result{}, engine.ErrInput
	}
	return p.operation(ctx, a.ID.String(), "register_application", key, in, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (Result, error) {
		base, _, err := lockOrganization(ctx, tx, in.Base, true)
		if err != nil {
			return Result{}, err
		}
		if base.Kind != "base" {
			return Result{}, ErrConflict
		}
		if err := lockActor(ctx, tx, a); err != nil {
			return Result{}, err
		}
		id, stream, root := uuid.New(), uuid.New(), uuid.New()
		appSecret, oidcSecret := opaque(), opaque()
		fp := p.keys.Make("application-credential", appSecret)
		if _, err := tx.ExecContext(ctx, `INSERT INTO app_registration (id,app_key,name,base_id,state,ttl_seconds,credential_version,credential_digest,
			fingerprint_version,credential_expires_at) VALUES (?,?,?,?,'active',?,1,?,?,TIMESTAMPADD(SECOND,?,UTC_TIMESTAMP(6)))`,
			id[:], in.Key, in.Name, in.Base[:], in.TTL, fp.Digest[:], fp.Version, in.TTL); err != nil {
			return Result{}, err
		}
		if err := p.engine.ProvisionClient(ctx, tx, in.Client, in.Audience, in.Redirect, oidcSecret, id); err != nil {
			return Result{}, err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO delivery_progress (registration_id,stream_epoch) VALUES (?,?)", id[:], stream[:]); err != nil {
			return Result{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO grant_source (id,registration_id,holder_org_id,kind,granted_by,created_at)
			VALUES (?,?,?,'root_distribution',?,UTC_TIMESTAMP(6))`, root[:], id[:], base.ID[:], a.ID[:]); err != nil {
			return Result{}, err
		}
		return Result{ID: id, State: "active", OIDCSecret: oidcSecret, AppCredential: appSecret}, writeAudit(ctx, tx, a, base.ID, uuid.Nil, id, op, "register_application", in.Reason)
	})
}

type GrantRequest struct {
	Org          uuid.UUID `json:"acting_org_id"`
	Registration uuid.UUID `json:"registration_id"`
	Upstream     uuid.UUID `json:"upstream_id"`
	Target       uuid.UUID `json:"target_org_id"`
	Member       uuid.UUID `json:"membership_id"`
	Kind         string    `json:"kind"`
	Reason       string    `json:"reason"`
}

func (p *Platform) Grant(ctx context.Context, a Actor, key string, in GrantRequest) (Result, error) {
	if a.System {
		return Result{}, ErrForbidden
	}
	if !reasonOK(in.Reason) || (in.Kind != "distribution" && in.Kind != "org_use" && in.Kind != "member_use") {
		return Result{}, engine.ErrInput
	}
	return p.operation(ctx, a.ID.String(), "grant", key, in, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (Result, error) {
		target, base, err := lockOrganization(ctx, tx, in.Target, true)
		if err != nil {
			return Result{}, err
		}
		chain, err := hierarchy(ctx, tx, target.ID)
		if err != nil {
			return Result{}, err
		}
		descendant := false
		for _, o := range chain[:len(chain)-1] {
			descendant = descendant || o.ID == in.Org
		}
		if in.Kind == "member_use" {
			if target.ID != in.Org || in.Member == uuid.Nil {
				return Result{}, ErrForbidden
			}
		} else if !descendant || in.Member != uuid.Nil {
			return Result{}, ErrForbidden
		}
		if err := lockActor(ctx, tx, a); err != nil {
			return Result{}, err
		}
		duty, err := activeDuty(ctx, tx, a.ID, in.Org)
		if err != nil {
			return Result{}, err
		}
		if err := lockApplication(ctx, tx, in.Registration, base); err != nil {
			return Result{}, err
		}
		var valid bool
		if err := tx.QueryRowContext(ctx, effectiveSources+` SELECT EXISTS(SELECT 1 FROM live WHERE id=? AND holder_org_id=?
			AND kind IN ('root_distribution','distribution'))`, in.Registration[:], in.Upstream[:], in.Org[:]).Scan(&valid); err != nil {
			return Result{}, err
		}
		if !valid {
			return Result{}, ErrForbidden
		}
		if in.Member != uuid.Nil {
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM membership WHERE org_id=? AND id=? AND live_slot=1)", in.Org[:], in.Member[:]).Scan(&valid); err != nil {
				return Result{}, err
			}
			if !valid {
				return Result{}, ErrConflict
			}
		}
		before, err := snapshotEligibility(ctx, tx, in.Registration, base)
		if err != nil {
			return Result{}, err
		}
		id := uuid.New()
		if _, err := tx.ExecContext(ctx, `INSERT INTO grant_source (id,registration_id,holder_org_id,membership_id,kind,granted_by,issuer_duty_id,issuer_org_id,created_at)
			VALUES (?,?,?,?,?,?,?,?,UTC_TIMESTAMP(6))`, id[:], in.Registration[:], target.ID[:], dbx.NullableID(in.Member), in.Kind, a.ID[:], duty[:], in.Org[:]); err != nil {
			return Result{}, err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO grant_edge (child_id,registration_id,upstream_id) VALUES (?,?,?)", id[:], in.Registration[:], in.Upstream[:]); err != nil {
			return Result{}, err
		}
		if err := publishEligibility(ctx, tx, before, op, in.Registration, base, false); err != nil {
			return Result{}, err
		}
		return Result{ID: id, State: "active"}, writeAudit(ctx, tx, a, in.Org, uuid.Nil, in.Registration, op, "grant", in.Reason)
	})
}

type Revocation struct {
	Org       uuid.UUID `json:"acting_org_id"`
	Immediate bool      `json:"immediate"`
	Reason    string    `json:"reason"`
}

func (p *Platform) RevokeGrant(ctx context.Context, a Actor, id uuid.UUID, key string, in Revocation) (Result, error) {
	if !reasonOK(in.Reason) {
		return Result{}, engine.ErrInput
	}
	return p.operation(ctx, a.ID.String(), "revoke_grant", key, struct {
		ID    uuid.UUID
		Input Revocation
	}{id, in}, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (Result, error) {
		var registration, owner, base uuid.UUID
		var kind string
		err := tx.QueryRowContext(ctx, `SELECT s.registration_id,s.issuer_org_id,r.base_id,s.kind FROM grant_source s
			JOIN app_registration r ON r.id=s.registration_id WHERE s.id=?`, id[:]).Scan(&registration, &owner, &base, &kind)
		if err != nil {
			return Result{}, domainError(err)
		}
		if kind == "root_distribution" {
			return Result{}, ErrForbidden
		}
		org := in.Org
		if a.System && org == uuid.Nil {
			org = base
		}
		_, actingBase, err := lockOrganization(ctx, tx, org, true)
		if err != nil {
			return Result{}, err
		}
		if actingBase != base {
			return Result{}, ErrForbidden
		}
		if err := lockActor(ctx, tx, a); err != nil {
			return Result{}, err
		}
		if _, err := requireDuty(ctx, tx, a, org); err != nil {
			return Result{}, err
		}
		if err := lockApplication(ctx, tx, registration, base); err != nil {
			return Result{}, err
		}
		if !a.System && owner != org {
			var parent bool
			err := tx.QueryRowContext(ctx, `WITH RECURSIVE chain AS (
				SELECT s.id,s.issuer_org_id FROM grant_source s WHERE s.id=? UNION ALL
				SELECT g.id,g.issuer_org_id FROM chain c JOIN grant_edge e ON e.child_id=c.id JOIN grant_source g ON g.id=e.upstream_id
			) SELECT EXISTS(SELECT 1 FROM chain WHERE issuer_org_id=?)`, id[:], org[:]).Scan(&parent)
			if err != nil {
				return Result{}, err
			}
			if !parent {
				return Result{}, ErrForbidden
			}
		}
		before, err := snapshotEligibility(ctx, tx, registration, base)
		if err != nil {
			return Result{}, err
		}
		_, err = tx.ExecContext(ctx, `WITH RECURSIVE branch AS (
			SELECT id FROM grant_source WHERE id=? UNION ALL
			SELECT e.child_id FROM branch b JOIN grant_edge e ON e.upstream_id=b.id
		) UPDATE grant_source s JOIN branch b ON b.id=s.id SET s.ended_at=UTC_TIMESTAMP(6) WHERE s.ended_at IS NULL`, id[:])
		if err != nil {
			return Result{}, err
		}
		if err := publishEligibility(ctx, tx, before, op, registration, base, in.Immediate); err != nil {
			return Result{}, err
		}
		return Result{ID: id, State: "revoked"}, writeAudit(ctx, tx, a, org, uuid.Nil, registration, op, "revoke_grant", in.Reason)
	})
}

func lockApplication(ctx context.Context, tx *sql.Tx, id, base uuid.UUID) error {
	var actual uuid.UUID
	err := tx.QueryRowContext(ctx, "SELECT base_id FROM app_registration WHERE id=? AND state<>'closed' FOR UPDATE", id[:]).Scan(&actual)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && actual != base) {
		return ErrMissing
	}
	return err
}

func lockBaseApplications(ctx context.Context, tx *sql.Tx, base uuid.UUID) ([]uuid.UUID, error) {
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

func snapshotEligibility(ctx context.Context, tx *sql.Tx, registration, base uuid.UUID) (map[uuid.UUID]bool, error) {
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
		ok, err := eligible(ctx, tx, id, registration, base)
		if err != nil {
			return nil, err
		}
		result[id] = ok
	}
	return result, nil
}

func publishEligibility(ctx context.Context, tx *sql.Tx, before map[uuid.UUID]bool, op, registration, base uuid.UUID, immediate bool) error {
	for id, old := range before {
		current, err := eligible(ctx, tx, id, registration, base)
		if err != nil {
			return err
		}
		if current == old {
			continue
		}
		if err := publishAccess(ctx, tx, op, registration, id, current, immediate && !current); err != nil {
			return err
		}
	}
	return nil
}

func publishAccess(ctx context.Context, tx *sql.Tx, operation, registration, account uuid.UUID, allowed, immediate bool) error {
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
