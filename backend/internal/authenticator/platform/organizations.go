package platform

import (
	"context"
	"database/sql"
	"strings"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/account"
	"open-auth/internal/authenticator/directory"
	"open-auth/internal/authenticator/entitlement"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/organization"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type NewOrganization struct {
	Parent            uuid.UUID `json:"parent_id"`
	Candidate         uuid.UUID `json:"candidate_id"`
	Name              string    `json:"name"`
	Kind              string    `json:"kind"`
	InitialMembership bool      `json:"initial_membership"`
	Reason            string    `json:"reason"`
}

func (p *Service) CreateOrganization(ctx context.Context, a session.Actor, key string, in NewOrganization) (operation.Result, error) {
	audit := dbx.RequestAudit(ctx)
	audit.ScopeOrg, audit.Subject = in.Parent, in.Candidate
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > 160 || in.Candidate == uuid.Nil || in.Candidate == a.ID || (a.System && !operation.ValidReason(in.Reason)) {
		return operation.Result{}, engine.ErrInput
	}
	return p.Operations.Run(ctx, a.ID.String(), "create_organization", key, in, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		var base uuid.UUID
		id := uuid.New()
		if in.Kind == "base" {
			if !a.System || in.Parent != uuid.Nil {
				return operation.Result{}, authenticator.ErrForbidden
			}
			base = id
		} else {
			if in.InitialMembership {
				return operation.Result{}, engine.ErrInput
			}
			parent, b, err := organization.LockCandidate(ctx, tx, in.Parent)
			if err != nil {
				return operation.Result{}, err
			}
			base = b
			legal := parent.Kind == "base" && in.Kind == "department" ||
				parent.Kind == "department" && (in.Kind == "subdepartment" || in.Kind == "group") ||
				parent.Kind == "subdepartment" && in.Kind == "group"
			if !legal {
				return operation.Result{}, authenticator.ErrConflict
			}
		}
		if err := account.LockAll(ctx, tx, a.ID, in.Candidate); err != nil {
			return operation.Result{}, err
		}
		if err := session.RecheckActor(ctx, tx, a); err != nil {
			return operation.Result{}, err
		}
		if _, err := organization.RequireDuty(ctx, tx, a, in.Parent); err != nil {
			return operation.Result{}, err
		}
		if in.Kind == "base" {
			if err := organization.BootstrapCandidate(ctx, tx, in.Candidate); err != nil {
				return operation.Result{}, err
			}
		} else if err := organization.ActiveCandidate(ctx, tx, in.Candidate, base, false); err != nil {
			return operation.Result{}, err
		}
		state := "active"
		if in.Kind == "base" {
			state = "draft"
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO organization (id,parent_id,kind,name,state) VALUES (?,?,?,?,?)",
			id[:], dbx.NullableID(in.Parent), in.Kind, in.Name, state); err != nil {
			return operation.Result{}, err
		}
		if state == "draft" {
			req := uuid.New()
			if _, err := tx.ExecContext(ctx, `INSERT INTO approval_request (id,kind,initiator_id,subject_id,declared_base_id,target_org_id,bootstrap_membership,reason,state,created_at,expires_at)
				VALUES (?,'bootstrap',?,?,?,?,?,?,'pending',UTC_TIMESTAMP(6),TIMESTAMPADD(DAY,7,UTC_TIMESTAMP(6)))`,
				req[:], a.ID[:], in.Candidate[:], id[:], id[:], in.InitialMembership, in.Reason); err != nil {
				return operation.Result{}, err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO approval_step (request_id,side,org_id) VALUES (?,'system',?)", req[:], id[:]); err != nil {
				return operation.Result{}, err
			}
			if err := enqueueNotification(ctx, tx, req, 1, "invitation", "", ""); err != nil {
				return operation.Result{}, err
			}
			if err := operation.Audit(ctx, tx, a.ID, id, in.Candidate, uuid.Nil, op, "invite_base", in.Reason); err != nil {
				return operation.Result{}, err
			}
			return operation.Result{ID: req, State: "pending"}, directory.Publish(ctx, tx, op, id)
		}
		if err := organization.AddDuty(ctx, tx, in.Candidate, id); err != nil {
			return operation.Result{}, err
		}
		if err := operation.Audit(ctx, tx, a.ID, id, in.Candidate, uuid.Nil, op, "create_organization", in.Reason); err != nil {
			return operation.Result{}, err
		}
		return operation.Result{ID: id, State: state}, directory.Publish(ctx, tx, op, id, directory.AffectedPerson{ID: in.Candidate})
	})
}

