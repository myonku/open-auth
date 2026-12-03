package platform

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/organization"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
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
	Path string    `json:"ancestor_path"`
}
type Me struct {
	Person
	NavigationScope string     `json:"navigation_scope"`
	Email           string     `json:"email"`
	Phone           string     `json:"phone"`
	Alias           string     `json:"login_alias"`
	Kind            string     `json:"kind"`
	System          bool       `json:"system_admin"`
	Base            uuid.UUID  `json:"base_id"`
	Duties          []Relation `json:"duties"`
	Memberships     []Relation `json:"memberships"`
}

func (p *Service) Me(ctx context.Context, a session.Actor) (Me, error) {
	scope := sha256.Sum256(append([]byte("console-navigation/"), a.Session[:]...))
	m := Me{System: a.System, NavigationScope: base64.RawURLEncoding.EncodeToString(scope[:])}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return m, err
	}
	defer tx.Rollback()
	if err := session.LockActor(ctx, tx, a); err != nil {
		return m, err
	}
	err = tx.QueryRowContext(ctx, `SELECT a.id,a.login_name,a.display_name,a.state,a.frozen,a.version,a.home_base_id,
		COALESCE(a.phone,''),COALESCE(e.display_email,''),COALESCE(i.name,''),a.kind FROM account a
		LEFT JOIN email_claim e ON e.bound_account_id=a.id LEFT JOIN login_identifier i ON i.account_id=a.id AND i.active_slot=2 WHERE a.id=?`, a.ID[:]).
		Scan(&m.ID, &m.Login, &m.Display, &m.State, &m.Frozen, &m.Version, &m.Base, &m.Phone, &m.Email, &m.Alias, &m.Kind)
	if err != nil {
		return m, operation.DomainError(err)
	}
	m.Duties, err = relations(ctx, tx, "admin_duty", a.ID)
	if err != nil {
		return m, err
	}
	m.Memberships, err = relations(ctx, tx, "membership", a.ID)
	if err != nil {
		return m, err
	}
	return m, tx.Commit()
}

