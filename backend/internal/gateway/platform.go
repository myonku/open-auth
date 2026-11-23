package gateway

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/config"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type platformRoutes struct {
	oidcRoutes
	platform *authenticator.Platform
}

func RegisterPlatform(mux *http.ServeMux, settings config.Settings, e *engine.Service, gate *authenticator.Gate, p *authenticator.Platform, budget time.Duration) {
	g := platformRoutes{oidcRoutes: newOIDCRoutes(settings.OIDC.Issuer, e, gate), platform: p}
	register := func(pattern string, h http.HandlerFunc) { mux.HandleFunc(pattern, requestContext(budget, h)) }
	const api = "/v1"
	register("GET /platform/login", func(w http.ResponseWriter, r *http.Request) {
		returnPath := r.URL.Query().Get("return")
		if returnPath == "" {
			returnPath = "/account"
		}
		switch returnPath {
		case "/account", "/organizations", "/approvals", "/applications":
		default:
			apiError(w, http.StatusBadRequest, "INVALID_RETURN_PATH")
			return
		}
		flow, err := p.StartLogin(r.Context(), returnPath)
		if err != nil {
			managementError(w, err)
			return
		}
		g.setCookie(w, "platform_flow", flow.Cookie, 600)
		q := url.Values{"client_id": {settings.OIDC.PlatformClientID}, "redirect_uri": {settings.OIDC.PlatformRedirect}, "response_type": {"code"},
			"scope": {"openid"}, "state": {flow.State}, "nonce": {flow.Nonce}, "code_challenge": {flow.Challenge}, "code_challenge_method": {"S256"}}
		http.Redirect(w, r, g.prefix+"/oidc/authorize?"+q.Encode(), http.StatusSeeOther)
	})
	callback, _ := url.Parse(settings.OIDC.PlatformRedirect)
	register("GET "+callback.Path, func(w http.ResponseWriter, r *http.Request) {
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || !validForm(q, "state", "code") {
			managementError(w, engine.ErrInput)
			return
		}
		flow, err := p.ConsumeLogin(r.Context(), g.cookie(r, "platform_flow"), q.Get("state"), q.Get("code"))
		if err != nil {
			managementError(w, err)
			return
		}
		g.setCookie(w, "platform_flow", "", -1)
		result, err := g.exchangeResult(r.Context(), flow.Request)
		if err != nil {
			managementError(w, err)
			return
		}
		session, err := p.StartSession(r.Context(), flow, result)
		if err != nil {
			managementError(w, err)
			return
		}
		age := max(1, int(time.Until(session.Expires).Seconds()))
		g.setCookie(w, "management", session.Cookie, age)
		g.csrfCookie(w, session.CSRF, age)
		http.Redirect(w, r, flow.ReturnPath, http.StatusSeeOther)
	})
	register("POST "+api+"/platform/logout", g.protected(true, func(w http.ResponseWriter, r *http.Request, a authenticator.Actor) {
		if err := p.Logout(r.Context(), a); err != nil {
			managementError(w, err)
			return
		}
		g.setCookie(w, "management", "", -1)
		g.setCookie(w, "sso", "", -1)
		g.csrfCookie(w, "", -1)
		w.WriteHeader(http.StatusNoContent)
	}))
	register("GET "+api+"/management/me", g.protected(false, func(w http.ResponseWriter, r *http.Request, a authenticator.Actor) {
		respond(w, p.Me, r.Context(), a)
	}))
	register("GET "+api+"/management/directory", g.protected(false, func(w http.ResponseWriter, r *http.Request, a authenticator.Actor) {
		respond(w, p.BaseDirectory, r.Context(), a)
	}))
	register("GET "+api+"/management/organizations", g.protected(false, func(w http.ResponseWriter, r *http.Request, a authenticator.Actor) {
		org, err := queryID(r, "acting_org_id")
		if err != nil {
			managementError(w, err)
			return
		}
		respond(w, func(ctx context.Context, a authenticator.Actor) ([]authenticator.Organization, error) {
			return p.Organizations(ctx, a, org)
		}, r.Context(), a)
	}))
	register("GET "+api+"/management/accounts", g.protected(false, func(w http.ResponseWriter, r *http.Request, a authenticator.Actor) {
		org, err := queryID(r, "acting_org_id")
		if err != nil {
			managementError(w, err)
			return
		}
		out, err := p.MemberPage(r.Context(), a, org, r.URL.Query().Get("cursor"))
		reply(w, out, err, http.StatusOK)
	}))
	register("GET "+api+"/management/duties", g.protected(false, func(w http.ResponseWriter, r *http.Request, a authenticator.Actor) {
		org, err := queryID(r, "acting_org_id")
		if err == nil {
			err = p.CheckOrganizationAccess(r.Context(), a, org)
		}
		if err != nil {
			managementError(w, err)
			return
		}
		out, err := p.ReadDuty(r.Context(), a, org)
		reply(w, out, err, http.StatusOK)
	}))
	register("GET "+api+"/management/requests", g.protected(false, func(w http.ResponseWriter, r *http.Request, a authenticator.Actor) {
		org, err := queryID(r, "acting_org_id")
		if err != nil {
			managementError(w, err)
			return
		}
		out, err := p.Requests(r.Context(), a, org)
		reply(w, out, err, http.StatusOK)
	}))
	register("GET "+api+"/management/registrations", g.protected(false, func(w http.ResponseWriter, r *http.Request, a authenticator.Actor) {
		org, err := queryID(r, "acting_org_id")
		if err != nil {
			managementError(w, err)
			return
		}
		out, err := p.LookupRegistration(r.Context(), a, org)
		reply(w, out, err, http.StatusOK)
	}))
	register("GET "+api+"/management/registrations/{id}/sources", g.protected(false, func(w http.ResponseWriter, r *http.Request, a authenticator.Actor) {
		org, err := queryID(r, "acting_org_id")
		if err == nil {
			err = p.CheckOrganizationAccess(r.Context(), a, org)
		}
		id, idErr := uuid.Parse(r.PathValue("id"))
		if err != nil || idErr != nil {
			managementError(w, errors.Join(err, engine.ErrInput))
			return
		}
		out, err := p.Sources(r.Context(), a, org, id)
		reply(w, out, err, http.StatusOK)
	}))
	register("GET "+api+"/management/operations/by-key/{key}", g.protected(false, func(w http.ResponseWriter, r *http.Request, a authenticator.Actor) {
		out, err := p.OperationByKey(r.Context(), a, r.PathValue("key"))
		reply(w, out, err, http.StatusOK)
	}))
	register("GET "+api+"/management/operations/{id}", g.protected(false, func(w http.ResponseWriter, r *http.Request, a authenticator.Actor) {
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil {
			managementError(w, engine.ErrInput)
			return
		}
		out, err := p.Operation(r.Context(), a, id)
		reply(w, out, err, http.StatusOK)
	}))
	register("POST "+api+"/management/accounts", writePlatform(g, p.CreateAccount))
	register("POST "+api+"/management/organizations", writePlatform(g, p.CreateOrganization))
	register("POST "+api+"/management/membership-requests", writePlatform(g, p.RequestMembership))
	register("POST "+api+"/management/duties", writePlatform(g, p.ChangeDuty))
	register("POST "+api+"/management/memberships", writePlatform(g, p.ChangeMembership))
	register("POST "+api+"/management/organizations/{id}", writePlatformID(g, p.ChangeOrganization))
	register("POST "+api+"/application/admissions/renew", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Reference string `json:"admission_ref"`
		}
		if !readJSON(w, r, &in) {
			managementError(w, engine.ErrInput)
			return
		}
		out, err := gate.Renew(r.Context(), bearer(r), in.Reference)
		switch {
		case errors.Is(err, authenticator.ErrAppCredential):
			apiError(w, http.StatusUnauthorized, "APP_CREDENTIAL_INVALID")
		case errors.Is(err, engine.ErrGrant):
			apiError(w, http.StatusForbidden, "ACCESS_DENIED")
		default:
			reply(w, out, err, http.StatusOK)
		}
	})
	register("POST "+api+"/management/requests/{id}/decisions", writePlatformID(g, p.Decide))
	register("POST "+api+"/management/accounts/{id}/status", writePlatformID(g, p.ChangeStatus))
	register("POST "+api+"/management/accounts/{id}/credential-actions", writePlatformID(g, p.IssueCredential))
	register("POST "+api+"/management/registrations", writePlatform(g, p.RegisterApplication))
	register("POST "+api+"/management/grants", writePlatform(g, p.Grant))
	register("POST "+api+"/management/grants/{id}/revoke", writePlatformID(g, p.RevokeGrant))
	register("POST "+api+"/credentials/password", writePlatform(g, p.ChangePassword))
	register("POST "+api+"/credentials/email-verifications", writePlatform(g, p.StartEmail))
	register("POST "+api+"/credentials/email-binding", writePlatform(g, p.SetEmail))
	type profile struct {
		Display string `json:"display_name"`
		Phone   string `json:"phone"`
		Version uint64 `json:"expected_version,string"`
	}
	register("POST "+api+"/management/me/profile", writePlatform(g, func(ctx context.Context, a authenticator.Actor, key string, in profile) (authenticator.Result, error) {
		return p.UpdateProfile(ctx, a, key, strings.TrimSpace(in.Display), strings.TrimSpace(in.Phone), in.Version)
	}))
	register("GET "+api+"/registration/organizations", func(w http.ResponseWriter, r *http.Request) {
		out, err := p.OpenRegistration(r.Context())
		reply(w, out, err, http.StatusOK)
	})
	register("POST "+api+"/registration/email-verifications", publicWrite(g, func(ctx context.Context, key string, in struct {
		Email string `json:"email"`
	}) (authenticator.Result, error) {
		return p.StartEmail(ctx, authenticator.Actor{}, key, authenticator.EmailRequest{Email: in.Email})
	}, http.StatusAccepted))
	register("POST "+api+"/registration/requests/status", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Code string `json:"verification_code"`
		}
		if r.Header.Get("Origin") != g.origin {
			managementError(w, authenticator.ErrForbidden)
			return
		}
		if !readJSON(w, r, &in) {
			managementError(w, engine.ErrInput)
			return
		}
		out, err := p.RegistrationResult(r.Context(), in.Code)
		reply(w, out, err, http.StatusOK)
	})
	register("POST "+api+"/registration/requests/withdraw", publicWrite(g, func(ctx context.Context, key string, in struct {
		Code string `json:"verification_code"`
	}) (authenticator.Result, error) { return p.WithdrawRegistration(ctx, in.Code, key) }, http.StatusOK))
	register("POST "+api+"/registration/requests", publicWrite(g, func(ctx context.Context, key string, in authenticator.Registration) (authenticator.Result, error) {
		out, err := p.Register(ctx, key, in)
		if errors.Is(err, authenticator.ErrConflict) {
			return authenticator.Result{State: "accepted"}, nil
		}
		return out, err
	}, http.StatusAccepted))
	register("POST "+api+"/credentials/recovery", publicWrite(g, func(ctx context.Context, key string, in struct {
		Email string `json:"email"`
	}) (map[string]string, error) {
		err := p.RecoverByEmail(ctx, in.Email, key)
		return map[string]string{"state": "accepted"}, err
	}, http.StatusAccepted))
	register("POST "+api+"/credentials/email-actions/redeem", publicWrite(g, func(ctx context.Context, key string, in struct {
		Code string `json:"action_code"`
	}) (authenticator.Result, error) {
		return p.RedeemEmailChange(ctx, in.Code, key)
	}, http.StatusOK))
	register("POST "+api+"/credentials/actions/redeem", publicWrite(g, func(ctx context.Context, key string, in struct {
		Code     string `json:"action_code"`
		Password string `json:"new_password"`
	}) (authenticator.Result, error) {
		return p.Redeem(ctx, in.Code, in.Password, key)
	}, http.StatusOK))
}

