package organization

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/account"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/session"
)

type Organization struct {
	ID      uuid.UUID `json:"id"`
	Parent  uuid.UUID `json:"parent_id"`
	Kind    string    `json:"kind"`
	Name    string    `json:"name"`
	State   string    `json:"state"`
	Version uint64    `json:"version,string"`
}

const Columns = "id,parent_id,kind,name,state,version"

func Read(ctx context.Context, tx *sql.Tx, id uuid.UUID, lock bool) (Organization, error) {
	var o Organization
	query := "SELECT " + Columns + " FROM organization WHERE id=?"
	if lock {
		query += " FOR UPDATE"
	}
	err := tx.QueryRowContext(ctx, query, id[:]).Scan(&o.ID, &o.Parent, &o.Kind, &o.Name, &o.State, &o.Version)
	return o, operation.DomainError(err)
}

func Hierarchy(ctx context.Context, tx *sql.Tx, id uuid.UUID) ([]Organization, error) {
	var chain []Organization
	for id != uuid.Nil && len(chain) < 4 {
		o, err := Read(ctx, tx, id, false)
		if err != nil {
			return nil, err
		}
		chain = append(chain, o)
		id = o.Parent
	}
	if id != uuid.Nil || len(chain) == 0 || chain[len(chain)-1].Kind != "base" {
		return nil, authenticator.ErrMissing
	}
	slices.Reverse(chain)
	return chain, nil
}

func Lock(ctx context.Context, tx *sql.Tx, id uuid.UUID, active bool) (Organization, uuid.UUID, error) {
	chain, err := Hierarchy(ctx, tx, id)
	if err != nil {
		return Organization{}, uuid.Nil, err
	}
	var org Organization
	for _, item := range chain {
		org, err = Read(ctx, tx, item.ID, true)
		if err != nil {
			return org, uuid.Nil, err
		}
		if active && org.State != "active" {
			return org, chain[0].ID, authenticator.ErrConflict
		}
	}
	return org, chain[0].ID, nil
}

func ActiveDuty(ctx context.Context, tx *sql.Tx, account, org uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRowContext(ctx, `SELECT d.id FROM admin_duty d JOIN account a ON a.id=d.account_id JOIN organization o ON o.id=d.org_id
		WHERE d.account_id=? AND d.org_id=? AND d.live_slot=1 AND a.state='active' AND NOT a.frozen AND o.state='active'`, account[:], org[:]).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return id, authenticator.ErrForbidden
	}
	return id, err
}

func LockCandidate(ctx context.Context, tx *sql.Tx, id uuid.UUID) (Organization, uuid.UUID, error) {
	o, base, err := Lock(ctx, tx, id, true)
	if errors.Is(err, authenticator.ErrConflict) || errors.Is(err, authenticator.ErrMissing) {
		err = authenticator.ErrOrganization
	}
	return o, base, err
}

func RequireDuty(ctx context.Context, tx *sql.Tx, a session.Actor, org uuid.UUID) (uuid.UUID, error) {
	if a.System {
		return uuid.Nil, nil
	}
	return ActiveDuty(ctx, tx, a.ID, org)
}

func ActiveCandidate(ctx context.Context, tx *sql.Tx, id, base uuid.UUID, allowUnset bool) error {
	var owner uuid.UUID
	var eligible bool
	err := tx.QueryRowContext(ctx, `SELECT home_base_id,kind='standard' AND state='active' AND NOT frozen AND
		NOT EXISTS(SELECT 1 FROM system_admin WHERE account_id=a.id) FROM account a WHERE id=?`, id[:]).Scan(&owner, &eligible)
	if err != nil {
		return operation.DomainError(err)
	}
	if !eligible || (owner != base && !(allowUnset && owner == uuid.Nil)) {
		return authenticator.ErrConflict
	}
	return nil
}

func BootstrapCandidate(ctx context.Context, tx *sql.Tx, id uuid.UUID) error {
	var ok bool
	err := tx.QueryRowContext(ctx, `SELECT kind='standard' AND home_base_id IS NULL AND state IN ('pending','active') AND NOT frozen
		AND NOT EXISTS (SELECT 1 FROM system_admin WHERE account_id=a.id) FROM account a WHERE id=?`, id[:]).Scan(&ok)
	if err != nil {
		return operation.DomainError(err)
	}
	if !ok {
		return authenticator.ErrConflict
	}
	return nil
}

func AddDuty(ctx context.Context, tx *sql.Tx, account, org uuid.UUID) error {
	id := uuid.New()
	_, err := tx.ExecContext(ctx, "INSERT INTO admin_duty (id,account_id,org_id,started_at) VALUES (?,?,?,UTC_TIMESTAMP(6))", id[:], account[:], org[:])
	return err
}

func AddMember(ctx context.Context, tx *sql.Tx, account, org uuid.UUID) (uuid.UUID, error) {
	id := uuid.New()
	_, err := tx.ExecContext(ctx, "INSERT INTO membership (id,account_id,org_id,started_at) VALUES (?,?,?,UTC_TIMESTAMP(6))", id[:], account[:], org[:])
	return id, err
}

