package oidc

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/access"
	"open-auth/internal/authenticator/application"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/config"
	"open-auth/internal/engine"
	"open-auth/internal/gateway/internal/httpx"
	"open-auth/internal/gateway/webui"
)

type Routes struct {
	Origin, Prefix string
	issuer         string
	engine         *engine.Service
	gate           *access.Gate
	tokens         engine.TokenExchange
	issuance       access.IssuanceGate
	cookies        httpx.Cookies
	pages          *webui.Pages
	apps           *application.Service
	sessions       *session.Service
}

func New(issuer string, e *engine.Service, gate *access.Gate, apps *application.Service, sessions *session.Service, pages *webui.Pages) *Routes {
	u, _ := url.Parse(issuer)
	return &Routes{Origin: u.Scheme + "://" + u.Host, Prefix: strings.TrimSuffix(u.Path, "/"), issuer: issuer, engine: e, gate: gate, tokens: e, issuance: gate,
		cookies: httpx.Cookies{Secure: u.Scheme == "https"}, pages: pages, apps: apps, sessions: sessions}
}

func (g *Routes) Register(mux *http.ServeMux, budget time.Duration) {
	register := func(method, path string, handler http.HandlerFunc) {
		mux.HandleFunc(method+" "+path, httpx.WithRequest(budget, handler))
	}
	audited := func(action string, h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w = httpx.Audited(w, r, func(ctx context.Context, status int, code string) error {
				return g.apps.AuditResponse(ctx, action, status, code)
			}, protocolError)
			h(w, r)
		}
	}
	register("GET", g.Prefix+"/.well-known/openid-configuration", g.discovery)
	register("GET", g.Prefix+"/oidc/jwks", g.jwks)
	register("GET", g.Prefix+"/oidc/authorize", audited("oidc_authorize", g.authorize))
	register("GET", g.Prefix+"/oidc/interaction/logo", g.logo)
	register("POST", g.Prefix+"/oidc/login", audited("oidc_login", g.login))
	register("POST", g.Prefix+"/oidc/token", audited("oidc_token", g.token))
	register("GET", g.Prefix+"/oidc/userinfo", audited("oidc_userinfo", g.userInfo))
	register("GET", g.Prefix+"/oidc/logout", g.logoutPage)
	register("POST", g.Prefix+"/oidc/logout", audited("oidc_logout", g.logout))
}

