package platform

import (
	"context"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/entitlement"
	"open-auth/internal/authenticator/organization"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type OrganizationCandidate struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Path      string    `json:"ancestor_path"`
	Ambiguous bool      `json:"ambiguous"`
}

type CandidateFilter struct {
	Action, Search, ChildKind                  string
	Acting, Membership, Registration, Upstream uuid.UUID
}

const ancestorNames = `CONCAT_WS(' / ',p3.name,p2.name,p1.name)`
const ancestorJoins = `LEFT JOIN organization p1 ON p1.id=o.parent_id
	LEFT JOIN organization p2 ON p2.id=p1.parent_id LEFT JOIN organization p3 ON p3.id=p2.parent_id`

func (p *Service) OrganizationCandidates(ctx context.Context, a session.Actor, filter CandidateFilter, cursor string) (Page[OrganizationCandidate], error) {
	var page Page[OrganizationCandidate]
	filter.Search = strings.TrimSpace(filter.Search)
	if len([]rune(filter.Search)) > 650 {
		return page, engine.ErrInput
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if filter.Action != "register" {
		if err := session.LockActor(ctx, tx, a); err != nil {
			return page, err
		}
	}
	if (filter.ChildKind != "" && filter.Action != "create_organization") ||
		(filter.Membership != uuid.Nil && filter.Action != "transfer" && filter.Action != "assign_child") ||
		((filter.Registration != uuid.Nil || filter.Upstream != uuid.Nil) && filter.Action != "grant_branch") ||
		(filter.Acting != uuid.Nil && filter.Action != "assign_child" && filter.Action != "grant_branch") {
		return page, engine.ErrInput
	}
	where := ""
	var args []any
	switch filter.Action {
	case "register":
		where = "o.kind='department' AND p1.kind='base'"
	case "join", "transfer", "assign_child":
		if a.System {
			return page, authenticator.ErrForbidden
		}
		subject := a.ID
		if filter.Action != "join" {
			var source uuid.UUID
			subject, source, err = organization.Membership(ctx, tx, filter.Membership)
			if err != nil {
				return page, err
			}
			if err := organization.RequireActive(ctx, tx, source); err != nil {
				return page, err
			}
			if filter.Action == "assign_child" {
				if source != filter.Acting || subject == a.ID {
					return page, authenticator.ErrForbidden
				}
				if _, err := organization.ActiveDuty(ctx, tx, a.ID, source); err != nil {
					return page, err
				}
			} else if subject != a.ID {
				return page, authenticator.ErrForbidden
			}
		}
		where = `EXISTS(SELECT 1 FROM account a WHERE a.id=? AND a.kind='standard' AND a.state='active' AND NOT a.frozen
			AND (a.home_base_id=COALESCE(p3.id,p2.id,p1.id,o.id) OR (? AND a.home_base_id IS NULL)))
			AND NOT EXISTS(SELECT 1 FROM membership m WHERE m.account_id=? AND m.org_id=o.id AND m.live_slot=1)`
		args = append(args, subject[:], filter.Action == "join", subject[:])
		if filter.Action == "assign_child" {
			where += " AND o.parent_id=?"
			args = append(args, filter.Acting[:])
		}
	case "create_account", "create_organization", "register_application", "directory_root":
		if !a.System {
			return page, authenticator.ErrForbidden
		}
		where = "TRUE"
		if filter.Action == "register_application" {
			where = "o.kind='base'"
		}
		if filter.Action == "create_organization" {
			switch filter.ChildKind {
			case "department":
				where = "o.kind='base'"
			case "subdepartment":
				where = "o.kind='department'"
			case "group":
				where = "o.kind IN ('department','subdepartment')"
			default:
				return page, engine.ErrInput
			}
		}
	case "grant_branch":
		if a.System {
			return page, authenticator.ErrForbidden
		}
		if _, err := organization.ActiveDuty(ctx, tx, a.ID, filter.Acting); err != nil {
			return page, err
		}
		var valid bool
		if err := tx.QueryRowContext(ctx, entitlement.EffectiveSources+` SELECT EXISTS(SELECT 1 FROM live
			WHERE id=? AND holder_org_id=? AND kind IN ('root_distribution','distribution'))`,
			filter.Registration[:], filter.Upstream[:], filter.Acting[:]).Scan(&valid); err != nil {
			return page, err
		}
		if !valid {
			return page, authenticator.ErrForbidden
		}
		where = "? IN (p1.id,p2.id,p3.id)"
		args = append(args, filter.Acting[:])
	default:
		return page, engine.ErrInput
	}
	params := url.Values{"q": {filter.Search}, "action": {filter.Action}, "child_kind": {filter.ChildKind},
		"acting_org_id": {filter.Acting.String()}, "membership_id": {filter.Membership.String()},
		"registration_id": {filter.Registration.String()}, "upstream_id": {filter.Upstream.String()}}
	scope := "organization-candidates/" + a.ID.String() + "?" + params.Encode()
	anchor, err := p.parsePageCursor(scope, cursor)
	if err != nil {
		return page, err
	}
	rows, err := tx.QueryContext(ctx, `WITH eligible AS (SELECT o.id,o.name,`+ancestorNames+` AS path
		FROM organization o `+ancestorJoins+` WHERE o.state='active' AND COALESCE(p1.state,'active')='active'
		AND COALESCE(p2.state,'active')='active' AND COALESCE(p3.state,'active')='active' AND (`+where+`)),
		labeled AS (SELECT id,name,path,COUNT(*) OVER(PARTITION BY path,name)>1 AS ambiguous FROM eligible)
		SELECT id,name,path,ambiguous FROM labeled WHERE id>? AND (LOCATE(LOWER(?),LOWER(CONCAT_WS(' / ',NULLIF(path,''),name)))>0 OR BIN_TO_UUID(id)=LOWER(?))
		ORDER BY id LIMIT ?`, append(args, anchor.After[:], filter.Search, filter.Search, pageSize+1)...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	page.Data = []OrganizationCandidate{}
	for rows.Next() {
		var item OrganizationCandidate
		if err := rows.Scan(&item.ID, &item.Name, &item.Path, &item.Ambiguous); err != nil {
			return page, err
		}
		page.Data = append(page.Data, item)
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	if len(page.Data) > pageSize {
		page.Data = page.Data[:pageSize]
		anchor.After = page.Data[pageSize-1].ID
		page.Next, err = p.sealPageCursor(scope, anchor)
		if err != nil {
			return page, err
		}
	}
	return page, tx.Commit()
}
