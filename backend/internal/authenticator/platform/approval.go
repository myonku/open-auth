package platform

import (
	"context"
	"database/sql"
	"errors"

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

type MembershipRequest struct {
	Kind   string    `json:"kind"`
	Org    uuid.UUID `json:"acting_org_id"`
	Target uuid.UUID `json:"target_org_id"`
	Old    uuid.UUID `json:"old_membership_id"`
	Duty   uuid.UUID `json:"duty_id"`
	Reason string    `json:"reason"`
}

type approval struct {
	id, initiator, subject, base, target, old, duty uuid.UUID
	kind, state, name                               string
	version                                         uint64
	expired, bootstrapMember, accepted              bool
}

func loadApproval(ctx context.Context, tx *sql.Tx, id uuid.UUID, lock bool) (approval, error) {
	var r approval
	r.id = id
	query := `SELECT kind,state,version,initiator_id,subject_id,declared_base_id,target_org_id,old_membership_id,duty_id,
		COALESCE(requested_display_name,''),expires_at<=UTC_TIMESTAMP(6),COALESCE(bootstrap_membership,0),candidate_accepted_at IS NOT NULL FROM approval_request WHERE id=?`
	if lock {
		query += " FOR UPDATE"
	}
	err := tx.QueryRowContext(ctx, query, id[:]).Scan(&r.kind, &r.state, &r.version, &r.initiator, &r.subject, &r.base, &r.target, &r.old,
		&r.duty, &r.name, &r.expired, &r.bootstrapMember, &r.accepted)
	return r, operation.DomainError(err)
}

type approvalStep struct {
	side                     string
	org, actor, duty, acting uuid.UUID
	decision                 string
}

func approvalSteps(ctx context.Context, tx *sql.Tx, id uuid.UUID) ([]approvalStep, error) {
	rows, err := tx.QueryContext(ctx, `SELECT side,org_id,actor_id,actor_duty_id,acting_org_id,COALESCE(decision,'') FROM approval_step WHERE request_id=? ORDER BY side`, id[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var steps []approvalStep
	for rows.Next() {
		var s approvalStep
		if err := rows.Scan(&s.side, &s.org, &s.actor, &s.duty, &s.acting, &s.decision); err != nil {
			return nil, err
		}
		steps = append(steps, s)
	}
	return steps, rows.Err()
}

func (p *Service) RequestMembership(ctx context.Context, a session.Actor, key string, in MembershipRequest) (operation.Result, error) {
	if a.System {
		return operation.Result{}, authenticator.ErrForbidden
	}
	if !operation.ValidReason(in.Reason) {
		return operation.Result{}, engine.ErrInput
	}
	return p.Operations.Run(ctx, a.ID.String(), "request_membership", key, in, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		target, subject, source := in.Target, a.ID, uuid.Nil
		var err error
		switch in.Kind {
		case "join":
			if in.Old != uuid.Nil || target == uuid.Nil {
				return operation.Result{}, engine.ErrInput
			}
		case "leave", "transfer", "assign_child":
			subject, source, err = organization.Membership(ctx, tx, in.Old)
			if err != nil {
				return operation.Result{}, err
			}
			if in.Kind == "assign_child" {
				if in.Org != source || subject == a.ID {
					return operation.Result{}, authenticator.ErrForbidden
				}
			} else if subject != a.ID {
				return operation.Result{}, authenticator.ErrForbidden
			}
			if in.Kind == "leave" {
				target = source
			}
			if target == uuid.Nil || (in.Kind != "leave" && target == source) {
				return operation.Result{}, engine.ErrInput
			}
		case "resign":
			err = tx.QueryRowContext(ctx, "SELECT org_id FROM admin_duty WHERE id=? AND account_id=? AND live_slot=1", in.Duty[:], a.ID[:]).Scan(&target)
			if err != nil {
				return operation.Result{}, operation.DomainError(err)
			}
		default:
			return operation.Result{}, engine.ErrInput
		}
		org, base, err := organization.LockCandidate(ctx, tx, target)
		if err != nil {
			return operation.Result{}, err
		}
		if source != uuid.Nil && source != target {
			chain, err := organization.Hierarchy(ctx, tx, source)
			if err != nil {
				return operation.Result{}, err
			}
			if chain[0].ID != base {
				return operation.Result{}, authenticator.ErrConflict
			}
			if _, _, err := organization.Lock(ctx, tx, source, true); err != nil {
				return operation.Result{}, err
			}
		}
		if err := account.LockAll(ctx, tx, a.ID, subject); err != nil {
			return operation.Result{}, err
		}
		if err := session.RecheckActor(ctx, tx, a); err != nil {
			return operation.Result{}, err
		}
		if err := organization.ActiveCandidate(ctx, tx, subject, base, in.Kind == "join"); err != nil {
			return operation.Result{}, err
		}
		if in.Old != uuid.Nil {
			if _, _, err := organization.Membership(ctx, tx, in.Old); err != nil {
				return operation.Result{}, err
			}
		}
		if in.Kind == "assign_child" {
			if org.Parent != source {
				return operation.Result{}, authenticator.ErrForbidden
			}
			if _, err := organization.ActiveDuty(ctx, tx, a.ID, source); err != nil {
				return operation.Result{}, err
			}
		}
		if in.Kind == "join" || in.Kind == "transfer" || in.Kind == "assign_child" {
			var exists bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM membership WHERE account_id=? AND org_id=? AND live_slot=1)", subject[:], target[:]).Scan(&exists); err != nil {
				return operation.Result{}, err
			}
			if exists {
				return operation.Result{}, authenticator.ErrConflict
			}
		}
		var existing uuid.UUID
		err = tx.QueryRowContext(ctx, `SELECT id FROM approval_request WHERE kind=? AND initiator_id=? AND subject_id=? AND target_org_id=?
			AND old_membership_id<=>? AND duty_id<=>? AND state='pending' AND expires_at>UTC_TIMESTAMP(6) LIMIT 1`,
			in.Kind, a.ID[:], subject[:], target[:], dbx.NullableID(in.Old), dbx.NullableID(in.Duty)).Scan(&existing)
		if err == nil {
			return operation.Result{ID: existing, State: "pending"}, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return operation.Result{}, err
		}
		id := uuid.New()
		_, err = tx.ExecContext(ctx, `INSERT INTO approval_request (id,kind,initiator_id,subject_id,declared_base_id,target_org_id,old_membership_id,duty_id,
			reason,state,created_at,expires_at) VALUES (?,?,?,?,?,?,?,?,?,'pending',UTC_TIMESTAMP(6),TIMESTAMPADD(DAY,7,UTC_TIMESTAMP(6)))`,
			id[:], in.Kind, a.ID[:], subject[:], base[:], target[:], dbx.NullableID(in.Old), dbx.NullableID(in.Duty), in.Reason)
		if err != nil {
			return operation.Result{}, err
		}
		steps := []approvalStep{{side: "target", org: target}}
		switch in.Kind {
		case "transfer", "assign_child":
			steps = append(steps, approvalStep{side: "source", org: source})
		case "leave":
			steps = []approvalStep{{side: "source", org: source}}
		case "resign":
			side := "superior"
			if org.Parent == uuid.Nil {
				side = "system"
			}
			steps = []approvalStep{{side: side, org: org.Parent}}
		}
		for _, s := range steps {
			if _, err := tx.ExecContext(ctx, "INSERT INTO approval_step (request_id,side,org_id) VALUES (?,?,?)", id[:], s.side, dbx.NullableID(s.org)); err != nil {
				return operation.Result{}, err
			}
		}
		if in.Kind == "assign_child" {
			duty, err := organization.ActiveDuty(ctx, tx, a.ID, source)
			if err != nil {
				return operation.Result{}, err
			}
			_, err = tx.ExecContext(ctx, `UPDATE approval_step SET actor_id=?,actor_duty_id=?,acting_org_id=?,decision='approve',reason=?,decided_at=UTC_TIMESTAMP(6)
				WHERE request_id=? AND side='source'`, a.ID[:], duty[:], source[:], in.Reason, id[:])
			if err != nil {
				return operation.Result{}, err
			}
		}
		for _, s := range steps {
			if in.Kind == "assign_child" && s.side == "source" {
				continue
			}
			if err := enqueueNotification(ctx, tx, id, 1, "approval", s.side, ""); err != nil {
				return operation.Result{}, err
			}
		}
		return operation.Result{ID: id, State: "pending"}, operation.Audit(ctx, tx, a.ID, in.Org, subject, uuid.Nil, op, "request_membership", in.Reason)
	})
}