func relations(ctx context.Context, tx *sql.Tx, table string, id uuid.UUID) ([]Relation, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.id,r.org_id,o.name,`+ancestorNames+` FROM `+table+` r JOIN organization o ON o.id=r.org_id `+
		ancestorJoins+` WHERE r.account_id=? AND r.live_slot=1 AND o.state='active' ORDER BY o.name,r.id`, id[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Relation{}
	for rows.Next() {
		var r Relation
		if err := rows.Scan(&r.ID, &r.Org, &r.Name, &r.Path); err != nil {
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
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := session.LockActor(ctx, tx, a); err != nil {
		return nil, err
	}
	if _, err := organization.ActiveDuty(ctx, tx, a.ID, acting); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+organization.Columns+" FROM organization WHERE state='active' AND (id=? OR parent_id=?) ORDER BY name,id", acting[:], acting[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, err := organization.Scan(rows)
	if err != nil {
		return nil, err
	}
	rows.Close()
	return out, tx.Commit()
}

type Member struct {
	Person
	Membership uuid.UUID `json:"membership_id"`
	Kind       string    `json:"kind,omitempty"`
	Alias      string    `json:"login_alias,omitempty"`
	Phone      string    `json:"phone,omitempty"`
	Email      string    `json:"email,omitempty"`
}

type RequestView struct {
	ID          uuid.UUID     `json:"id"`
	Target      uuid.UUID     `json:"target_org_id"`
	Kind        string        `json:"kind"`
	State       string        `json:"state"`
	TargetName  string        `json:"organization"`
	Applicant   string        `json:"applicant"`
	Reason      string        `json:"reason"`
	Version     uint64        `json:"version,string"`
	Side        string        `json:"side"`
	StepOrg     uuid.UUID     `json:"step_org_id"`
	CanWithdraw bool          `json:"can_withdraw"`
	CanAccept   bool          `json:"can_accept"`
	CanDecide   bool          `json:"can_decide"`
	AcceptedAt  *time.Time    `json:"candidate_accepted_at,omitempty"`
	Decision    string        `json:"decision,omitempty"`
	Steps       []RequestStep `json:"steps,omitempty"`
}

type RequestStep struct {
	Side         string     `json:"side"`
	Organization string     `json:"organization"`
	Decision     string     `json:"decision,omitempty"`
	DecidedAt    *time.Time `json:"decided_at,omitempty"`
}

func (p *Service) Requests(ctx context.Context, a session.Actor, org uuid.UUID, view string, request uuid.UUID) ([]RequestView, error) {
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := session.LockActor(ctx, tx, a); err != nil {
		return nil, err
	}
	if view == "work" {
		if _, err := organization.RequireDuty(ctx, tx, a, org); err != nil {
			return nil, err
		}
	}
	out, err := requestRows(ctx, tx, a, org, view, request, nil, pageCursor{})
	if err != nil {
		return nil, err
	}
	if view == "personal" && request != uuid.Nil && len(out) == 1 {
		out[0].Steps, err = requestProgress(ctx, tx, request)
		if err != nil {
			return nil, err
		}
	}
	return out, tx.Commit()
}

type RequestFilter struct {
	Kind, State, Search, Side string
	Actionable                bool
}

func (p *Service) RequestPage(ctx context.Context, a session.Actor, org uuid.UUID, cursor string, filter RequestFilter) (Page[RequestView], error) {
	var page Page[RequestView]
	filter.Search = strings.TrimSpace(filter.Search)
	if !enumFilter(filter.Kind, "register", "join", "transfer", "assign_child", "leave", "resign", "bootstrap") ||
		!enumFilter(filter.State, "pending", "approved", "rejected", "withdrawn", "expired", "invalid") ||
		!enumFilter(filter.Side, "source", "target", "superior", "system") || len([]rune(filter.Search)) > 160 {
		return page, engine.ErrInput
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if err := checkAuditScope(ctx, tx, a, org); err != nil {
		return page, err
	}
	params := url.Values{"kind": {filter.Kind}, "state": {filter.State}, "actionable": {strconv.FormatBool(filter.Actionable)},
		"q": {filter.Search}, "side": {filter.Side}}
	scope := "request-page/" + a.ID.String() + "/" + org.String() + "?" + params.Encode()
	anchor, err := p.parsePageCursor(scope, cursor)
	if err != nil {
		return page, err
	}
	page.Data, err = requestRows(ctx, tx, a, org, "work", uuid.Nil, &filter, anchor)
	if err != nil {
		return page, err
	}
	if len(page.Data) > pageSize {
		page.Data = page.Data[:pageSize]
		last := page.Data[pageSize-1]
		anchor.After, anchor.Side = last.ID, last.Side
		page.Next, err = p.sealPageCursor(scope, anchor)
		if err != nil {
			return page, err
		}
	}
	return page, tx.Commit()
}

const requestState = `IF(r.state='pending' AND r.expires_at<=UTC_TIMESTAMP(6),'expired',r.state)`
const actionableStep = `r.state='pending' AND r.expires_at>UTC_TIMESTAMP(6) AND s.decision IS NULL
	AND (r.kind<>'bootstrap' OR r.candidate_accepted_at IS NOT NULL)`

func requestRows(ctx context.Context, tx *sql.Tx, a session.Actor, org uuid.UUID, view string, request uuid.UUID, filter *RequestFilter, anchor pageCursor) ([]RequestView, error) {
	stepScope := `AND (r.kind IN ('bootstrap','assign_child') OR r.initiator_id IS NULL OR r.initiator_id<>?) AND (r.subject_id IS NULL OR r.subject_id<>?)
		AND (? OR (s.side<>'system' AND s.org_id=? AND EXISTS(SELECT 1 FROM admin_duty d WHERE d.org_id=s.org_id AND d.account_id=? AND d.live_slot=1)))`
	join := "ON s.request_id=r.id " + stepScope
	where := "(? OR r.initiator_id=? OR r.subject_id=? OR s.request_id IS NOT NULL)"
	order := "r.created_at DESC,r.id,s.side"
	args := []any{a.ID[:], a.ID[:], a.ID[:], a.ID[:], a.System, org[:], a.ID[:]}
	switch view {
	case "personal":
		join = "ON FALSE"
		where = "(r.initiator_id=? OR r.subject_id=?)"
		args = append(args[:2], a.ID[:], a.ID[:])
	case "work":
		where = "s.request_id IS NOT NULL"
		order = "(r.state='pending' AND r.expires_at>UTC_TIMESTAMP(6) AND s.decision IS NULL) DESC," + order
	default:
		join += " AND s.decision IS NULL AND (r.kind<>'bootstrap' OR r.candidate_accepted_at IS NOT NULL)"
		args = append(args, a.System, a.ID[:], a.ID[:])
	}
	if request != uuid.Nil {
		where += " AND r.id=?"
		args = append(args, request[:])
	}
	limit := 150
	if filter != nil {
		if a.System && org != uuid.Nil {
			where += " AND s.org_id=?"
			args = append(args, org[:])
		}
		where += ` AND (?='' OR r.kind=?) AND (?='' OR ` + requestState + `=?)
			AND (NOT ? OR (` + actionableStep + `)) AND (r.id>? OR (r.id=? AND CAST(s.side AS CHAR)>?))`
		args = append(args, filter.Kind, filter.Kind, filter.State, filter.State, filter.Actionable, anchor.After[:], anchor.After[:], anchor.Side)
		if filter.Search != "" {
			where += ` AND (EXISTS(SELECT 1 FROM login_identifier i WHERE i.name=? AND i.account_id=r.subject_id AND i.active_slot IS NOT NULL)
				OR (r.kind='register' AND r.subject_id IS NULL AND (BIN_TO_UUID(r.id)=? OR LOCATE(?,r.requested_display_name)>0)))`
			normalized := strings.ToLower(filter.Search)
			args = append(args, normalized, normalized, filter.Search)
		}
		if filter.Side != "" {
			where += ` AND s.side=?`
			args = append(args, filter.Side)
		}
		order, limit = "r.id,CAST(s.side AS CHAR)", pageSize+1
	}
	args = append(args, limit)
	rows, err := tx.QueryContext(ctx, `SELECT r.id,r.target_org_id,r.kind,`+requestState+`,
		COALESCE(o.name,''),COALESCE(ac.display_name,r.requested_display_name,''),COALESCE(r.resolution_code,''),r.version,COALESCE(s.side,''),s.org_id,
		COALESCE(r.initiator_id=?,0),r.kind='bootstrap' AND COALESCE(r.subject_id=?,0) AND r.candidate_accepted_at IS NULL,
		r.candidate_accepted_at,COALESCE(s.decision,'')
		FROM approval_request r LEFT JOIN organization o ON o.id=r.target_org_id LEFT JOIN account ac ON ac.id=r.subject_id
		LEFT JOIN approval_step s `+join+` WHERE `+where+` ORDER BY `+order+` LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RequestView{}
	for rows.Next() {
		var r RequestView
		if err := rows.Scan(&r.ID, &r.Target, &r.Kind, &r.State, &r.TargetName, &r.Applicant, &r.Reason, &r.Version, &r.Side, &r.StepOrg, &r.CanWithdraw, &r.CanAccept, &r.AcceptedAt, &r.Decision); err != nil {
			return nil, err
		}
		r.CanDecide = r.State == "pending" && r.Side != "" && r.Decision == "" && (r.Kind != "bootstrap" || r.AcceptedAt != nil)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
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
	return p.Profiles.Legacy(ctx, a, key, display, phone, version)
}
