package platform

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json/v2"
	"strings"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type MembersPage struct {
	Data []Member `json:"data"`
	Next string   `json:"next_cursor,omitempty"`
}

type memberCursor struct {
	After uuid.UUID `json:"after"`
	Until int64     `json:"until"`
}

func (p *Service) MemberPage(ctx context.Context, a session.Actor, org uuid.UUID, cursor, search string, export bool) (MembersPage, error) {
	var page MembersPage
	search = strings.TrimSpace(search)
	if len([]rune(search)) > 160 {
		return page, engine.ErrInput
	}
	scope := "member-cursor/" + a.ID.String() + "/" + org.String()
	if search != "" || export {
		scope += "/" + search
		if export {
			scope += "/csv"
		} else {
			scope += "/json"
		}
	}
	anchor := memberCursor{Until: time.Now().Add(15 * time.Minute).Unix()}
	if cursor != "" {
		if len(cursor) > 512 {
			return page, engine.ErrInput
		}
		sealed, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			return page, engine.ErrInput
		}
		data, err := p.cipher.Open(scope, sealed)
		if err != nil || json.Unmarshal([]byte(data), &anchor) != nil || anchor.Until <= time.Now().Unix() {
			return page, engine.ErrInput
		}
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if err := checkAuditScope(ctx, tx, a, org); err != nil {
		return page, err
	}
	rows, err := members(ctx, tx, a, org, anchor.After, search)
	if err != nil {
		return page, err
	}
	const size = 50
	if len(rows) > size {
		anchor.After = rows[size-1].ID
		raw, err := json.Marshal(anchor)
		if err != nil {
			return page, err
		}
		sealed, err := p.cipher.Seal(scope, string(raw))
		if err != nil {
			return page, err
		}
		page.Next = base64.RawURLEncoding.EncodeToString(sealed)
		rows = rows[:size]
	}
	page.Data = rows
	action := "members_query"
	if export {
		action = "members_export"
	}
	if err := dbx.AuditRead(ctx, tx, a.ID, org, uuid.Nil, uuid.Nil, action); err != nil {
		return page, err
	}
	return page, tx.Commit()
}

func members(ctx context.Context, tx *sql.Tx, a session.Actor, org, after uuid.UUID, search string) ([]Member, error) {
	rows, err := tx.QueryContext(ctx, `SELECT a.id,a.login_name,a.display_name,a.state,a.frozen,a.version,m.id FROM account a
		LEFT JOIN membership m ON m.account_id=a.id AND m.org_id=? AND m.live_slot=1
		WHERE a.id>? AND ((? AND ?=0x00000000000000000000000000000000) OR m.id IS NOT NULL)
		AND (?='' OR LOCATE(?,a.display_name)>0 OR LOCATE(LOWER(?),a.login_name)>0 OR BIN_TO_UUID(a.id)=LOWER(?))
		ORDER BY a.id LIMIT 51`, org[:], after[:], a.System, org[:], search, search, search, search)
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