func (g Routes) discovery(w http.ResponseWriter, _ *http.Request) {
	issuer := strings.TrimSuffix(g.issuer, "/")
	httpx.JSON(w, http.StatusOK, map[string]any{
		"issuer": g.issuer, "authorization_endpoint": issuer + "/oidc/authorize", "token_endpoint": issuer + "/oidc/token",
		"jwks_uri": issuer + "/oidc/jwks", "userinfo_endpoint": issuer + "/oidc/userinfo",
		"response_types_supported": []string{"code"}, "response_modes_supported": []string{"query"},
		"grant_types_supported": []string{"authorization_code", "refresh_token"}, "scopes_supported": []string{"openid"},
		"subject_types_supported": []string{"public"}, "id_token_signing_alg_values_supported": []string{"RS256"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic"}, "code_challenge_methods_supported": []string{"S256"},
	})
}

func (g Routes) jwks(w http.ResponseWriter, r *http.Request) {
	keys, err := g.engine.JWKS(r.Context())
	if err != nil {
		protocolError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	httpx.JSON(w, http.StatusOK, map[string]any{"keys": keys})
}

func (g Routes) authorize(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(r.URL.RawQuery) > 8192 || !httpx.ValidForm(query, "client_id", "redirect_uri", "response_type", "scope", "state",
		"nonce", "code_challenge", "code_challenge_method", "prompt", "response_mode", config.LaunchParameter) ||
		(query.Has(config.LaunchParameter) && query.Get(config.LaunchParameter) == "") ||
		(query.Has("response_mode") && query.Get("response_mode") != "query") {
		protocolError(w, engine.ErrInput)
		return
	}
	proof := engine.LaunchProof{Reference: query.Get(config.LaunchParameter)}
	if proof.Reference != "" {
		actor, err := g.sessions.Authenticate(r.Context(), g.cookies.Get(r, "management"), "", false)
		if err != nil && !errors.Is(err, authenticator.ErrSession) {
			protocolError(w, err)
			return
		}
		proof.ManagementSession = actor.Session
	}
	result, err := g.engine.StartAuthorization(r.Context(), engine.AuthorizationRequest{
		ClientID: query.Get("client_id"), RedirectURI: query.Get("redirect_uri"), ResponseType: query.Get("response_type"),
		Scope: query.Get("scope"), State: query.Get("state"), Nonce: query.Get("nonce"), CodeChallenge: query.Get("code_challenge"),
		ChallengeMethod: query.Get("code_challenge_method"), Prompt: query.Get("prompt"), Launch: proof,
	}, g.cookies.Get(r, "sso"))
	if err != nil {
		protocolError(w, err)
		return
	}
	if result.Redirect != "" {
		http.Redirect(w, r, result.Redirect, http.StatusSeeOther)
		return
	}
	// The interaction is independently bound to the HttpOnly browser cookie.
	g.cookies.Set(w, "interaction", result.Interaction, 600, true)
	logo := ""
	if result.Registration != uuid.Nil {
		logo = g.Prefix + "/oidc/interaction/logo"
	}
	g.pages.Login(w, g.Prefix+"/oidc/login", result.Interaction, logo, false, http.StatusOK)
}

func (g Routes) logo(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	img, err := g.apps.LoginLogo(r.Context(), g.cookies.Get(r, "interaction"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	httpx.WriteImage(w, img)
}

func (g Routes) login(w http.ResponseWriter, r *http.Request) {
	if !httpx.ReadForm(w, r, "interaction", "username", "password") || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != g.Origin) {
		protocolError(w, engine.ErrInput)
		return
	}
	interaction := r.PostForm.Get("interaction")
	if len(interaction) != 43 || subtle.ConstantTimeCompare([]byte(interaction), []byte(g.cookies.Get(r, "interaction"))) != 1 {
		protocolError(w, engine.ErrInput)
		return
	}
	ip := httpx.ClientIP(r)
	result, err := g.engine.Login(r.Context(), interaction, r.PostForm.Get("username"), r.PostForm.Get("password"), ip)
	if errors.Is(err, engine.ErrGrant) {
		logo := ""
		if _, err := g.apps.LoginLogo(r.Context(), interaction); err == nil {
			logo = g.Prefix + "/oidc/interaction/logo"
		}
		httpx.AuditCode(w, "INVALID_GRANT")
		g.pages.Login(w, g.Prefix+"/oidc/login", interaction, logo, true, http.StatusUnauthorized)
		return
	}
	if err != nil {
		protocolError(w, err)
		return
	}
	g.cookies.Set(w, "interaction", "", -1, true)
	g.cookies.Set(w, "sso", result.Session, 43200, true)
	http.Redirect(w, r, result.Redirect, http.StatusSeeOther)
}

func (g Routes) logoutPage(w http.ResponseWriter, r *http.Request) {
	cookie := g.cookies.Get(r, "sso")
	if cookie == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	g.pages.Logout(w, g.Prefix+"/oidc/logout", g.engine.LogoutFormToken(cookie))
}

func (g Routes) logout(w http.ResponseWriter, r *http.Request) {
	cookie := g.cookies.Get(r, "sso")
	if !httpx.ReadForm(w, r, "confirmation") || r.Header.Get("Origin") != g.Origin || !g.engine.CheckLogoutForm(cookie, r.PostForm.Get("confirmation")) {
		protocolError(w, engine.ErrInput)
		return
	}
	if err := g.engine.EndCentralSession(r.Context(), cookie); err != nil {
		protocolError(w, err)
		return
	}
	for _, part := range []string{"sso", "interaction", "management", "platform_flow"} {
		g.cookies.Set(w, part, "", -1, true)
	}
	http.SetCookie(w, &http.Cookie{Name: g.cookies.Name("csrf"), Path: "/", MaxAge: -1, Secure: g.cookies.Secure, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (g Routes) token(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Pragma", "no-cache")
	if !httpx.ReadForm(w, r, "grant_type", "code", "redirect_uri", "code_verifier", "refresh_token") {
		protocolError(w, engine.ErrInput)
		return
	}
	id, secret, ok := r.BasicAuth()
	if !ok || len(r.Header.Values("Authorization")) != 1 {
		protocolError(w, engine.ErrClient)
		return
	}
	id, idErr := url.QueryUnescape(id)
	secret, secretErr := url.QueryUnescape(secret)
	if idErr != nil || secretErr != nil || id == "" || len(id) > 255 || len(secret) > 2048 {
		protocolError(w, engine.ErrClient)
		return
	}
	raw := engine.ExchangeRequest{ClientID: id, ClientSecret: secret, Kind: engine.GrantKind(r.PostForm.Get("grant_type")),
		Code: r.PostForm.Get("code"), RedirectURI: r.PostForm.Get("redirect_uri"), CodeVerifier: r.PostForm.Get("code_verifier"),
		RefreshToken: r.PostForm.Get("refresh_token")}
	switch raw.Kind {
	case engine.AuthorizationCode:
		if raw.Code == "" || raw.RedirectURI == "" || raw.CodeVerifier == "" || r.PostForm.Has("refresh_token") {
			protocolError(w, engine.ErrInput)
			return
		}
	case engine.RefreshToken:
		if raw.RefreshToken == "" || r.PostForm.Has("code") || r.PostForm.Has("redirect_uri") || r.PostForm.Has("code_verifier") {
			protocolError(w, engine.ErrInput)
			return
		}
	default:
		httpx.JSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported_grant_type"})
		return
	}
	result, err := g.tokenResponse(r.Context(), raw)
	if err != nil {
		protocolError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, result)
}

func (g Routes) tokenResponse(ctx context.Context, raw engine.ExchangeRequest) (engine.TokenResponse, error) {
	result, err := g.Exchange(ctx, raw)
	return result.Tokens, err
}

func (g Routes) Exchange(ctx context.Context, raw engine.ExchangeRequest) (engine.ExchangeResult, error) {
	prepared, err := g.tokens.PrepareExchange(ctx, raw)
	if err != nil {
		return engine.ExchangeResult{}, err
	}
	if raw.Kind == engine.RefreshToken {
		if err := g.issuance.CheckRefresh(ctx, raw.RefreshToken, prepared); err != nil {
			// A concurrent exchange may have consumed it after our first prepare.
			// Recheck replay even when the binding is no longer eligible.
			if _, replayErr := g.tokens.PrepareExchange(ctx, raw); replayErr != nil && !errors.Is(replayErr, engine.ErrGrant) {
				return engine.ExchangeResult{}, replayErr
			}
			return engine.ExchangeResult{}, err
		}
	}
	result, err := g.tokens.Exchange(ctx, raw, prepared)
	if err != nil {
		return engine.ExchangeResult{}, err
	}
	if err := g.issuance.FinalizeIssuance(ctx, result); err != nil {
		return engine.ExchangeResult{}, err
	}
	return result, nil
}

func (g Routes) userInfo(w http.ResponseWriter, r *http.Request) {
	subject, err := g.gate.UserInfo(r.Context(), httpx.Bearer(r))
	if errors.Is(err, engine.ErrGrant) {
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		httpx.AuditCode(w, "invalid_token")
		httpx.JSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token"})
		return
	}
	if err != nil {
		protocolError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"sub": subject})
}

func protocolError(w http.ResponseWriter, err error) {
	status, code := http.StatusServiceUnavailable, "temporarily_unavailable"
	switch {
	case errors.Is(err, engine.ErrClient):
		status, code = http.StatusUnauthorized, "invalid_client"
		w.Header().Set("WWW-Authenticate", `Basic realm="OpenAuth"`)
	case errors.Is(err, engine.ErrInput):
		status, code = http.StatusBadRequest, "invalid_request"
	case errors.Is(err, engine.ErrGrant):
		status, code = http.StatusBadRequest, "invalid_grant"
	case errors.Is(err, engine.ErrRateLimit):
		status, code = http.StatusTooManyRequests, "temporarily_unavailable"
	}
	httpx.AuditCode(w, code)
	httpx.JSON(w, status, map[string]string{"error": code})
}