type Decision struct {
	Org      uuid.UUID `json:"acting_org_id"`
	Side     string    `json:"side"`
	Decision string    `json:"decision"`
	Reason   string    `json:"reason"`
	Version  uint64    `json:"expected_version,string"`
}

func (p *Service) Decide(ctx context.Context, a session.Actor, id uuid.UUID, key string, in Decision) (operation.Result, error) {
	if in.Version == 0 || !operation.ValidReason(in.Reason) || (in.Decision != "approve" && in.Decision != "reject" && in.Decision != "withdraw" && in.Decision != "accept") {
		return operation.Result{}, engine.ErrInput
	}
	return p.Operations.Run(ctx, a.ID.String(), "decide_request", key, struct {
		ID    uuid.UUID
		Input Decision
	}{id, in}, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		r, err := loadApproval(ctx, tx, id, false)
		if err != nil {
			return operation.Result{}, err
		}
		if _, _, err := organization.Lock(ctx, tx, r.target, false); err != nil {
			return operation.Result{}, err
		}
		steps, err := approvalSteps(ctx, tx, id)
		if err != nil {
			return operation.Result{}, err
		}
		var selected approvalStep
		ids := []uuid.UUID{a.ID, r.subject, r.initiator}
		for _, s := range steps {
			ids = append(ids, s.actor)
			if s.side == in.Side {
				selected = s
			}
		}
		if err := account.LockAll(ctx, tx, ids...); err != nil {
			return operation.Result{}, err
		}
		if err := session.RecheckActor(ctx, tx, a); err != nil {
			return operation.Result{}, err
		}
		var duty uuid.UUID
		switch in.Decision {
		case "accept":
			if r.kind != "bootstrap" || a.ID != r.subject {
				return operation.Result{}, authenticator.ErrForbidden
			}
		case "withdraw":
			if a.ID != r.initiator {
				return operation.Result{}, authenticator.ErrForbidden
			}
		default:
			if selected.side == "" || a.ID == r.subject || (a.ID == r.initiator && r.kind != "bootstrap" && r.kind != "assign_child") {
				return operation.Result{}, authenticator.ErrForbidden
			}
			if !a.System {
				if selected.org != in.Org || selected.side == "system" {
					return operation.Result{}, authenticator.ErrForbidden
				}
				duty, err = organization.ActiveDuty(ctx, tx, a.ID, in.Org)
				if err != nil {
					return operation.Result{}, err
				}
			} else if in.Org != uuid.Nil && in.Org != selected.org {
				return operation.Result{}, authenticator.ErrForbidden
			}
		}
		r, err = loadApproval(ctx, tx, id, true)
		if err != nil {
			return operation.Result{}, err
		}
		if r.version != in.Version || r.state != "pending" {
			return operation.Result{}, authenticator.ErrConflict
		}
		result := operation.Result{ID: id, State: "pending"}
		terminal := ""
		switch {
		case r.expired:
			terminal = "expired"
		case in.Decision == "withdraw":
			terminal = "withdrawn"
		case in.Decision == "accept":
			if r.accepted {
				return operation.Result{}, authenticator.ErrConflict
			}
			if err := organization.ActiveCandidate(ctx, tx, a.ID, r.base, true); err != nil {
				return operation.Result{}, err
			}
			_, err = tx.ExecContext(ctx, "UPDATE approval_request SET candidate_accepted_at=UTC_TIMESTAMP(6),version=version+1 WHERE id=?", id[:])
			if err != nil {
				return operation.Result{}, err
			}
			if err := enqueueNotification(ctx, tx, r.id, r.version+1, "approval", "system", ""); err != nil {
				return operation.Result{}, err
			}
		default:
			if selected.decision != "" {
				return operation.Result{}, authenticator.ErrConflict
			}
			if r.kind == "bootstrap" && in.Decision == "approve" && !r.accepted {
				return operation.Result{}, authenticator.ErrConflict
			}
			_, err = tx.ExecContext(ctx, `UPDATE approval_step SET actor_id=?,actor_duty_id=?,acting_org_id=?,decision=?,reason=?,decided_at=UTC_TIMESTAMP(6)
				WHERE request_id=? AND side=?`, a.ID[:], dbx.NullableID(duty), organization.NullableDutyOrg(duty, in.Org), in.Decision, in.Reason, id[:], in.Side)
			if err != nil {
				return operation.Result{}, err
			}
			if in.Decision == "reject" {
				terminal = "rejected"
			} else {
				finished := true
				for _, s := range steps {
					if s.side == in.Side {
						continue
					}
					if s.decision != "approve" {
						finished = false
						break
					}
					if err := validateApprovalActor(ctx, tx, s); err != nil {
						if errors.Is(err, authenticator.ErrForbidden) {
							terminal = "invalid"
							break
						}
						return operation.Result{}, err
					}
				}
				if finished && terminal == "" {
					result, err = p.applyApproval(ctx, tx, a, r, op)
					if err != nil {
						return operation.Result{}, err
					}
					terminal = result.State
				} else if terminal == "" {
					_, err = tx.ExecContext(ctx, "UPDATE approval_request SET version=version+1 WHERE id=?", id[:])
					if err != nil {
						return operation.Result{}, err
					}
				}
			}
		}
		if terminal != "" {
			result.State = terminal
			if _, err := tx.ExecContext(ctx, `UPDATE approval_request SET state=?,resolved_at=UTC_TIMESTAMP(6),resolution_code=?,version=version+1 WHERE id=?`,
				terminal, terminal, id[:]); err != nil {
				return operation.Result{}, err
			}
			if terminal != "approved" && r.kind == "register" {
				if _, err := tx.ExecContext(ctx, "DELETE FROM email_claim WHERE kind='registration' AND request_id=?", r.id[:]); err != nil {
					return operation.Result{}, err
				}
			}
		}
		if r.kind != "register" && (in.Decision != "accept" || terminal != "") {
			side := ""
			if in.Decision == "approve" || in.Decision == "reject" {
				side = in.Side
			}
			if err := enqueueNotification(ctx, tx, r.id, r.version+1, "result", side, result.State); err != nil {
				return operation.Result{}, err
			}
		}
		return result, operation.Audit(ctx, tx, a.ID, in.Org, r.subject, uuid.Nil, op, "decide_request", in.Reason)
	})
}

