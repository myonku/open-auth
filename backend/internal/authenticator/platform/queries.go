package platform

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/organization"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/engine"
)

type Person struct {
	ID      uuid.UUID `json:"id"`
	Login   string    `json:"login_name"`
	Display string    `json:"display_name"`
	State   string    `json:"state"`
	Frozen  bool      `json:"frozen"`
	Version uint64    `json:"version,string"`
}
type Relation struct {
	ID   uuid.UUID `json:"id"`
	Org  uuid.UUID `json:"organization_id"`
	Name string    `json:"name"`
}
type Me struct {
	Person
	Email       string     `json:"email"`
	Phone       string     `json:"phone"`
	System      bool       `json:"system_admin"`
	Base        uuid.UUID  `json:"base_id"`
	Duties      []Relation `json:"duties"`
	Memberships []Relation `json:"memberships"`
}

func (p *Service) Me(ctx context.Context, a session.Actor) (Me, error) {
	m := Me{System: a.System}
	err := p.db.QueryRowContext(ctx, `SELECT a.id,a.login_name,a.display_name,a.state,a.frozen,a.version,a.home_base_id,
		COALESCE(a.phone,''),COALESCE(e.display_email,'') FROM account a LEFT JOIN email_claim e ON e.bound_account_id=a.id WHERE a.id=?`, a.ID[:]).
		Scan(&m.ID, &m.Login, &m.Display, &m.State, &m.Frozen, &m.Version, &m.Base, &m.Phone, &m.Email)
	if err != nil {
		return m, operation.DomainError(err)
	}
	m.Duties, err = p.relations(ctx, "admin_duty", a.ID)
	if err != nil {
		return m, err
	}
	m.Memberships, err = p.relations(ctx, "membership", a.ID)
	return m, err
}

