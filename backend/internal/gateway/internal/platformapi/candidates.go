package platformapi

import (
	"net/http"

	"open-auth/internal/authenticator/platform"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/engine"
	"open-auth/internal/gateway/internal/httpx"
)

func (g routes) registerCandidates(register registerRoute) {
	register("GET "+api+"/registration/organization-candidates", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if !httpx.ValidForm(q, "q", "cursor") {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		if err := g.platform.Credentials.LimitPublic(r.Context(), httpx.ClientIP(r), r.URL.Path); err != nil {
			httpx.BusinessError(w, err)
			return
		}
		page, err := g.platform.OrganizationCandidates(r.Context(), session.Actor{}, platform.CandidateFilter{Action: "register", Search: q.Get("q")}, q.Get("cursor"))
		reply(w, page, err, http.StatusOK)
	})
	register("GET "+api+"/management/organization-candidates", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		q := r.URL.Query()
		acting, actingErr := httpx.QueryID(r, "acting_org_id")
		membership, memberErr := httpx.QueryID(r, "membership_id")
		registration, regErr := httpx.QueryID(r, "registration_id")
		upstream, upstreamErr := httpx.QueryID(r, "upstream_id")
		if actingErr != nil || memberErr != nil || regErr != nil || upstreamErr != nil || q.Get("action") == "register" ||
			!httpx.ValidForm(q, "action", "q", "cursor", "child_kind", "acting_org_id", "membership_id", "registration_id", "upstream_id") {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		page, err := g.platform.OrganizationCandidates(r.Context(), a, platform.CandidateFilter{Action: q.Get("action"), Search: q.Get("q"),
			ChildKind: q.Get("child_kind"), Acting: acting, Membership: membership, Registration: registration, Upstream: upstream}, q.Get("cursor"))
		reply(w, page, err, http.StatusOK)
	}))
}
