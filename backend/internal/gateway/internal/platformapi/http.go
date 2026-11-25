package platformapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
	"open-auth/internal/gateway/internal/httpx"
)

func (g routes) protected(write bool, h func(http.ResponseWriter, *http.Request, session.Actor)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w = httpx.Audited(w, r, func(ctx context.Context, status int, code string) error {
			return g.platform.AuditResponse(ctx, r.Pattern, status, code)
		}, httpx.BusinessError)
		if write && r.Header.Get("Origin") != g.protocol.Origin {
			httpx.BusinessError(w, authenticator.ErrForbidden)
			return
		}
		a, err := g.platform.Sessions.Authenticate(r.Context(), g.cookies.Get(r, "management"), r.Header.Get("X-CSRF-Token"), write)
		audit := dbx.RequestAudit(r.Context())
		if org, parseErr := httpx.QueryID(r, "acting_org_id"); parseErr == nil {
			audit.ActingOrg, audit.ScopeOrg = org, org
		}
		if id, parseErr := uuid.Parse(r.PathValue("id")); parseErr == nil {
			switch {
			case strings.HasPrefix(r.URL.Path, api+"/management/registrations/"):
				audit.Registration = id
			case strings.HasPrefix(r.URL.Path, api+"/management/accounts/"):
				audit.Subject = id
			}
		}
		if strings.HasPrefix(r.URL.Path, api+"/profile") || strings.HasPrefix(r.URL.Path, api+"/management/me") {
			audit.Subject = audit.Actor
		}
		if err != nil {
			httpx.BusinessError(w, err)
			return
		}
		h(w, r, a)
	}
}

func writePlatform[T any](g routes, run func(context.Context, session.Actor, string, T) (operation.Result, error)) http.HandlerFunc {
	return g.protected(true, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		var in T
		if !httpx.ReadJSON(w, r, &in) {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		result, err := run(r.Context(), a, r.Header.Get("Idempotency-Key"), in)
		reply(w, result, err, http.StatusOK)
	})
}

func writePlatformID[T any](g routes, run func(context.Context, session.Actor, uuid.UUID, string, T) (operation.Result, error)) http.HandlerFunc {
	return g.protected(true, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		id, err := uuid.Parse(r.PathValue("id"))
		var in T
		if err != nil || !httpx.ReadJSON(w, r, &in) {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		result, err := run(r.Context(), a, id, r.Header.Get("Idempotency-Key"), in)
		reply(w, result, err, http.StatusOK)
	})
}

func publicWrite[T, R any](g routes, run func(context.Context, string, T) (R, error), status int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w = httpx.Audited(w, r, func(ctx context.Context, responseStatus int, code string) error {
			return g.platform.AuditResponse(ctx, r.Pattern, responseStatus, code)
		}, httpx.BusinessError)
		if r.Header.Get("Origin") != g.protocol.Origin {
			httpx.BusinessError(w, authenticator.ErrForbidden)
			return
		}
		var in T
		if !httpx.ReadJSON(w, r, &in) {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		if err := g.platform.Credentials.LimitPublic(r.Context(), httpx.ClientIP(r), r.URL.Path); err != nil {
			httpx.BusinessError(w, err)
			return
		}
		out, err := run(r.Context(), r.Header.Get("Idempotency-Key"), in)
		reply(w, out, err, status)
	}
}

func respond[T any](w http.ResponseWriter, query func(context.Context, session.Actor) (T, error), ctx context.Context, a session.Actor) {
	out, err := query(ctx, a)
	reply(w, out, err, http.StatusOK)
}

func reply(w http.ResponseWriter, value any, err error, status int) {
	if err != nil {
		httpx.BusinessError(w, err)
		return
	}
	httpx.JSON(w, status, value)
}
