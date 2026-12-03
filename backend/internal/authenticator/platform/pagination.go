package platform

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json/v2"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type Page[T any] struct {
	Data []T    `json:"data"`
	Next string `json:"next_cursor,omitempty"`
}

type MembersPage = Page[Member]

type pageCursor struct {
	After uuid.UUID `json:"after"`
	Until int64     `json:"until"`
	Side  string    `json:"side,omitempty"`
	At    time.Time `json:"at,omitzero"`
}

const pageSize = 50

type MemberFilter struct {
	Search, State, Frozen, Kind string
}

func enumFilter(value string, allowed ...string) bool {
	return value == "" || slices.Contains(allowed, value)
}

func (p *Service) MemberPage(ctx context.Context, a session.Actor, org uuid.UUID, cursor string, filter MemberFilter, export bool) (Page[Member], error) {
	var page Page[Member]
	filter.Search = strings.TrimSpace(filter.Search)
	if len([]rune(filter.Search)) > 160 || !enumFilter(filter.State, "pending", "active", "disabled") ||
		!enumFilter(filter.Frozen, "true", "false") || !enumFilter(filter.Kind, "standard", "cross_base") ||
		(filter.Kind != "" && (!a.System || org != uuid.Nil)) {
		return page, engine.ErrInput
	}
	format := "json"
	if export {
		format = "csv"
	}
	values := url.Values{"q": {filter.Search}, "state": {filter.State}, "frozen": {filter.Frozen}, "kind": {filter.Kind}, "format": {format}}
	scope := "member-page/" + a.ID.String() + "/" + org.String() + "?" + values.Encode()
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if err := checkAuditScope(ctx, tx, a, org); err != nil {
		return page, err
	}
	anchor, err := p.parsePageCursor(scope, cursor)
	if err != nil {
		return page, err
	}
	rows, err := members(ctx, tx, a, org, anchor.After, filter, uuid.Nil, !export)
	if err != nil {
		return page, err
	}
	if len(rows) > pageSize {
		anchor.After = rows[pageSize-1].ID
		page.Next, err = p.sealPageCursor(scope, anchor)
		if err != nil {
			return page, err
		}
		rows = rows[:pageSize]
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

func (p *Service) parsePageCursor(scope, cursor string) (pageCursor, error) {
	now := time.Now()
	anchor := pageCursor{Until: now.Add(15 * time.Minute).Unix()}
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

func (p *Service) sealPageCursor(scope string, anchor pageCursor) (string, error) {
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

func members(ctx context.Context, tx *sql.Tx, a session.Actor, org, after uuid.UUID, filter MemberFilter, exact uuid.UUID, contacts bool) ([]Member, error) {
	id := dbx.NullableID(exact)
	projection := "'', '', ''"
	joins := `LEFT JOIN login_identifier i ON i.account_id=a.id AND i.active_slot=2`
	if contacts {
		projection = `COALESCE(i.name,''),COALESCE(a.phone,''),COALESCE(e.display_email,'')`
		joins += ` LEFT JOIN email_claim e ON e.bound_account_id=a.id`
	} else if exact != uuid.Nil && a.System && org == uuid.Nil {
		projection = `IF(a.kind='cross_base',COALESCE(i.name,''),''),'',''`
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.id,a.login_name,a.display_name,a.state,a.frozen,a.version,m.id,a.kind,`+projection+` FROM account a
		LEFT JOIN membership m ON m.account_id=a.id AND m.org_id=? AND m.live_slot=1 `+joins+`
		WHERE a.id>? AND ((? AND ?=0x00000000000000000000000000000000) OR m.id IS NOT NULL)
		AND (? IS NULL OR a.id=?) AND (?='' OR LOCATE(?,a.display_name)>0 OR LOCATE(LOWER(?),a.login_name)>0
			OR LOCATE(LOWER(?),i.name)>0 OR BIN_TO_UUID(a.id)=LOWER(?))
		AND (?='' OR a.state=?) AND (?='' OR a.frozen=(?='true')) AND (?='' OR a.kind=?)
		ORDER BY a.id LIMIT ?`, org[:], after[:], a.System, org[:], id, id,
		filter.Search, filter.Search, filter.Search, filter.Search, filter.Search, filter.State, filter.State, filter.Frozen, filter.Frozen, filter.Kind, filter.Kind, pageSize+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.ID, &m.Login, &m.Display, &m.State, &m.Frozen, &m.Version, &m.Membership, &m.Kind, &m.Alias, &m.Phone, &m.Email); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
