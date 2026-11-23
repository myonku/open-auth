package authenticator

import (
	"context"
	"database/sql"

	"github.com/google/uuid"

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

func (p *Platform) Me(ctx context.Context, a Actor) (Me, error) {
	m := Me{System: a.System}
	err := p.db.QueryRowContext(ctx, `SELECT a.id,a.login_name,a.display_name,a.state,a.frozen,a.version,a.home_base_id,
		COALESCE(a.phone,''),COALESCE(e.display_email,'') FROM account a LEFT JOIN email_claim e ON e.bound_account_id=a.id WHERE a.id=?`, a.ID[:]).
		Scan(&m.ID, &m.Login, &m.Display, &m.State, &m.Frozen, &m.Version, &m.Base, &m.Phone, &m.Email)
	if err != nil {
		return m, domainError(err)
	}
	m.Duties, err = p.relations(ctx, "admin_duty", a.ID)
	if err != nil {
		return m, err
	}
	m.Memberships, err = p.relations(ctx, "membership", a.ID)
	return m, err
}

func (p *Platform) relations(ctx context.Context, table string, id uuid.UUID) ([]Relation, error) {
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

func (p *Platform) Organizations(ctx context.Context, a Actor, acting uuid.UUID) ([]Organization, error) {
	if a.System {
		rows, err := p.db.QueryContext(ctx, "SELECT "+orgColumns+" FROM organization ORDER BY name,id LIMIT 250")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		return scanOrganizations(rows)
	}
	rows, err := p.db.QueryContext(ctx, `SELECT o.id,o.parent_id,o.kind,o.name,o.state,o.version FROM organization o JOIN admin_duty d
		ON d.org_id=? AND d.account_id=? AND d.live_slot=1 WHERE o.state='active' AND (o.id=d.org_id OR o.parent_id=d.org_id) ORDER BY o.name,o.id`, acting[:], a.ID[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanOrganizations(rows)
}

type Member struct {
	Person
	Membership uuid.UUID `json:"membership_id"`
}

func (p *Platform) Members(ctx context.Context, a Actor, org uuid.UUID, after uuid.UUID) ([]Member, error) {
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

func (p *Platform) Requests(ctx context.Context, a Actor, org uuid.UUID) ([]RequestView, error) {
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

type DutyChange struct {
	Org     uuid.UUID `json:"acting_org_id"`
	Target  uuid.UUID `json:"organization_id"`
	Account uuid.UUID `json:"candidate_id"`
	Remove  uuid.UUID `json:"remove_duty_id"`
	Reason  string    `json:"reason"`
}

func (p *Platform) ChangeDuty(ctx context.Context, a Actor, key string, in DutyChange) (Result, error) {
	if !reasonOK(in.Reason) || (in.Account == uuid.Nil && in.Remove == uuid.Nil) || in.Account == a.ID {
		return Result{}, engine.ErrInput
	}
	return p.operation(ctx, a.ID.String(), "change_duty", key, in, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (Result, error) {
		org, base, err := lockOrganization(ctx, tx, in.Target, true)
		if err != nil {
			return Result{}, err
		}
		if !a.System && ((in.Remove != uuid.Nil && in.Org != org.Parent) || (in.Remove == uuid.Nil && in.Org != org.ID && in.Org != org.Parent)) {
			return Result{}, ErrForbidden
		}
		var outgoing uuid.UUID
		if in.Remove != uuid.Nil {
			err := tx.QueryRowContext(ctx, "SELECT account_id FROM admin_duty WHERE id=? AND org_id=? AND live_slot=1", in.Remove[:], org.ID[:]).Scan(&outgoing)
			if err != nil {
				return Result{}, domainError(err)
			}
			if outgoing == in.Account || outgoing == a.ID {
				return Result{}, ErrForbidden
			}
		}
		if err := lockAccounts(ctx, tx, a.ID, in.Account, outgoing); err != nil {
			return Result{}, err
		}
		if err := recheckActor(ctx, tx, a); err != nil {
			return Result{}, err
		}
		if _, err := requireDuty(ctx, tx, a, in.Org); err != nil {
			return Result{}, err
		}
		if in.Account != uuid.Nil {
			if err := activeCandidate(ctx, tx, in.Account, base, false); err != nil {
				return Result{}, err
			}
		}
		apps, err := lockBaseApplications(ctx, tx, base)
		if err != nil {
			return Result{}, err
		}
		oldEligibility, err := accountEligibility(ctx, tx, outgoing, base, apps)
		if err != nil {
			return Result{}, err
		}
		newEligibility, err := accountEligibility(ctx, tx, in.Account, base, apps)
		if err != nil {
			return Result{}, err
		}
		if in.Account != uuid.Nil {
			if err := addDuty(ctx, tx, in.Account, org.ID); err != nil {
				return Result{}, err
			}
		}
		if in.Remove != uuid.Nil {
			if err := endDuty(ctx, tx, org.ID, in.Remove); err != nil {
				return Result{}, err
			}
		}
		if in.Account != uuid.Nil {
			if _, err := tx.ExecContext(ctx, `UPDATE organization_custody c JOIN admin_duty d ON d.org_id=c.org_id AND d.account_id=? AND d.live_slot=1
				SET c.ended_at=UTC_TIMESTAMP(6),c.successor_duty_id=d.id WHERE c.org_id=? AND c.live_slot=1`, in.Account[:], org.ID[:]); err != nil {
				return Result{}, err
			}
		}
		if err := publishAccount(ctx, tx, oldEligibility, op, outgoing, base, apps); err != nil {
			return Result{}, err
		}
		if err := publishAccount(ctx, tx, newEligibility, op, in.Account, base, apps); err != nil {
			return Result{}, err
		}
		return Result{ID: org.ID, State: "completed"}, writeAudit(ctx, tx, a, in.Org, in.Account, uuid.Nil, op, "change_duty", in.Reason)
	})
}

func effectiveAdmins(ctx context.Context, tx *sql.Tx, org, except uuid.UUID) (int, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM admin_duty d JOIN account a ON a.id=d.account_id WHERE d.org_id=?
		AND d.live_slot=1 AND a.state='active' AND NOT a.frozen AND a.id<>?`, org[:], except[:]).Scan(&n)
	return n, err
}
func endDuty(ctx context.Context, tx *sql.Tx, org, id uuid.UUID) error {
	var target uuid.UUID
	if err := tx.QueryRowContext(ctx, "SELECT account_id FROM admin_duty WHERE id=? AND org_id=? AND live_slot=1", id[:], org[:]).Scan(&target); err != nil {
		return domainError(err)
	}
	count, err := effectiveAdmins(ctx, tx, org, target)
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrLastDuty
	}
	_, err = tx.ExecContext(ctx, "UPDATE admin_duty SET ended_at=UTC_TIMESTAMP(6) WHERE id=?", id[:])
	return err
}

type AccountStatus struct {
	Org       uuid.UUID `json:"acting_org_id"`
	State     string    `json:"state"`
	Frozen    bool      `json:"frozen"`
	Immediate bool      `json:"immediate"`
	Version   uint64    `json:"expected_version,string"`
	Reason    string    `json:"reason"`
}

func (p *Platform) ChangeStatus(ctx context.Context, a Actor, id uuid.UUID, key string, in AccountStatus) (Result, error) {
	if !reasonOK(in.Reason) || in.Version == 0 || (in.State != "active" && in.State != "disabled") {
		return Result{}, engine.ErrInput
	}
	return p.operation(ctx, a.ID.String(), "change_status", key, struct {
		ID    uuid.UUID
		Input AccountStatus
	}{id, in}, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (Result, error) {
		if err := lockTargetAccounts(ctx, tx, id, a.ID, in.Org); err != nil {
			return Result{}, err
		}
		if err := recheckActor(ctx, tx, a); err != nil {
			return Result{}, err
		}
		if _, err := canManageAccount(ctx, tx, a, id, in.Org); err != nil {
			return Result{}, err
		}
		var base uuid.UUID
		var state string
		var frozen bool
		var version uint64
		if err := tx.QueryRowContext(ctx, "SELECT home_base_id,state,frozen,version FROM account WHERE id=?", id[:]).Scan(&base, &state, &frozen, &version); err != nil {
			return Result{}, err
		}
		if version != in.Version || state == "pending" {
			return Result{}, ErrConflict
		}
		nowActive, wasActive := in.State == "active" && !in.Frozen, state == "active" && !frozen
		if !nowActive && wasActive {
			rows, err := tx.QueryContext(ctx, "SELECT org_id FROM admin_duty WHERE account_id=? AND live_slot=1 ORDER BY org_id", id[:])
			if err != nil {
				return Result{}, err
			}
			var duties []uuid.UUID
			for rows.Next() {
				var org uuid.UUID
				if err := rows.Scan(&org); err != nil {
					rows.Close()
					return Result{}, err
				}
				duties = append(duties, org)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return Result{}, err
			}
			for _, org := range duties {
				n, err := effectiveAdmins(ctx, tx, org, id)
				if err != nil {
					return Result{}, err
				}
				if n > 0 {
					continue
				}
				if !a.System {
					return Result{}, ErrLastDuty
				}
				custody := uuid.New()
				if _, err := tx.ExecContext(ctx, `INSERT INTO organization_custody (id,org_id,caretaker_id,reason,operation_id,started_at)
					VALUES (?,?,?,?,?,UTC_TIMESTAMP(6)) ON DUPLICATE KEY UPDATE reason=reason`, custody[:], org[:], a.ID[:], in.Reason, op[:]); err != nil {
					return Result{}, err
				}
			}
		}
		apps, err := lockBaseApplications(ctx, tx, base)
		if err != nil {
			return Result{}, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE account SET state=?,frozen=?,version=version+1 WHERE id=?", in.State, in.Frozen, id[:]); err != nil {
			return Result{}, err
		}
		if !nowActive {
			if err := endCredentials(ctx, tx, id); err != nil {
				return Result{}, err
			}
		} else if !wasActive {
			if _, err := tx.ExecContext(ctx, `UPDATE organization_custody c JOIN admin_duty d ON d.org_id=c.org_id AND d.account_id=? AND d.live_slot=1
				SET c.ended_at=UTC_TIMESTAMP(6),c.successor_duty_id=d.id WHERE c.live_slot=1`, id[:]); err != nil {
				return Result{}, err
			}
		}
		for _, app := range apps {
			if nowActive == wasActive && !(in.Frozen && !frozen) {
				continue
			}
			ok, err := eligible(ctx, tx, id, app, base)
			if err != nil {
				return Result{}, err
			}
			if err := publishAccess(ctx, tx, op, app, id, nowActive && ok, !nowActive && (in.Immediate || in.Frozen)); err != nil {
				return Result{}, err
			}
		}
		return Result{ID: id, State: in.State}, writeAudit(ctx, tx, a, in.Org, id, uuid.Nil, op, "change_account_status", in.Reason)
	})
}

func (p *Platform) ReadDuty(ctx context.Context, a Actor, org uuid.UUID) ([]Member, error) {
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

func (p *Platform) BaseDirectory(ctx context.Context, a Actor) ([]Organization, error) {
	rows, err := p.db.QueryContext(ctx, `WITH RECURSIVE available AS (
		SELECT id,parent_id,kind,name,state,version FROM organization WHERE state='active' AND kind='base'
			AND (? OR EXISTS(SELECT 1 FROM account a WHERE a.id=? AND (a.home_base_id=organization.id OR a.home_base_id IS NULL)))
		UNION ALL SELECT o.id,o.parent_id,o.kind,o.name,o.state,o.version FROM available b JOIN organization o ON o.parent_id=b.id WHERE o.state='active'
	) SELECT id,parent_id,kind,name,state,version FROM available ORDER BY name,id LIMIT 250`, a.System, a.ID[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanOrganizations(rows)
}

func (p *Platform) CheckOrganizationAccess(ctx context.Context, a Actor, org uuid.UUID) error {
	if a.System {
		return nil
	}
	var can bool
	err := p.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM admin_duty WHERE org_id=? AND account_id=? AND live_slot=1)", org[:], a.ID[:]).Scan(&can)
	if err == nil && !can {
		return ErrForbidden
	}
	return err
}

func (p *Platform) UpdateProfile(ctx context.Context, a Actor, key, display, phone string, version uint64) (Result, error) {
	if len([]rune(display)) < 1 || len([]rune(display)) > 160 || len([]rune(phone)) > 32 || version == 0 {
		return Result{}, engine.ErrInput
	}
	return p.operation(ctx, a.ID.String(), "update_profile", key, struct {
		Display, Phone string
		Version        uint64
	}{display, phone, version}, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (Result, error) {
		if err := lockActor(ctx, tx, a); err != nil {
			return Result{}, err
		}
		result, err := tx.ExecContext(ctx, "UPDATE account SET display_name=?,phone=NULLIF(?,''),version=version+1 WHERE id=? AND version=?", display, phone, a.ID[:], version)
		if err != nil {
			return Result{}, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return Result{}, err
		}
		if n != 1 {
			return Result{}, ErrConflict
		}
		return Result{ID: a.ID, State: "completed"}, writeAudit(ctx, tx, a, uuid.Nil, a.ID, uuid.Nil, op, "update_profile")
	})
}

func (p *Platform) LookupRegistration(ctx context.Context, a Actor, org uuid.UUID) ([]ApplicationView, error) {
	rows, err := p.db.QueryContext(ctx, `SELECT r.id,r.base_id,r.name,r.state,r.app_key,c.id,c.audience FROM app_registration r JOIN oidc_client c ON c.registration_id=r.id
		WHERE ? OR EXISTS(SELECT 1 FROM grant_source g JOIN admin_duty d ON d.account_id=? AND d.org_id=g.holder_org_id AND d.live_slot=1
			WHERE g.registration_id=r.id AND g.holder_org_id=? AND g.ended_at IS NULL) ORDER BY r.name,r.id LIMIT 200`, a.System, a.ID[:], org[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ApplicationView{}
	for rows.Next() {
		var v ApplicationView
		if err := rows.Scan(&v.ID, &v.Base, &v.Name, &v.State, &v.Key, &v.Client, &v.Audience); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

type ApplicationView struct {
	ID       uuid.UUID `json:"id"`
	Base     uuid.UUID `json:"base_id"`
	Name     string    `json:"name"`
	State    string    `json:"state"`
	Key      string    `json:"app_key"`
	Client   string    `json:"client_id"`
	Audience string    `json:"audience"`
}

type SourceView struct {
	ID           uuid.UUID `json:"id"`
	Registration uuid.UUID `json:"registration_id"`
	Upstream     uuid.UUID `json:"upstream_id"`
	Holder       uuid.UUID `json:"organization_id"`
	Name         string    `json:"organization"`
	Kind         string    `json:"kind"`
	Active       bool      `json:"active"`
}

func (p *Platform) Sources(ctx context.Context, a Actor, org, registration uuid.UUID) ([]SourceView, error) {
	rows, err := p.db.QueryContext(ctx, `WITH RECURSIVE visible AS (
		SELECT s.id FROM grant_source s WHERE s.registration_id=? AND (? OR s.holder_org_id=? OR s.issuer_org_id=?)
		UNION DISTINCT
		SELECT e.child_id FROM grant_edge e JOIN visible v ON v.id=e.upstream_id
	) SELECT s.id,e.upstream_id,s.holder_org_id,o.name,s.kind,s.ended_at IS NULL AND o.state='active' FROM visible v
		JOIN grant_source s ON s.id=v.id JOIN organization o ON o.id=s.holder_org_id LEFT JOIN grant_edge e ON e.child_id=s.id
		ORDER BY o.name,s.id LIMIT 250`, registration[:], a.System, org[:], org[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SourceView{}
	for rows.Next() {
		v := SourceView{Registration: registration}
		if err := rows.Scan(&v.ID, &v.Upstream, &v.Holder, &v.Name, &v.Kind, &v.Active); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
