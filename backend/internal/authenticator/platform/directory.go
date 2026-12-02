package platform

import (
	"context"
	"database/sql"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/organization"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type DirectoryNode struct {
	organization.Organization
	HasChildren bool `json:"has_children"`
}

type DirectoryPage = Page[DirectoryNode]

type DirectoryFilter struct {
	Search, Kind, State string
	IncludeArchived     bool
}

func (p *Service) DirectoryChildren(ctx context.Context, a session.Actor, parent uuid.UUID, cursor string) (DirectoryPage, error) {
	return p.directoryPage(ctx, a, parent, cursor, false, false, DirectoryFilter{})
}

func (p *Service) SystemDirectory(ctx context.Context, a session.Actor, parent uuid.UUID, cursor string, search bool, filter DirectoryFilter) (DirectoryPage, error) {
	filter.Search = strings.TrimSpace(filter.Search)
	if len([]rune(filter.Search)) > 160 || !enumFilter(filter.Kind, "base", "department", "subdepartment", "group") ||
		!enumFilter(filter.State, "draft", "active", "archived") {
		return DirectoryPage{}, engine.ErrInput
	}
	if filter.State == "archived" {
		filter.IncludeArchived = true
	}
	return p.directoryPage(ctx, a, parent, cursor, true, search, filter)
}

func (p *Service) directoryPage(ctx context.Context, a session.Actor, parent uuid.UUID, cursor string, system, search bool, filter DirectoryFilter) (DirectoryPage, error) {
	var out DirectoryPage
	scope := "directory-cursor/" + a.ID.String() + "/" + parent.String()
	if system {
		params := url.Values{"q": {filter.Search}, "kind": {filter.Kind}, "state": {filter.State},
			"archived": {strconv.FormatBool(filter.IncludeArchived)}, "search": {strconv.FormatBool(search)}}
		scope = "system-" + scope + "?" + params.Encode()
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	base, err := directoryBase(ctx, tx, a, system)
	if err != nil {
		return out, err
	}
	if parent != uuid.Nil {
		if _, err := directoryPath(ctx, tx, base, parent, system); err != nil {
			return out, err
		}
	}
	anchor, err := p.parsePageCursor(scope, cursor)
	if err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT o.id,o.parent_id,o.kind,o.name,o.state,o.version,
		EXISTS(SELECT 1 FROM organization c WHERE c.parent_id=o.id AND (c.state='active' OR (? AND (c.state='draft' OR ?))))
		FROM organization o
		WHERE o.id>? AND (? OR o.parent_id<=>?) AND (? IS NULL OR o.id=? OR o.parent_id IS NOT NULL)
		AND (o.state='active' OR (? AND (o.state='draft' OR ?)))
		AND (?='' OR o.kind=?) AND (?='' OR o.state=?)
		AND (?='' OR LOCATE(?,o.name)>0 OR BIN_TO_UUID(o.id)=LOWER(?))
		ORDER BY o.id LIMIT ?`, system, filter.IncludeArchived, anchor.After[:], search, dbx.NullableID(parent), dbx.NullableID(base), base[:],
		system, filter.IncludeArchived, filter.Kind, filter.Kind, filter.State, filter.State, filter.Search, filter.Search, filter.Search, pageSize+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	out.Data = []DirectoryNode{}
	for rows.Next() {
		var n DirectoryNode
		if err := rows.Scan(&n.ID, &n.Parent, &n.Kind, &n.Name, &n.State, &n.Version, &n.HasChildren); err != nil {
			return out, err
		}
		out.Data = append(out.Data, n)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	rows.Close()
	if len(out.Data) > pageSize {
		out.Data = out.Data[:pageSize]
		anchor.After = out.Data[pageSize-1].ID
		out.Next, err = p.sealPageCursor(scope, anchor)
		if err != nil {
			return out, err
		}
	}
	return out, tx.Commit()
}

func (p *Service) DirectoryPath(ctx context.Context, a session.Actor, id uuid.UUID) ([]DirectoryNode, error) {
	return p.readDirectoryPath(ctx, a, id, false)
}

func (p *Service) SystemDirectoryPath(ctx context.Context, a session.Actor, id uuid.UUID) ([]DirectoryNode, error) {
	return p.readDirectoryPath(ctx, a, id, true)
}

func (p *Service) readDirectoryPath(ctx context.Context, a session.Actor, id uuid.UUID, system bool) ([]DirectoryNode, error) {
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	base, err := directoryBase(ctx, tx, a, system)
	if err != nil {
		return nil, err
	}
	path, err := directoryPath(ctx, tx, base, id, system)
	if err != nil {
		return nil, err
	}
	out := make([]DirectoryNode, len(path))
	for i, org := range path {
		out[i].Organization = org
		if i < len(path)-1 {
			out[i].HasChildren = true
		} else if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM organization WHERE parent_id=? AND (state='active' OR ?))`,
			id[:], system).Scan(&out[i].HasChildren); err != nil {
			return nil, err
		}
	}
	return out, tx.Commit()
}

func directoryBase(ctx context.Context, tx *sql.Tx, a session.Actor, system bool) (uuid.UUID, error) {
	var base uuid.UUID
	if err := session.LockActor(ctx, tx, a); err != nil {
		return base, err
	}
	if a.System {
		return base, nil
	}
	if system {
		return base, authenticator.ErrForbidden
	}
	err := tx.QueryRowContext(ctx, "SELECT home_base_id FROM account WHERE id=?", a.ID[:]).Scan(&base)
	if err == nil && base == uuid.Nil {
		return base, authenticator.ErrForbidden
	}
	return base, err
}

func directoryPath(ctx context.Context, tx *sql.Tx, base, id uuid.UUID, system bool) ([]organization.Organization, error) {
	path, err := organization.Hierarchy(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if base != uuid.Nil && path[0].ID != base {
		return nil, authenticator.ErrForbidden
	}
	for _, org := range path {
		if !system && org.State != "active" {
			return nil, authenticator.ErrMissing
		}
	}
	return path, nil
}