func (g platformRoutes) csrfCookie(w http.ResponseWriter, token string, age int) {
	http.SetCookie(w, &http.Cookie{Name: g.cookieName("csrf"), Value: token, Path: "/", Secure: g.secure, SameSite: http.SameSiteLaxMode, MaxAge: age})
}

func (g platformRoutes) protected(write bool, h func(http.ResponseWriter, *http.Request, authenticator.Actor)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if write && r.Header.Get("Origin") != g.origin {
			managementError(w, authenticator.ErrForbidden)
			return
		}
		a, err := g.platform.Authenticate(r.Context(), g.cookie(r, "management"), r.Header.Get("X-CSRF-Token"), write)
		if err != nil {
			managementError(w, err)
			return
		}
		h(w, r, a)
	}
}

func writePlatform[T any](g platformRoutes, run func(context.Context, authenticator.Actor, string, T) (authenticator.Result, error)) http.HandlerFunc {
	return g.protected(true, func(w http.ResponseWriter, r *http.Request, a authenticator.Actor) {
		var in T
		if !readJSON(w, r, &in) {
			managementError(w, engine.ErrInput)
			return
		}
		result, err := run(r.Context(), a, r.Header.Get("Idempotency-Key"), in)
		reply(w, result, err, http.StatusOK)
	})
}

