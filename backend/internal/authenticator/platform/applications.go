package platform

import (
	"context"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/application"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/engine"
)

func (p *Service) RegistrationPage(ctx context.Context, a session.Actor, base uuid.UUID, cursor, state string) (Page[application.ApplicationView], error) {
	var page Page[application.ApplicationView]
	if !a.System {
		return page, authenticator.ErrForbidden
	}
	if !enumFilter(state, "provisioning", "active", "paused", "closed") {
		return page, engine.ErrInput
	}
	scope := "registration-page/" + a.ID.String() + "/" + base.String() + "/" + state
	anchor, err := p.parsePageCursor(scope, cursor)
	if err != nil {
		return page, err
	}
	page.Data, err = p.Applications.FilterRegistrations(ctx, a, anchor.After, base, state, pageSize+1)
	if err != nil {
		return page, err
	}
	if len(page.Data) > pageSize {
		page.Data = page.Data[:pageSize]
		anchor.After = page.Data[pageSize-1].ID
		page.Next, err = p.sealPageCursor(scope, anchor)
	}
	return page, err
}
