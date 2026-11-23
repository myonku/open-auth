package gateway

import (
	"context"
	"crypto/subtle"
	"encoding/json/v2"
	"errors"
	"html/template"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"open-auth/internal/authenticator"

	"open-auth/internal/engine"
)

type oidcRoutes struct {
	issuer, origin, prefix string
	secure                 bool
	engine                 *engine.Service
	gate                   *authenticator.Gate
	tokens                 engine.TokenExchange
	issuance               authenticator.IssuanceGate
	frontend               *Frontend
}

func newOIDCRoutes(issuer string, e *engine.Service, gate *authenticator.Gate) oidcRoutes {
	u, _ := url.Parse(issuer)
	return oidcRoutes{issuer: issuer, origin: u.Scheme + "://" + u.Host, prefix: strings.TrimSuffix(u.Path, "/"),
		secure: u.Scheme == "https", engine: e, gate: gate, tokens: e, issuance: gate}
}

func RegisterOIDC(mux *http.ServeMux, issuer string, e *engine.Service, gate *authenticator.Gate, budget time.Duration, pages ...*Frontend) {
	g := newOIDCRoutes(issuer, e, gate)
	if len(pages) > 0 {
		g.frontend = pages[0]
	}
	register := func(method, path string, handler http.HandlerFunc) {
		mux.HandleFunc(method+" "+path, requestContext(budget, handler))
	}
	register("GET", g.prefix+"/.well-known/openid-configuration", g.discovery)
	register("GET", g.prefix+"/oidc/jwks", g.jwks)
	register("GET", g.prefix+"/oidc/authorize", g.authorize)
	register("POST", g.prefix+"/oidc/login", g.login)
	register("POST", g.prefix+"/oidc/token", g.token)
	register("GET", g.prefix+"/oidc/userinfo", g.userInfo)
	if g.frontend != nil {
		register("GET", g.prefix+"/oidc/logout", g.logoutPage)
		register("POST", g.prefix+"/oidc/logout", g.logout)
	}
	register("POST", "/v1/application/admissions", g.admit)
}

