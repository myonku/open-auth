package authenticator

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/google/uuid"

	"open-auth/internal/engine"
)

type DirectMembership struct {
	Org     uuid.UUID `json:"acting_org_id"`
	Account uuid.UUID `json:"account_id"`
	End     uuid.UUID `json:"membership_id"`
	Reason  string    `json:"reason"`
}

func (p *Platform) ChangeMembership(ctx context.Context, a Actor, key string, in DirectMembership) (Result, error) {
	if !reasonOK(in.Reason) || in.Account == a.ID || in.Account == uuid.Nil || in.Org == uuid.Nil {
		return Result{}, engine.ErrInput
	}
	return p.operation(ctx, a.ID.String(), "change_membership", key, in, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (Result, error) {
		org, base, err := lockOrganization(ctx, tx, in.Org, true)
		if err != nil {
			return Result{}, err
		}
		if err := lockAccounts(ctx, tx, a.ID, in.Account); err != nil {
			return Result{}, err
		}
		if err := recheckActor(ctx, tx, a); err != nil {
			return Result{}, err
		}
		if _, err := requireDuty(ctx, tx, a, org.ID); err != nil {
			return Result{}, err
		}
		if err := activeCandidate(ctx, tx, in.Account, base, in.End == uuid.Nil); err != nil {
			return Result{}, err
		}
		apps, err := lockBaseApplications(ctx, tx, base)
		if err != nil {
			return Result{}, err
		}
		before, err := accountEligibility(ctx, tx, in.Account, base, apps)
		if err != nil {
			return Result{}, err
		}
		id := in.End
		if id != uuid.Nil {
			account, target, err := membership(ctx, tx, id)
			if err != nil {
				return Result{}, err
			}
			if account != in.Account || target != org.ID {
				return Result{}, ErrForbidden
			}
			if err := endMembership(ctx, tx, id); err != nil {
				return Result{}, err
			}
		} else {
			if _, err := tx.ExecContext(ctx, "UPDATE account SET home_base_id=? WHERE id=? AND home_base_id IS NULL", base[:], in.Account[:]); err != nil {
				return Result{}, err
			}
			id, err = addMember(ctx, tx, in.Account, org.ID)
			if err != nil {
				return Result{}, err
			}
		}
		if err := publishAccount(ctx, tx, before, op, in.Account, base, apps); err != nil {
			return Result{}, err
		}
		return Result{ID: id, State: "completed"}, writeAudit(ctx, tx, a, org.ID, in.Account, uuid.Nil, op, "change_membership", in.Reason)
	})
}

type OrganizationChange struct {
	Org     uuid.UUID `json:"acting_org_id"`
	Name    string    `json:"name"`
	Archive bool      `json:"archive"`
	Version uint64    `json:"expected_version,string"`
	Reason  string    `json:"reason"`
}

func (p *Platform) ChangeOrganization(ctx context.Context, a Actor, id uuid.UUID, key string, in OrganizationChange) (Result, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Version == 0 || !reasonOK(in.Reason) || (!in.Archive && (in.Name == "" || len([]rune(in.Name)) > 160)) {
		return Result{}, engine.ErrInput
	}
	return p.operation(ctx, a.ID.String(), "change_organization", key, struct {
		ID    uuid.UUID
		Input OrganizationChange
	}{id, in}, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (Result, error) {
		org, base, err := lockOrganization(ctx, tx, id, true)
		if err != nil {
			return Result{}, err
		}
		if err := lockActor(ctx, tx, a); err != nil {
			return Result{}, err
		}
		if !a.System && in.Org != org.Parent && (in.Archive || in.Org != org.ID) {
			return Result{}, ErrForbidden
		}
		if _, err := requireDuty(ctx, tx, a, in.Org); err != nil {
			return Result{}, err
		}
		if org.Version != in.Version {
			return Result{}, ErrConflict
		}
		newState := "active"
		if in.Archive {
			var blocked bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM organization WHERE parent_id=? AND state<>'archived')
				OR EXISTS(SELECT 1 FROM membership WHERE org_id=? AND live_slot=1)
				OR EXISTS(SELECT 1 FROM approval_request r LEFT JOIN approval_step s ON s.request_id=r.id
					WHERE r.state='pending' AND r.expires_at>UTC_TIMESTAMP(6) AND (r.target_org_id=? OR s.org_id=?))
				OR EXISTS(SELECT 1 FROM app_registration WHERE base_id=? AND state<>'closed')`, id[:], id[:], id[:], id[:], id[:]).Scan(&blocked); err != nil {
				return Result{}, err
			}
			if blocked {
				return Result{}, ErrConflict
			}
			apps, err := lockBaseApplications(ctx, tx, base)
			if err != nil {
				return Result{}, err
			}
			before := map[uuid.UUID]map[uuid.UUID]bool{}
			for _, app := range apps {
				before[app], err = snapshotEligibility(ctx, tx, app, base)
				if err != nil {
					return Result{}, err
				}
			}
			for _, query := range []string{
				"UPDATE admin_duty SET ended_at=UTC_TIMESTAMP(6) WHERE org_id=? AND live_slot=1",
				"UPDATE organization_custody SET ended_at=UTC_TIMESTAMP(6) WHERE org_id=? AND live_slot=1",
				`WITH RECURSIVE branch AS (SELECT id FROM grant_source WHERE (holder_org_id=? OR issuer_org_id=?) AND ended_at IS NULL
					UNION DISTINCT SELECT e.child_id FROM branch b JOIN grant_edge e ON e.upstream_id=b.id)
					UPDATE grant_source s JOIN branch b ON b.id=s.id SET s.ended_at=UTC_TIMESTAMP(6) WHERE s.ended_at IS NULL`,
			} {
				args := []any{id[:]}
				if strings.Contains(query, "issuer_org_id") {
					args = append(args, id[:])
				}
				if _, err := tx.ExecContext(ctx, query, args...); err != nil {
					return Result{}, err
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE organization SET state='archived',version=version+1 WHERE id=?", id[:]); err != nil {
				return Result{}, err
			}
			for _, app := range apps {
				if err := publishEligibility(ctx, tx, before[app], op, app, base, false); err != nil {
					return Result{}, err
				}
			}
			newState = "archived"
		} else if _, err := tx.ExecContext(ctx, "UPDATE organization SET name=?,version=version+1 WHERE id=?", in.Name, id[:]); err != nil {
			return Result{}, err
		}
		return Result{ID: id, State: newState}, writeAudit(ctx, tx, a, in.Org, uuid.Nil, uuid.Nil, op, "change_organization", in.Reason)
	})
}

func ensureActiveOrganization(ctx context.Context, tx *sql.Tx, id uuid.UUID) error {
	var state string
	err := tx.QueryRowContext(ctx, "SELECT state FROM organization WHERE id=?", id[:]).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && state != "active") {
		return ErrConflict
	}
	return err
}
