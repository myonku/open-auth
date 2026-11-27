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

const memberPageSize = 50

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
	anchor, err := p.parseMemberCursor(scope, cursor)
	if err != nil {
		return page, err
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if err := checkAuditScope(ctx, tx, a, org); err != nil {
		return page, err
	}
	rows, err := members(ctx, tx, a, org, anchor.After, search, uuid.Nil)
	if err != nil {
		return page, err
	}
	if len(rows) > memberPageSize {
		anchor.After = rows[memberPageSize-1].ID
		page.Next, err = p.sealMemberCursor(scope, anchor)
		if err != nil {
			return page, err
		}
		rows = rows[:memberPageSize]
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

func (p *Service) parseMemberCursor(scope, cursor string) (memberCursor, error) {
	now := time.Now()
	anchor := memberCursor{Until: now.Add(15 * time.Minute).Unix()}
	if cursor == "" {
		return anchor, nil
	}
	if len(cursor) > 512 {
		return anchor, engine.ErrInput
	}
	sealed, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return anchor, engine.ErrInput
	}
	data, err := p.cipher.Open(scope, sealed)
	if err != nil || json.Unmarshal([]byte(data), &anchor) != nil || anchor.Until <= now.Unix() {
		return anchor, engine.ErrInput
	}
	return anchor, nil
}

func (p *Service) sealMemberCursor(scope string, anchor memberCursor) (string, error) {
	raw, err := json.Marshal(anchor)
	if err != nil {
		return "", err
	}
	sealed, err := p.cipher.Seal(scope, string(raw))
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

func members(ctx context.Context, tx *sql.Tx, a session.Actor, org, after uuid.UUID, search string, exact uuid.UUID) ([]Member, error) {
	id := dbx.NullableID(exact)
	rows, err := tx.QueryContext(ctx, `SELECT a.id,a.login_name,a.display_name,a.state,a.frozen,a.version,m.id,a.kind FROM account a
		LEFT JOIN membership m ON m.account_id=a.id AND m.org_id=? AND m.live_slot=1
		WHERE a.id>? AND ((? AND ?=0x00000000000000000000000000000000) OR m.id IS NOT NULL)
		AND (? IS NULL OR a.id=?) AND (?='' OR LOCATE(?,a.display_name)>0 OR LOCATE(LOWER(?),a.login_name)>0 OR BIN_TO_UUID(a.id)=LOWER(?))
		ORDER BY a.id LIMIT ?`, org[:], after[:], a.System, org[:], id, id, search, search, search, search, memberPageSize+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.ID, &m.Login, &m.Display, &m.State, &m.Frozen, &m.Version, &m.Membership, &m.Kind); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
