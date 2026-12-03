package platform

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/organization"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
)

type OrganizationDetail struct {
	organization.Organization
	Path      []organization.Organization `json:"path"`
	InCustody bool                        `json:"in_custody"`
	Bootstrap *BootstrapProgress          `json:"bootstrap,omitempty"`
}

type BootstrapProgress struct {
	ID         uuid.UUID  `json:"id"`
	State      string     `json:"state"`
	AcceptedAt *time.Time `json:"candidate_accepted_at,omitempty"`
}

func (p *Service) OrganizationDetail(ctx context.Context, a session.Actor, acting, target uuid.UUID) (OrganizationDetail, error) {
	var out OrganizationDetail
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	path, err := consoleOrganization(ctx, tx, a, acting, target)
	if err != nil {
		return out, err
	}
	out.Organization, out.Path = path[len(path)-1], path
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM organization_custody WHERE org_id=? AND live_slot=1)", target[:]).Scan(&out.InCustody); err != nil {
		return out, err
	}
	if a.System && out.Kind == "base" {
		var bootstrap BootstrapProgress
		err := tx.QueryRowContext(ctx, `SELECT id,IF(state='pending' AND expires_at<=UTC_TIMESTAMP(6),'expired',state),candidate_accepted_at
			FROM approval_request WHERE target_org_id=? AND kind='bootstrap' ORDER BY created_at DESC,id DESC LIMIT 1`, target[:]).
			Scan(&bootstrap.ID, &bootstrap.State, &bootstrap.AcceptedAt)
		if err == nil {
			out.Bootstrap = &bootstrap
		} else if !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
	}
	return out, tx.Commit()
}

func consoleOrganization(ctx context.Context, tx *sql.Tx, a session.Actor, acting, target uuid.UUID) ([]organization.Organization, error) {
	if err := session.LockActor(ctx, tx, a); err != nil {
		return nil, err
	}
	if _, err := organization.RequireDuty(ctx, tx, a, acting); err != nil {
		return nil, err
	}
	path, err := organization.Hierarchy(ctx, tx, target)
	if err != nil {
		return nil, err
	}
	org := path[len(path)-1]
	if !a.System && ((org.ID != acting && org.Parent != acting) || org.State != "active") {
		return nil, authenticator.ErrForbidden
	}
	return path, nil
}

type DutySummary struct {
	ID      uuid.UUID `json:"id"`
	Display string    `json:"display_name"`
}

func (p *Service) DutySummary(ctx context.Context, a session.Actor, acting, target uuid.UUID) ([]DutySummary, error) {
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := consoleOrganization(ctx, tx, a, acting, target); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT d.id,a.display_name FROM admin_duty d JOIN account a ON a.id=d.account_id
		WHERE d.org_id=? AND d.live_slot=1 AND a.id<>? ORDER BY a.display_name,d.id`, target[:], a.ID[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DutySummary{}
	for rows.Next() {
		var duty DutySummary
		if err := rows.Scan(&duty.ID, &duty.Display); err != nil {
			return nil, err
		}
		out = append(out, duty)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return out, tx.Commit()
}

type MemberDetail struct {
	Member
	Base              uuid.UUID `json:"base_id"`
	CanManage         bool      `json:"can_manage"`
	ActivationChannel string    `json:"activation_channel,omitempty"`
}

func (p *Service) MemberDetail(ctx context.Context, a session.Actor, org, id uuid.UUID) (MemberDetail, error) {
	var out MemberDetail
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err := checkAuditScope(ctx, tx, a, org); err != nil {
		return out, err
	}
	members, err := members(ctx, tx, a, org, uuid.Nil, MemberFilter{}, id, false)
	if err != nil {
		return out, err
	}
	if len(members) == 0 {
		return out, authenticator.ErrMissing
	}
	out.Member = members[0]
	if err := tx.QueryRowContext(ctx, `SELECT home_base_id,IF(state<>'pending','',IF(EXISTS(
		SELECT 1 FROM email_claim e WHERE e.account_id=account.id AND e.kind='reservation' AND e.expires_at>UTC_TIMESTAMP(6)
	),'email','in_person')) FROM account WHERE id=?`, id[:]).Scan(&out.Base, &out.ActivationChannel); err != nil {
		return out, err
	}
	_, err = organization.CanManageAccount(ctx, tx, a, id, org)
	switch {
	case err == nil:
		out.CanManage = true
	case errors.Is(err, authenticator.ErrForbidden):
	default:
		return out, err
	}
	if err := dbx.AuditRead(ctx, tx, a.ID, org, id, uuid.Nil, "member_detail"); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func requestProgress(ctx context.Context, tx *sql.Tx, id uuid.UUID) ([]RequestStep, error) {
	rows, err := tx.QueryContext(ctx, `SELECT s.side,COALESCE(o.name,''),COALESCE(s.decision,''),s.decided_at
		FROM approval_step s LEFT JOIN organization o ON o.id=s.org_id WHERE s.request_id=?
		ORDER BY s.decided_at IS NULL,s.decided_at,s.side`, id[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RequestStep{}
	for rows.Next() {
		var step RequestStep
		if err := rows.Scan(&step.Side, &step.Organization, &step.Decision, &step.DecidedAt); err != nil {
			return nil, err
		}
		out = append(out, step)
	}
	return out, rows.Err()
}