func validateApprovalActor(ctx context.Context, tx *sql.Tx, s approvalStep) error {
	if s.duty != uuid.Nil {
		current, err := organization.ActiveDuty(ctx, tx, s.actor, s.acting)
		if err != nil {
			return err
		}
		if current != s.duty {
			return authenticator.ErrForbidden
		}
		return nil
	}
	var valid bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM system_admin sa JOIN account a ON a.id=sa.account_id
		WHERE a.id=? AND a.state='active' AND NOT a.frozen)`, s.actor[:]).Scan(&valid)
	if err == nil && !valid {
		return authenticator.ErrForbidden
	}
	return err
}

func (p *Service) applyApproval(ctx context.Context, tx *sql.Tx, a session.Actor, r approval, op uuid.UUID) (operation.Result, error) {
	result := operation.Result{ID: r.id, State: "approved"}
	invalid := operation.Result{ID: r.id, State: "invalid"}
	target, err := organization.Read(ctx, tx, r.target, false)
	if err != nil {
		return operation.Result{}, err
	}
	if r.kind == "bootstrap" {
		if target.State != "draft" {
			return invalid, nil
		}
		err := organization.ActiveCandidate(ctx, tx, r.subject, r.base, true)
		if errors.Is(err, authenticator.ErrConflict) {
			return invalid, nil
		}
		if err != nil {
			return operation.Result{}, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE account SET home_base_id=? WHERE id=?", r.base[:], r.subject[:]); err != nil {
			return operation.Result{}, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE organization SET state='active',version=version+1 WHERE id=?", r.base[:]); err != nil {
			return operation.Result{}, err
		}
		if err := organization.AddDuty(ctx, tx, r.subject, r.base); err != nil {
			return operation.Result{}, err
		}
		if r.bootstrapMember {
			if _, err := organization.AddMember(ctx, tx, r.subject, r.base); err != nil {
				return operation.Result{}, err
			}
		}
		return result, directory.Publish(ctx, tx, op, r.base, directory.AffectedPerson{ID: r.subject})
	}
	if target.State != "active" {
		return invalid, nil
	}
	if r.kind == "register" {
		var email string
		err := tx.QueryRowContext(ctx, "SELECT display_email FROM email_claim WHERE kind='registration' AND request_id=? AND expires_at>UTC_TIMESTAMP(6) FOR UPDATE", r.id[:]).Scan(&email)
		if errors.Is(err, sql.ErrNoRows) {
			return invalid, nil
		}
		if err != nil {
			return operation.Result{}, err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM email_claim WHERE kind='registration' AND request_id=?", r.id[:]); err != nil {
			return operation.Result{}, err
		}
		account, err := p.createAccount(ctx, tx, r.base, NewAccount{Org: r.target, DisplayName: r.name, Email: email})
		if err != nil {
			return operation.Result{}, err
		}
		if _, err := p.Credentials.CreateAction(ctx, tx, session.Actor{}, account.ID, uuid.Nil, uuid.Nil, op, "activate", "email", "", ""); err != nil {
			return operation.Result{}, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE approval_request SET subject_id=? WHERE id=?", account.ID[:], r.id[:]); err != nil {
			return operation.Result{}, err
		}
		result.Login = account.Login
		return result, directory.Publish(ctx, tx, op, uuid.Nil, directory.AffectedPerson{ID: account.ID})
	}
	if err := organization.ActiveCandidate(ctx, tx, r.subject, r.base, r.kind == "join"); err != nil {
		if errors.Is(err, authenticator.ErrConflict) {
			return invalid, nil
		}
		return operation.Result{}, err
	}
	var former uuid.UUID
	if r.old != uuid.Nil {
		subject, sourceOrg, err := organization.Membership(ctx, tx, r.old)
		if err == nil {
			err = organization.RequireActive(ctx, tx, sourceOrg)
		}
		if errors.Is(err, authenticator.ErrMissing) || errors.Is(err, authenticator.ErrConflict) || (err == nil && subject != r.subject) {
			return invalid, nil
		}
		if err != nil {
			return operation.Result{}, err
		}
		former = sourceOrg
	}
	if r.kind != "leave" && r.kind != "resign" {
		var existing bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM membership WHERE account_id=? AND org_id=? AND live_slot=1)", r.subject[:], r.target[:]).Scan(&existing); err != nil {
			return operation.Result{}, err
		}
		if existing {
			return invalid, nil
		}
	}
	apps, err := entitlement.LockBaseRegistrations(ctx, tx, r.base)
	if err != nil {
		return operation.Result{}, err
	}
	before, err := entitlement.ForAccount(ctx, tx, r.subject, r.base, apps)
	if err != nil {
		return operation.Result{}, err
	}
	switch r.kind {
	case "resign":
		former = r.target
		if err := organization.EndDuty(ctx, tx, r.target, r.duty); err != nil {
			return operation.Result{}, err
		}
	case "transfer", "assign_child", "leave":
		if err := organization.EndMembership(ctx, tx, r.old); err != nil {
			return operation.Result{}, err
		}
	}
	if r.kind != "leave" && r.kind != "resign" {
		if _, err := tx.ExecContext(ctx, "UPDATE account SET home_base_id=? WHERE id=? AND home_base_id IS NULL", r.base[:], r.subject[:]); err != nil {
			return operation.Result{}, err
		}
		if _, err := organization.AddMember(ctx, tx, r.subject, r.target); err != nil {
			return operation.Result{}, err
		}
	}
	if err := entitlement.PublishAccountChanges(ctx, tx, before, op, r.subject, r.base, apps); err != nil {
		return result, err
	}
	return result, directory.Publish(ctx, tx, op, uuid.Nil, directory.AffectedPerson{ID: r.subject, FormerOrganization: former, FormerDuty: r.kind == "resign"})
}