type DirectMembership struct {
	Org     uuid.UUID `json:"acting_org_id"`
	Account uuid.UUID `json:"account_id"`
	End     uuid.UUID `json:"membership_id"`
	Reason  string    `json:"reason"`
}

func (p *Service) ChangeMembership(ctx context.Context, a session.Actor, key string, in DirectMembership) (operation.Result, error) {
	audit := dbx.RequestAudit(ctx)
	audit.ActingOrg, audit.ScopeOrg, audit.Subject = in.Org, in.Org, in.Account
	if !operation.ValidReason(in.Reason) || in.Account == a.ID || in.Account == uuid.Nil || in.Org == uuid.Nil {
		return operation.Result{}, engine.ErrInput
	}
	return p.Operations.Run(ctx, a.ID.String(), "change_membership", key, in, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		org, base, err := organization.Lock(ctx, tx, in.Org, true)
		if err != nil {
			return operation.Result{}, err
		}
		if err := account.LockAll(ctx, tx, a.ID, in.Account); err != nil {
			return operation.Result{}, err
		}
		if err := session.RecheckActor(ctx, tx, a); err != nil {
			return operation.Result{}, err
		}
		if _, err := organization.RequireDuty(ctx, tx, a, org.ID); err != nil {
			return operation.Result{}, err
		}
		if err := organization.ActiveCandidate(ctx, tx, in.Account, base, in.End == uuid.Nil); err != nil {
			return operation.Result{}, err
		}
		apps, err := entitlement.LockBaseRegistrations(ctx, tx, base)
		if err != nil {
			return operation.Result{}, err
		}
		before, err := entitlement.ForAccount(ctx, tx, in.Account, base, apps)
		if err != nil {
			return operation.Result{}, err
		}
		id := in.End
		affected := directory.AffectedPerson{ID: in.Account}
		if id != uuid.Nil {
			account, target, err := organization.Membership(ctx, tx, id)
			if err != nil {
				return operation.Result{}, err
			}
			if account != in.Account || target != org.ID {
				return operation.Result{}, authenticator.ErrForbidden
			}
			if err := organization.EndMembership(ctx, tx, id); err != nil {
				return operation.Result{}, err
			}
			affected.FormerOrganization = org.ID
		} else {
			if _, err := tx.ExecContext(ctx, "UPDATE account SET home_base_id=? WHERE id=? AND home_base_id IS NULL", base[:], in.Account[:]); err != nil {
				return operation.Result{}, err
			}
			id, err = organization.AddMember(ctx, tx, in.Account, org.ID)
			if err != nil {
				return operation.Result{}, err
			}
		}
		if err := entitlement.PublishAccountChanges(ctx, tx, before, op, in.Account, base, apps); err != nil {
			return operation.Result{}, err
		}
		if err := operation.Audit(ctx, tx, a.ID, org.ID, in.Account, uuid.Nil, op, "change_membership", in.Reason); err != nil {
			return operation.Result{}, err
		}
		return operation.Result{ID: id, State: "completed"}, directory.Publish(ctx, tx, op, uuid.Nil, affected)
	})
}

type OrganizationChange struct {
	Org     uuid.UUID `json:"acting_org_id"`
	Name    string    `json:"name"`
	Archive bool      `json:"archive"`
	Version uint64    `json:"expected_version,string"`
	Reason  string    `json:"reason"`
}