func (g oidcRoutes) discovery(w http.ResponseWriter, _ *http.Request) {
	issuer := strings.TrimSuffix(g.issuer, "/")
	jsonResponse(w, http.StatusOK, map[string]any{
		"issuer": g.issuer, "authorization_endpoint": issuer + "/oidc/authorize", "token_endpoint": issuer + "/oidc/token",
		"jwks_uri": issuer + "/oidc/jwks", "userinfo_endpoint": issuer + "/oidc/userinfo",
		"response_types_supported": []string{"code"}, "response_modes_supported": []string{"query"},
		"grant_types_supported": []string{"authorization_code", "refresh_token"}, "scopes_supported": []string{"openid"},
		"subject_types_supported": []string{"public"}, "id_token_signing_alg_values_supported": []string{"RS256"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic"}, "code_challenge_methods_supported": []string{"S256"},
	})
}

func (g oidcRoutes) jwks(w http.ResponseWriter, r *http.Request) {
	keys, err := g.engine.JWKS(r.Context())
	if err != nil {
		protocolError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	jsonResponse(w, http.StatusOK, map[string]any{"keys": keys})
}

func (g oidcRoutes) authorize(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(r.URL.RawQuery) > 8192 || !validForm(query, "client_id", "redirect_uri", "response_type", "scope", "state",
		"nonce", "code_challenge", "code_challenge_method", "prompt", "response_mode") ||
		(query.Has("response_mode") && query.Get("response_mode") != "query") {
		protocolError(w, engine.ErrInput)
		return
	}
	result, err := g.engine.StartAuthorization(r.Context(), engine.AuthorizationRequest{
		ClientID: query.Get("client_id"), RedirectURI: query.Get("redirect_uri"), ResponseType: query.Get("response_type"),
		Scope: query.Get("scope"), State: query.Get("state"), Nonce: query.Get("nonce"), CodeChallenge: query.Get("code_challenge"),
		ChallengeMethod: query.Get("code_challenge_method"), Prompt: query.Get("prompt"),
	}, g.cookie(r, "sso"))
	if err != nil {
		protocolError(w, err)
		return
	}
	if result.Redirect != "" {
		http.Redirect(w, r, result.Redirect, http.StatusSeeOther)
		return
	}
	// The interaction is independently bound to the HttpOnly browser cookie.
	g.setCookie(w, "interaction", result.Interaction, 600)
	g.loginPage(w, result.Interaction, false, http.StatusOK)
}

func (g oidcRoutes) login(w http.ResponseWriter, r *http.Request) {
	if !readForm(w, r, "interaction", "username", "password") || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != g.origin) {
		protocolError(w, engine.ErrInput)
		return
	}
	interaction := r.PostForm.Get("interaction")
	if len(interaction) != 43 || subtle.ConstantTimeCompare([]byte(interaction), []byte(g.cookie(r, "interaction"))) != 1 {
		protocolError(w, engine.ErrInput)
		return
	}
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	result, err := g.engine.Login(r.Context(), interaction, r.PostForm.Get("username"), r.PostForm.Get("password"), ip)
	if errors.Is(err, engine.ErrGrant) {
		g.loginPage(w, interaction, true, http.StatusUnauthorized)
		return
	}
	if err != nil {
		protocolError(w, err)
		return
	}
	g.setCookie(w, "interaction", "", -1)
	g.setCookie(w, "sso", result.Session, 43200)
	http.Redirect(w, r, result.Redirect, http.StatusSeeOther)
}

func (g oidcRoutes) cookieName(part string) string {
	if g.secure {
		return "__Host-open_auth_" + part
	}
	return "open_auth_" + part
}

func (g oidcRoutes) cookie(r *http.Request, part string) string {
	cookie, err := r.Cookie(g.cookieName(part))
	if err != nil {
		return ""
	}
	return cookie.Value
}

func (g oidcRoutes) setCookie(w http.ResponseWriter, part, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: g.cookieName(part), Value: value, Path: "/", Secure: g.secure,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: age})
}

var loginPage = template.Must(template.New("login").Parse(`<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>登录 OpenAuth</title></head><body><main><h1>登录 OpenAuth</h1>
{{if .Failed}}<p role="alert">登录失败。请检查账号和密码，或重新发起登录。</p>{{end}}
<form action="{{.Action}}" method="post"><input type="hidden" name="interaction" value="{{.ID}}">
<p><label>登录名 <input name="username" required autocomplete="username" maxlength="64"></label></p>
<p><label>密码 <input name="password" type="password" required autocomplete="current-password"></label></p>
<button type="submit">登录</button></form></main></body></html>`))