func writePlatformID[T any](g platformRoutes, run func(context.Context, authenticator.Actor, uuid.UUID, string, T) (authenticator.Result, error)) http.HandlerFunc {
	return g.protected(true, func(w http.ResponseWriter, r *http.Request, a authenticator.Actor) {
		id, err := uuid.Parse(r.PathValue("id"))
		var in T
		if err != nil || !readJSON(w, r, &in) {
			managementError(w, engine.ErrInput)
			return
		}
		result, err := run(r.Context(), a, id, r.Header.Get("Idempotency-Key"), in)
		reply(w, result, err, http.StatusOK)
	})
}

func publicWrite[T, R any](g platformRoutes, run func(context.Context, string, T) (R, error), status int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != g.origin {
			managementError(w, authenticator.ErrForbidden)
			return
		}
		var in T
		if !readJSON(w, r, &in) {
			managementError(w, engine.ErrInput)
			return
		}
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if err := g.platform.LimitPublic(r.Context(), host, r.URL.Path); err != nil {
			managementError(w, err)
			return
		}
		out, err := run(r.Context(), r.Header.Get("Idempotency-Key"), in)
		reply(w, out, err, status)
	}
}

func readJSON(w http.ResponseWriter, r *http.Request, value any) bool {
	ct, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || ct != "application/json" || r.URL.RawQuery != "" {
		return false
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
	return err == nil && strings.HasPrefix(strings.TrimSpace(string(data)), "{") && json.Unmarshal(data, value, json.RejectUnknownMembers(true)) == nil
}

func queryID(r *http.Request, key string) (uuid.UUID, error) {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return uuid.Nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, engine.ErrInput
	}
	return id, nil
}

