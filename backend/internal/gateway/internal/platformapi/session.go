package platformapi

import (
	"net/http"
	"net/url"
	"time"

	"open-auth/internal/authenticator/session"
	"open-auth/internal/config"
	"open-auth/internal/engine"
	"open-auth/internal/gateway/internal/httpx"
	"open-auth/internal/gateway/webui"
)

func (g routes) registerSession(register registerRoute, s config.Settings) {
	p := g.platform
	startLogin := func(w http.ResponseWriter, r *http.Request) {
		query, err := url.ParseQuery(r.URL.RawQuery)
		returnPath := query.Get("return")
		if returnPath == "" && !query.Has("return") {
			returnPath = "/account"
		}
		if err != nil || !httpx.ValidForm(query, "return") || !webui.ValidReturnPath(returnPath) {
			httpx.Error(w, http.StatusBadRequest, "INVALID_RETURN_PATH")
			return
		}
		flow, err := p.Sessions.StartLogin(r.Context(), returnPath)
		if err != nil {
			httpx.BusinessError(w, err)
			return
		}
		g.cookies.Set(w, "platform_flow", flow.Cookie, 600, true)
		q := url.Values{"client_id": {s.OIDC.PlatformClientID}, "redirect_uri": {s.OIDC.PlatformRedirect}, "response_type": {"code"},
			"scope": {"openid"}, "state": {flow.State}, "nonce": {flow.Nonce}, "code_challenge": {flow.Challenge}, "code_challenge_method": {"S256"}}
		if r.URL.Path == "/login" {
			q.Set("prompt", "login")
		}
		http.Redirect(w, r, g.protocol.Prefix+"/oidc/authorize?"+q.Encode(), http.StatusSeeOther)
	}
	register("GET /platform/login", startLogin)
	callback, _ := url.Parse(s.OIDC.PlatformRedirect)
	if callback.Path != "/login" {
		register("GET /login", startLogin)
	}
	register("GET "+callback.Path, func(w http.ResponseWriter, r *http.Request) {
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || !httpx.ValidForm(q, "state", "code") {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		flow, err := p.Sessions.ConsumeLogin(r.Context(), g.cookies.Get(r, "platform_flow"), q.Get("state"), q.Get("code"))
		if err != nil {
			httpx.BusinessError(w, err)
			return
		}
		g.cookies.Set(w, "platform_flow", "", -1, true)
		result, err := g.protocol.Exchange(r.Context(), flow.Request)
		if err != nil {
			httpx.BusinessError(w, err)
			return
		}
		session, err := p.Sessions.StartSession(r.Context(), flow, result)
		if err != nil {
			httpx.BusinessError(w, err)
			return
		}
		age := max(1, int(time.Until(session.Expires).Seconds()))
		g.cookies.Set(w, "management", session.Cookie, age, true)
		g.cookies.Set(w, "csrf", session.CSRF, age, false)
		http.Redirect(w, r, flow.ReturnPath, http.StatusSeeOther)
	})
	register("POST "+api+"/platform/logout", g.protected(true, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		if err := p.Sessions.Logout(r.Context(), a); err != nil {
			httpx.BusinessError(w, err)
			return
		}
		g.cookies.Set(w, "management", "", -1, true)
		g.cookies.Set(w, "sso", "", -1, true)
		g.cookies.Set(w, "csrf", "", -1, false)
		w.WriteHeader(http.StatusNoContent)
	}))
}
