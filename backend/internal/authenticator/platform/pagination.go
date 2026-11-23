package platform

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/authenticator/session"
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

func (p *Service) MemberPage(ctx context.Context, a session.Actor, org uuid.UUID, cursor string) (MembersPage, error) {
	var page MembersPage
	if err := p.CheckOrganizationAccess(ctx, a, org); err != nil {
		return page, err
	}
	scope := "member-cursor/" + a.ID.String() + "/" + org.String()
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
	rows, err := p.Members(ctx, a, org, anchor.After)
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
	return page, nil
}