func respond[T any](w http.ResponseWriter, query func(context.Context, authenticator.Actor) (T, error), ctx context.Context, a authenticator.Actor) {
	out, err := query(ctx, a)
	reply(w, out, err, http.StatusOK)
}

func reply(w http.ResponseWriter, value any, err error, status int) {
	if err != nil {
		managementError(w, err)
		return
	}
	jsonResponse(w, status, value)
}

func managementError(w http.ResponseWriter, err error) {
	status, code := http.StatusServiceUnavailable, "DEPENDENCY_UNAVAILABLE"
	switch {
	case errors.Is(err, authenticator.ErrForbidden):
		status, code = http.StatusForbidden, "ACCESS_DENIED"
	case errors.Is(err, authenticator.ErrSession):
		status, code = http.StatusUnauthorized, "SESSION_REQUIRED"
	case errors.Is(err, engine.ErrInput):
		status, code = http.StatusBadRequest, "INVALID_REQUEST"
	case errors.Is(err, engine.ErrGrant):
		status, code = http.StatusBadRequest, "INVALID_OR_EXPIRED"
	case errors.Is(err, authenticator.ErrMissing):
		status, code = http.StatusNotFound, "NOT_FOUND"
	case errors.Is(err, authenticator.ErrLastDuty):
		status, code = http.StatusConflict, "LAST_ADMINISTRATOR"
	case errors.Is(err, authenticator.ErrConflict):
		status, code = http.StatusConflict, "CONFLICT"
	case errors.Is(err, engine.ErrRateLimit):
		status, code = http.StatusTooManyRequests, "RATE_LIMITED"
		w.Header().Set("Retry-After", "60")
	}
	apiError(w, status, code)
}

func requestContext(budget time.Duration, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := uuid.New()
		ctx, cancel := context.WithTimeout(dbx.WithRequestID(r.Context(), id), budget)
		defer cancel()
		w.Header().Set("X-Request-ID", id.String())
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		h(w, r.WithContext(ctx))
	}
}
