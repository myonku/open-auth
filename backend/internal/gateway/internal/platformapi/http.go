package platformapi

import (
	"context"
	"net"
	"net/http"
	"open-auth/internal/authenticator"

	"github.com/google/uuid"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/engine"
	"open-auth/internal/gateway/internal/httpx"
)

func (g routes) protected(write bool, h func(http.ResponseWriter, *http.Request, session.Actor)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if write && r.Header.Get("Origin") != g.protocol.Origin {
			httpx.BusinessError(w, authenticator.ErrForbidden)
			return
		}
		a, err := g.platform.Sessions.Authenticate(r.Context(), g.cookies.Get(r, "management"), r.Header.Get("X-CSRF-Token"), write)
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
		if r.Header.Get("Origin") != g.protocol.Origin {
			httpx.BusinessError(w, authenticator.ErrForbidden)
			return
		}
		var in T
		if !httpx.ReadJSON(w, r, &in) {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if err := g.platform.Credentials.LimitPublic(r.Context(), host, r.URL.Path); err != nil {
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