func (p *Service) ChangeOrganization(ctx context.Context, a session.Actor, id uuid.UUID, key string, in OrganizationChange) (operation.Result, error) {
	audit := dbx.RequestAudit(ctx)
	audit.ActingOrg, audit.ScopeOrg = in.Org, id
	in.Name = strings.TrimSpace(in.Name)
	if in.Version == 0 || !operation.ValidReason(in.Reason) || (!in.Archive && (in.Name == "" || len([]rune(in.Name)) > 160)) {
		return operation.Result{}, engine.ErrInput
	}
	return p.Operations.Run(ctx, a.ID.String(), "change_organization", key, struct {
		ID    uuid.UUID
		Input OrganizationChange
	}{id, in}, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		org, base, err := organization.Lock(ctx, tx, id, true)
		if err != nil {
			return operation.Result{}, err
		}
		var affected []directory.AffectedPerson
		locked := []uuid.UUID{a.ID}
		if in.Archive {
			rows, err := tx.QueryContext(ctx, `SELECT account_id FROM admin_duty WHERE org_id=? AND live_slot=1`, id[:])
			if err != nil {
				return operation.Result{}, err
			}
			for rows.Next() {
				var holder uuid.UUID
				if err := rows.Scan(&holder); err != nil {
					rows.Close()
					return operation.Result{}, err
				}
				locked = append(locked, holder)
				affected = append(affected, directory.AffectedPerson{ID: holder, FormerOrganization: id, FormerDuty: true})
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return operation.Result{}, err
			}
		}
		if err := account.LockAll(ctx, tx, locked...); err != nil {
			return operation.Result{}, err
		}
		if err := session.RecheckActor(ctx, tx, a); err != nil {
			return operation.Result{}, err
		}
		if !a.System && in.Org != org.Parent && (in.Archive || in.Org != org.ID) {
			return operation.Result{}, authenticator.ErrForbidden
		}
		if _, err := organization.RequireDuty(ctx, tx, a, in.Org); err != nil {
			return operation.Result{}, err
		}
		if org.Version != in.Version {
			return operation.Result{}, authenticator.ErrConflict
		}
		newState := "active"
		if in.Archive {
			var blocked bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM organization WHERE parent_id=? AND state<>'archived')
				OR EXISTS(SELECT 1 FROM membership WHERE org_id=? AND live_slot=1)
				OR EXISTS(SELECT 1 FROM approval_request r LEFT JOIN approval_step s ON s.request_id=r.id
					WHERE r.state='pending' AND r.expires_at>UTC_TIMESTAMP(6) AND (r.target_org_id=? OR s.org_id=?))
				OR EXISTS(SELECT 1 FROM app_registration WHERE base_id=? AND state<>'closed')`, id[:], id[:], id[:], id[:], id[:]).Scan(&blocked); err != nil {
				return operation.Result{}, err
			}
			if blocked {
				return operation.Result{}, authenticator.ErrConflict
			}
			apps, err := entitlement.LockBaseRegistrations(ctx, tx, base)
			if err != nil {
				return operation.Result{}, err
			}
			before := map[uuid.UUID]map[uuid.UUID]bool{}
			for _, app := range apps {
				before[app], err = entitlement.Snapshot(ctx, tx, app, base)
				if err != nil {
					return operation.Result{}, err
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
					return operation.Result{}, err
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE organization SET state='archived',version=version+1 WHERE id=?", id[:]); err != nil {
				return operation.Result{}, err
			}
			for _, app := range apps {
				if err := entitlement.PublishChanges(ctx, tx, before[app], op, app, base, false); err != nil {
					return operation.Result{}, err
				}
			}
			newState = "archived"
		} else if _, err := tx.ExecContext(ctx, "UPDATE organization SET name=?,version=version+1 WHERE id=?", in.Name, id[:]); err != nil {
			return operation.Result{}, err
		}
		if err := operation.Audit(ctx, tx, a.ID, in.Org, uuid.Nil, uuid.Nil, op, "change_organization", in.Reason); err != nil {
			return operation.Result{}, err
		}
		return operation.Result{ID: id, State: newState}, directory.Publish(ctx, tx, op, id, affected...)
	})
}

type DutyChange struct {
	Org     uuid.UUID `json:"acting_org_id"`
	Target  uuid.UUID `json:"organization_id"`
	Account uuid.UUID `json:"candidate_id"`
	Remove  uuid.UUID `json:"remove_duty_id"`
	Reason  string    `json:"reason"`
}

func (p *Service) ChangeDuty(ctx context.Context, a session.Actor, key string, in DutyChange) (operation.Result, error) {
	audit := dbx.RequestAudit(ctx)
	audit.ActingOrg, audit.ScopeOrg, audit.Subject = in.Org, in.Target, in.Account
	if !operation.ValidReason(in.Reason) || (in.Account == uuid.Nil && in.Remove == uuid.Nil) || in.Account == a.ID {
		return operation.Result{}, engine.ErrInput
	}
	return p.Operations.Run(ctx, a.ID.String(), "change_duty", key, in, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		org, base, err := organization.Lock(ctx, tx, in.Target, true)
		if err != nil {
			return operation.Result{}, err
		}
		if !a.System && ((in.Remove != uuid.Nil && in.Org != org.Parent) || (in.Remove == uuid.Nil && in.Org != org.ID && in.Org != org.Parent)) {
			return operation.Result{}, authenticator.ErrForbidden
		}
		var outgoing uuid.UUID
		if in.Remove != uuid.Nil {
			err := tx.QueryRowContext(ctx, "SELECT account_id FROM admin_duty WHERE id=? AND org_id=? AND live_slot=1", in.Remove[:], org.ID[:]).Scan(&outgoing)
			if err != nil {
				return operation.Result{}, operation.DomainError(err)
			}
			if outgoing == in.Account || outgoing == a.ID {
				return operation.Result{}, authenticator.ErrForbidden
			}
		}
		if err := account.LockAll(ctx, tx, a.ID, in.Account, outgoing); err != nil {
			return operation.Result{}, err
		}
		if err := session.RecheckActor(ctx, tx, a); err != nil {
			return operation.Result{}, err
		}
		if _, err := organization.RequireDuty(ctx, tx, a, in.Org); err != nil {
			return operation.Result{}, err
		}
		if in.Account != uuid.Nil {
			if err := organization.ActiveCandidate(ctx, tx, in.Account, base, false); err != nil {
				return operation.Result{}, err
			}
		}
		apps, err := entitlement.LockBaseRegistrations(ctx, tx, base)
		if err != nil {
			return operation.Result{}, err
		}
		oldEligibility, err := entitlement.ForAccount(ctx, tx, outgoing, base, apps)
		if err != nil {
			return operation.Result{}, err
		}
		newEligibility, err := entitlement.ForAccount(ctx, tx, in.Account, base, apps)
		if err != nil {
			return operation.Result{}, err
		}
		if in.Account != uuid.Nil {
			if err := organization.AddDuty(ctx, tx, in.Account, org.ID); err != nil {
				return operation.Result{}, err
			}
		}
		if in.Remove != uuid.Nil {
			if err := organization.EndDuty(ctx, tx, org.ID, in.Remove); err != nil {
				return operation.Result{}, err
			}
		}
		if in.Account != uuid.Nil {
			if _, err := tx.ExecContext(ctx, `UPDATE organization_custody c JOIN admin_duty d ON d.org_id=c.org_id AND d.account_id=? AND d.live_slot=1
				SET c.ended_at=UTC_TIMESTAMP(6),c.successor_duty_id=d.id WHERE c.org_id=? AND c.live_slot=1`, in.Account[:], org.ID[:]); err != nil {
				return operation.Result{}, err
			}
		}
		if err := entitlement.PublishAccountChanges(ctx, tx, oldEligibility, op, outgoing, base, apps); err != nil {
			return operation.Result{}, err
		}
		if err := entitlement.PublishAccountChanges(ctx, tx, newEligibility, op, in.Account, base, apps); err != nil {
			return operation.Result{}, err
		}
		if err := operation.Audit(ctx, tx, a.ID, in.Org, in.Account, uuid.Nil, op, "change_duty", in.Reason); err != nil {
			return operation.Result{}, err
		}
		return operation.Result{ID: org.ID, State: "completed"}, directory.Publish(ctx, tx, op, uuid.Nil,
			directory.AffectedPerson{ID: in.Account}, directory.AffectedPerson{ID: outgoing, FormerOrganization: org.ID, FormerDuty: true})
	})
}