func (g oidcRoutes) loginPage(w http.ResponseWriter, interaction string, failed bool, status int) {
	if g.frontend != nil {
		g.frontend.Login(w, g.prefix+"/oidc/login", interaction, failed, status)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.WriteHeader(status)
	loginPage.Execute(w, struct {
		Action, ID string
		Failed     bool
	}{g.prefix + "/oidc/login", interaction, failed})
}

func (g oidcRoutes) logoutPage(w http.ResponseWriter, r *http.Request) {
	cookie := g.cookie(r, "sso")
	if cookie == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	g.frontend.render(w, map[string]string{"logout-action": g.prefix + "/oidc/logout", "logout-confirmation": g.engine.LogoutFormToken(cookie)}, http.StatusOK)
}

func (g oidcRoutes) logout(w http.ResponseWriter, r *http.Request) {
	cookie := g.cookie(r, "sso")
	if !readForm(w, r, "confirmation") || r.Header.Get("Origin") != g.origin || !g.engine.CheckLogoutForm(cookie, r.PostForm.Get("confirmation")) {
		protocolError(w, engine.ErrInput)
		return
	}
	if err := g.engine.EndCentralSession(r.Context(), cookie); err != nil {
		protocolError(w, err)
		return
	}
	for _, part := range []string{"sso", "interaction", "management", "platform_flow"} {
		g.setCookie(w, part, "", -1)
	}
	http.SetCookie(w, &http.Cookie{Name: g.cookieName("csrf"), Path: "/", MaxAge: -1, Secure: g.secure, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (g oidcRoutes) token(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Pragma", "no-cache")
	if !readForm(w, r, "grant_type", "code", "redirect_uri", "code_verifier", "refresh_token") {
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
		jsonResponse(w, http.StatusBadRequest, map[string]string{"error": "unsupported_grant_type"})
		return
	}
	result, err := g.exchange(r.Context(), raw)
	if err != nil {
		protocolError(w, err)
		return
	}
	jsonResponse(w, http.StatusOK, result)
}

func (g oidcRoutes) exchange(ctx context.Context, raw engine.ExchangeRequest) (engine.TokenResponse, error) {
	result, err := g.exchangeResult(ctx, raw)
	return result.Tokens, err
}

func (g oidcRoutes) exchangeResult(ctx context.Context, raw engine.ExchangeRequest) (engine.ExchangeResult, error) {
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

func (g oidcRoutes) userInfo(w http.ResponseWriter, r *http.Request) {
	subject, err := g.gate.UserInfo(r.Context(), bearer(r))
	if errors.Is(err, engine.ErrGrant) {
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		jsonResponse(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token"})
		return
	}
	if err != nil {
		protocolError(w, err)
		return
	}
	jsonResponse(w, http.StatusOK, map[string]string{"sub": subject})
}

func (g oidcRoutes) admit(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Token string `json:"access_token"`
	}
	ct, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || ct != "application/json" || r.URL.RawQuery != "" {
		apiError(w, http.StatusBadRequest, "INVALID_REQUEST")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
	if err != nil || json.Unmarshal(data, &request, json.RejectUnknownMembers(true)) != nil {
		apiError(w, http.StatusBadRequest, "INVALID_REQUEST")
		return
	}
	result, err := g.gate.Admit(r.Context(), bearer(r), request.Token)
	switch {
	case errors.Is(err, authenticator.ErrAppCredential):
		apiError(w, http.StatusUnauthorized, "APP_CREDENTIAL_INVALID")
	case errors.Is(err, engine.ErrGrant):
		apiError(w, http.StatusForbidden, "ACCESS_DENIED")
	case err != nil:
		apiError(w, http.StatusServiceUnavailable, "DEPENDENCY_UNAVAILABLE")
	default:
		jsonResponse(w, http.StatusOK, result)
	}
}

func bearer(r *http.Request) string {
	prefix, value, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(prefix, "Bearer") || len(r.Header.Values("Authorization")) != 1 ||
		len(value) > 8192 || strings.ContainsAny(value, " \t\r\n") {
		return ""
	}
	return value
}

func readForm(w http.ResponseWriter, r *http.Request, allowed ...string) bool {
	ct, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || ct != "application/x-www-form-urlencoded" || r.URL.RawQuery != "" {
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	return r.ParseForm() == nil && validForm(r.PostForm, allowed...)
}

func validForm(form url.Values, allowed ...string) bool {
	for key, values := range form {
		if len(values) != 1 {
			return false
		}
		found := false
		for _, field := range allowed {
			if field == key {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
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
	jsonResponse(w, status, map[string]string{"error": code})
}

func apiError(w http.ResponseWriter, status int, code string) {
	jsonResponse(w, status, map[string]any{"error": map[string]any{"code": code, "message": http.StatusText(status),
		"retryable": status == http.StatusServiceUnavailable}, "request_id": w.Header().Get("X-Request-ID")})
}

func jsonResponse(w http.ResponseWriter, status int, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		http.Error(w, "response unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	w.Write(data)
}
