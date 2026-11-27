package platform

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/organization"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
)

type DirectoryNode struct {
	organization.Organization
	HasChildren bool `json:"has_children"`
}

type DirectoryPage struct {
	Data []DirectoryNode `json:"data"`
	Next string          `json:"next_cursor,omitempty"`
}

func (p *Service) DirectoryChildren(ctx context.Context, a session.Actor, parent uuid.UUID, cursor string) (DirectoryPage, error) {
	var out DirectoryPage
	scope := "directory-cursor/" + a.ID.String() + "/" + parent.String()
	anchor, err := p.parseMemberCursor(scope, cursor)
	if err != nil {
		return out, err
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	base, err := directoryBase(ctx, tx, a)
	if err != nil {
		return out, err
	}
	var rows *sql.Rows
	if parent == uuid.Nil {
		rows, err = tx.QueryContext(ctx, directoryNodes+` WHERE o.kind='base' AND o.state='active' AND o.id>?
			AND (? IS NULL OR o.id=?) ORDER BY o.id LIMIT ?`, anchor.After[:], dbx.NullableID(base), base[:], memberPageSize+1)
	} else {
		if _, err := directoryPath(ctx, tx, base, parent); err != nil {
			return out, err
		}
		rows, err = tx.QueryContext(ctx, directoryNodes+` WHERE o.parent_id=? AND o.state='active' AND o.id>? ORDER BY o.id LIMIT ?`,
			parent[:], anchor.After[:], memberPageSize+1)
	}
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
	if len(out.Data) > memberPageSize {
		out.Data = out.Data[:memberPageSize]
		anchor.After = out.Data[memberPageSize-1].ID
		out.Next, err = p.sealMemberCursor(scope, anchor)
		if err != nil {
			return out, err
		}
	}
	return out, tx.Commit()
}

const directoryNodes = `SELECT o.id,o.parent_id,o.kind,o.name,o.state,o.version,
	EXISTS(SELECT 1 FROM organization c WHERE c.parent_id=o.id AND c.state='active') FROM organization o`

func (p *Service) DirectoryPath(ctx context.Context, a session.Actor, id uuid.UUID) ([]DirectoryNode, error) {
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	base, err := directoryBase(ctx, tx, a)
	if err != nil {
		return nil, err
	}
	path, err := directoryPath(ctx, tx, base, id)
	if err != nil {
		return nil, err
	}
	out := make([]DirectoryNode, len(path))
	for i, org := range path {
		out[i].Organization = org
		if i < len(path)-1 {
			out[i].HasChildren = true
		} else if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM organization WHERE parent_id=? AND state='active')`,
			id[:]).Scan(&out[i].HasChildren); err != nil {
			return nil, err
		}
	}
	return out, tx.Commit()
}

func directoryBase(ctx context.Context, tx *sql.Tx, a session.Actor) (uuid.UUID, error) {
	var base uuid.UUID
	if err := session.LockActor(ctx, tx, a); err != nil {
		return base, err
	}
	if a.System {
		return base, nil
	}
	err := tx.QueryRowContext(ctx, "SELECT home_base_id FROM account WHERE id=?", a.ID[:]).Scan(&base)
	return base, err
}

func directoryPath(ctx context.Context, tx *sql.Tx, base, id uuid.UUID) ([]organization.Organization, error) {
	path, err := organization.Hierarchy(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if base != uuid.Nil && path[0].ID != base {
		return nil, authenticator.ErrForbidden
	}
	for _, org := range path {
		if org.State != "active" {
			return nil, authenticator.ErrMissing
		}
	}
	return path, nil
}