func (p *Service) relations(ctx context.Context, table string, id uuid.UUID) ([]Relation, error) {
	rows, err := p.db.QueryContext(ctx, `SELECT r.id,r.org_id,o.name FROM `+table+` r JOIN organization o ON o.id=r.org_id
		WHERE r.account_id=? AND r.live_slot=1 AND o.state='active' ORDER BY o.name,r.id`, id[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Relation{}
	for rows.Next() {
		var r Relation
		if err := rows.Scan(&r.ID, &r.Org, &r.Name); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (p *Service) Organizations(ctx context.Context, a session.Actor, acting uuid.UUID) ([]organization.Organization, error) {
	if a.System {
		rows, err := p.db.QueryContext(ctx, "SELECT "+organization.Columns+" FROM organization ORDER BY name,id LIMIT 250")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		return organization.Scan(rows)
	}
	rows, err := p.db.QueryContext(ctx, `SELECT o.id,o.parent_id,o.kind,o.name,o.state,o.version FROM organization o JOIN admin_duty d
		ON d.org_id=? AND d.account_id=? AND d.live_slot=1 WHERE o.state='active' AND (o.id=d.org_id OR o.parent_id=d.org_id) ORDER BY o.name,o.id`, acting[:], a.ID[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return organization.Scan(rows)
}

type Member struct {
	Person
	Membership uuid.UUID `json:"membership_id"`
}

func (p *Service) Members(ctx context.Context, a session.Actor, org uuid.UUID, after uuid.UUID) ([]Member, error) {
	rows, err := p.db.QueryContext(ctx, `SELECT a.id,a.login_name,a.display_name,a.state,a.frozen,a.version,m.id FROM account a
		LEFT JOIN membership m ON m.account_id=a.id AND m.org_id=? AND m.live_slot=1
		WHERE (a.id>? OR ?=0x00000000000000000000000000000000) AND
		((? AND (?=0x00000000000000000000000000000000 OR m.id IS NOT NULL)) OR
			(m.id IS NOT NULL AND EXISTS(SELECT 1 FROM admin_duty d WHERE d.org_id=? AND d.account_id=? AND d.live_slot=1)))
		ORDER BY a.id LIMIT 51`, org[:], after[:], after[:], a.System, org[:], org[:], a.ID[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.ID, &m.Login, &m.Display, &m.State, &m.Frozen, &m.Version, &m.Membership); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

type RequestView struct {
	ID          uuid.UUID `json:"id"`
	Target      uuid.UUID `json:"target_org_id"`
	Kind        string    `json:"kind"`
	State       string    `json:"state"`
	TargetName  string    `json:"organization"`
	Applicant   string    `json:"applicant"`
	Reason      string    `json:"reason"`
	Version     uint64    `json:"version,string"`
	Side        string    `json:"side"`
	StepOrg     uuid.UUID `json:"step_org_id"`
	CanWithdraw bool      `json:"can_withdraw"`
	CanAccept   bool      `json:"can_accept"`
}

func (p *Service) Requests(ctx context.Context, a session.Actor, org uuid.UUID) ([]RequestView, error) {
	rows, err := p.db.QueryContext(ctx, `SELECT r.id,r.target_org_id,r.kind,IF(r.state='pending' AND r.expires_at<=UTC_TIMESTAMP(6),'expired',r.state),
		COALESCE(o.name,''),COALESCE(ac.display_name,r.requested_display_name,''),COALESCE(r.resolution_code,''),r.version,COALESCE(s.side,''),s.org_id,
		COALESCE(r.initiator_id=?,0),r.kind='bootstrap' AND COALESCE(r.subject_id=?,0) AND r.candidate_accepted_at IS NULL
		FROM approval_request r LEFT JOIN organization o ON o.id=r.target_org_id LEFT JOIN account ac ON ac.id=r.subject_id
		LEFT JOIN approval_step s ON s.request_id=r.id AND s.decision IS NULL AND (r.kind='bootstrap' AND r.candidate_accepted_at IS NOT NULL OR r.kind<>'bootstrap')
		AND (r.kind IN ('bootstrap','assign_child') OR r.initiator_id IS NULL OR r.initiator_id<>?) AND (r.subject_id IS NULL OR r.subject_id<>?)
		AND (? OR (s.org_id=? AND EXISTS(SELECT 1 FROM admin_duty d WHERE d.org_id=s.org_id AND d.account_id=? AND d.live_slot=1)))
		WHERE (? OR r.initiator_id=? OR r.subject_id=? OR s.request_id IS NOT NULL) ORDER BY r.created_at DESC,r.id LIMIT 150`,
		a.ID[:], a.ID[:], a.ID[:], a.ID[:], a.System, org[:], a.ID[:], a.System, a.ID[:], a.ID[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RequestView{}
	for rows.Next() {
		var r RequestView
		if err := rows.Scan(&r.ID, &r.Target, &r.Kind, &r.State, &r.TargetName, &r.Applicant, &r.Reason, &r.Version, &r.Side, &r.StepOrg, &r.CanWithdraw, &r.CanAccept); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (p *Service) ReadDuty(ctx context.Context, a session.Actor, org uuid.UUID) ([]Member, error) {
	rows, err := p.db.QueryContext(ctx, `SELECT a.id,a.login_name,a.display_name,a.state,a.frozen,a.version,d.id FROM admin_duty d JOIN account a ON a.id=d.account_id
		WHERE d.org_id=? AND d.live_slot=1 AND (? OR EXISTS(SELECT 1 FROM admin_duty self WHERE self.account_id=? AND self.org_id=d.org_id AND self.live_slot=1))
		ORDER BY a.display_name,a.id LIMIT 100`, org[:], a.System, a.ID[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.ID, &m.Login, &m.Display, &m.State, &m.Frozen, &m.Version, &m.Membership); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (p *Service) BaseDirectory(ctx context.Context, a session.Actor) ([]organization.Organization, error) {
	rows, err := p.db.QueryContext(ctx, `WITH RECURSIVE available AS (
		SELECT id,parent_id,kind,name,state,version FROM organization WHERE state='active' AND kind='base'
			AND (? OR EXISTS(SELECT 1 FROM account a WHERE a.id=? AND (a.home_base_id=organization.id OR a.home_base_id IS NULL)))
		UNION ALL SELECT o.id,o.parent_id,o.kind,o.name,o.state,o.version FROM available b JOIN organization o ON o.parent_id=b.id WHERE o.state='active'
	) SELECT id,parent_id,kind,name,state,version FROM available ORDER BY name,id LIMIT 250`, a.System, a.ID[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return organization.Scan(rows)
}

func (p *Service) CheckOrganizationAccess(ctx context.Context, a session.Actor, org uuid.UUID) error {
	if a.System {
		return nil
	}
	var can bool
	err := p.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM admin_duty WHERE org_id=? AND account_id=? AND live_slot=1)", org[:], a.ID[:]).Scan(&can)
	if err == nil && !can {
		return authenticator.ErrForbidden
	}
	return err
}

func (p *Service) UpdateProfile(ctx context.Context, a session.Actor, key, display, phone string, version uint64) (operation.Result, error) {
	if len([]rune(display)) < 1 || len([]rune(display)) > 160 || len([]rune(phone)) > 32 || version == 0 {
		return operation.Result{}, engine.ErrInput
	}
	return p.Operations.Run(ctx, a.ID.String(), "update_profile", key, struct {
		Display, Phone string
		Version        uint64
	}{display, phone, version}, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		if err := session.LockActor(ctx, tx, a); err != nil {
			return operation.Result{}, err
		}
		result, err := tx.ExecContext(ctx, "UPDATE account SET display_name=?,phone=NULLIF(?,''),version=version+1 WHERE id=? AND version=?", display, phone, a.ID[:], version)
		if err != nil {
			return operation.Result{}, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return operation.Result{}, err
		}
		if n != 1 {
			return operation.Result{}, authenticator.ErrConflict
		}
		return operation.Result{ID: a.ID, State: "completed"}, operation.Audit(ctx, tx, a.ID, uuid.Nil, a.ID, uuid.Nil, op, "update_profile")
	})
}