func EffectiveAdmins(ctx context.Context, tx *sql.Tx, org, except uuid.UUID) (int, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM admin_duty d JOIN account a ON a.id=d.account_id WHERE d.org_id=?
		AND d.live_slot=1 AND a.state='active' AND NOT a.frozen AND a.id<>?`, org[:], except[:]).Scan(&n)
	return n, err
}
func EndDuty(ctx context.Context, tx *sql.Tx, org, id uuid.UUID) error {
	var target uuid.UUID
	if err := tx.QueryRowContext(ctx, "SELECT account_id FROM admin_duty WHERE id=? AND org_id=? AND live_slot=1", id[:], org[:]).Scan(&target); err != nil {
		return operation.DomainError(err)
	}
	count, err := EffectiveAdmins(ctx, tx, org, target)
	if err != nil {
		return err
	}
	if count == 0 {
		return authenticator.ErrLastDuty
	}
	_, err = tx.ExecContext(ctx, "UPDATE admin_duty SET ended_at=UTC_TIMESTAMP(6) WHERE id=?", id[:])
	return err
}

func Membership(ctx context.Context, tx *sql.Tx, id uuid.UUID) (account, org uuid.UUID, err error) {
	err = operation.DomainError(tx.QueryRowContext(ctx, "SELECT account_id,org_id FROM membership WHERE id=? AND live_slot=1", id[:]).Scan(&account, &org))
	return
}

func EndMembership(ctx context.Context, tx *sql.Tx, id uuid.UUID) error {
	if _, err := tx.ExecContext(ctx, "UPDATE membership SET ended_at=UTC_TIMESTAMP(6) WHERE id=? AND live_slot=1", id[:]); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE grant_source SET ended_at=UTC_TIMESTAMP(6) WHERE membership_id=? AND ended_at IS NULL", id[:])
	return err
}

func RequireActive(ctx context.Context, tx *sql.Tx, id uuid.UUID) error {
	var state string
	err := tx.QueryRowContext(ctx, "SELECT state FROM organization WHERE id=?", id[:]).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && state != "active") {
		return authenticator.ErrConflict
	}
	return err
}

func Scan(rows *sql.Rows) ([]Organization, error) {
	result := []Organization{}
	for rows.Next() {
		var o Organization
		if err := rows.Scan(&o.ID, &o.Parent, &o.Kind, &o.Name, &o.State, &o.Version); err != nil {
			return nil, err
		}
		result = append(result, o)
	}
	return result, rows.Err()
}

func LockTargetAccounts(ctx context.Context, tx *sql.Tx, id, actor, org uuid.UUID) error {
	var base uuid.UUID
	if err := tx.QueryRowContext(ctx, "SELECT home_base_id FROM account WHERE id=?", id[:]).Scan(&base); err != nil {
		return operation.DomainError(err)
	}
	if org != uuid.Nil {
		_, actingBase, err := Lock(ctx, tx, org, true)
		if err != nil {
			return err
		}
		if actingBase != base {
			return authenticator.ErrForbidden
		}
	} else if base != uuid.Nil {
		if _, _, err := Lock(ctx, tx, base, true); err != nil {
			return err
		}
	}
	if err := account.LockAll(ctx, tx, id, actor); err != nil {
		return err
	}
	var current uuid.UUID
	if err := tx.QueryRowContext(ctx, "SELECT home_base_id FROM account WHERE id=?", id[:]).Scan(&current); err != nil {
		return err
	}
	if current != base {
		return authenticator.ErrConflict
	}
	return nil
}

func CanManageAccount(ctx context.Context, tx *sql.Tx, a session.Actor, target, org uuid.UUID) (uuid.UUID, error) {
	var systemTarget bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM system_admin WHERE account_id=?)", target[:]).Scan(&systemTarget); err != nil {
		return uuid.Nil, err
	}
	if systemTarget || a.ID == target || a.ID == uuid.Nil {
		return uuid.Nil, authenticator.ErrForbidden
	}
	if a.System {
		return uuid.Nil, nil
	}
	duty, err := ActiveDuty(ctx, tx, a.ID, org)
	if err != nil {
		return uuid.Nil, err
	}
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM account target WHERE target.id=? AND `+ManageAccountScope("?")+`)`,
		target[:], org[:], org[:]).Scan(&allowed)
	if err != nil {
		return uuid.Nil, err
	}
	if !allowed {
		return uuid.Nil, authenticator.ErrForbidden
	}
	return duty, nil
}

// ManageAccountScope returns the organization authorization predicate for target.
// actingOrg is a fixed SQL expression. A placeholder requires two bind values.
func ManageAccountScope(actingOrg string) string {
	return `
	NOT EXISTS(SELECT 1 FROM admin_duty d JOIN organization o ON o.id=d.org_id
		WHERE d.account_id=target.id AND d.live_slot=1 AND (o.parent_id IS NULL OR o.parent_id<>` + actingOrg + `))
	AND (EXISTS(SELECT 1 FROM membership m WHERE m.account_id=target.id AND m.org_id=` + actingOrg + ` AND m.live_slot=1)
		OR (NOT EXISTS(SELECT 1 FROM membership m WHERE m.account_id=target.id AND m.live_slot=1)
			AND EXISTS(SELECT 1 FROM admin_duty d WHERE d.account_id=target.id AND d.live_slot=1)))`
}

func NullableDutyOrg(duty, org uuid.UUID) any {
	if duty == uuid.Nil {
		return nil
	}
	return org[:]
}
