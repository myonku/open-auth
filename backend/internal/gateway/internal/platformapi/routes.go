package platformapi

import (
	"net/http"
	"strings"
	"time"

	"open-auth/internal/authenticator/platform"
	"open-auth/internal/config"
	"open-auth/internal/gateway/internal/httpx"
	"open-auth/internal/gateway/internal/oidc"
)

const api = "/v1"

type routes struct {
	protocol *oidc.Routes
	cookies  httpx.Cookies
	platform *platform.Service
}

type registerRoute func(string, http.HandlerFunc)

func Register(mux *http.ServeMux, settings config.Settings, protocol *oidc.Routes, p *platform.Service, budget time.Duration) {
	g := routes{protocol: protocol, cookies: httpx.Cookies{Secure: strings.HasPrefix(protocol.Origin, "https://")}, platform: p}
	register := func(pattern string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, httpx.WithRequest(budget, h))
	}
	g.registerSession(register, settings)
	g.registerManagement(register)
	g.registerCredentials(register)
	g.registerCandidates(register)
	g.registerM3(register)
	g.registerConsoleQueries(register)
	g.registerMessages(register)
}
