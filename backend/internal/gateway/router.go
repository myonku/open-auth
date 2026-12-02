package gateway

import (
	"context"
	"net/http"
	"time"

	"open-auth/internal/authenticator/access"
	"open-auth/internal/authenticator/platform"
	"open-auth/internal/config"
	"open-auth/internal/engine"
	"open-auth/internal/gateway/internal/applicationapi"
	"open-auth/internal/gateway/internal/httpx"
	"open-auth/internal/gateway/internal/oidc"
	"open-auth/internal/gateway/internal/platformapi"
	"open-auth/internal/gateway/internal/public"
	"open-auth/internal/gateway/webui"
)

// Handler registers the current public API and the same-origin browser pages.
func Handler(settings config.Settings, e *engine.Service, gate *access.Gate, p *platform.Service, pages *webui.Pages, budget time.Duration, ready func(context.Context) bool) http.Handler {
	mux := http.NewServeMux()
	protocol := oidc.New(settings.OIDC.Issuer, e, gate, p.Applications, p.Sessions, pages)
	protocol.Register(mux, budget)
	platformapi.Register(mux, settings, protocol, p, budget)
	applicationapi.Register(mux, gate, p.Applications, budget)
	public.RegisterIntegrationDocs(mux)
	public.RegisterHealth(mux, budget, ready)
	pages.Register(mux)
	return httpx.WithClientIP(settings.HTTP.TrustedProxies, mux)
}
