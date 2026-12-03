package platformapi

import (
	"context"
	"encoding/csv"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/organization"
	"open-auth/internal/authenticator/platform"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
	"open-auth/internal/gateway/internal/httpx"
)

func (g routes) registerManagement(register registerRoute) {
	p := g.platform
	register("GET "+api+"/management/me", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		respond(w, p.Me, r.Context(), a)
	}))
	register("GET "+api+"/management/me/organizations/{id}/members", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		org, err := uuid.Parse(r.PathValue("id"))
		if err != nil {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		page, err := p.Roster(r.Context(), a, org, r.URL.Query().Get("cursor"))
		reply(w, page, err, http.StatusOK)
	}))
	register("GET "+api+"/management/directory", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		respond(w, p.BaseDirectory, r.Context(), a)
	}))
	register("GET "+api+"/management/directory/children", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		query := r.URL.Query()
		parent, err := httpx.QueryID(r, "parent_id")
		if err != nil || !httpx.ValidForm(query, "parent_id", "cursor") {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		out, err := p.DirectoryChildren(r.Context(), a, parent, query.Get("cursor"))
		reply(w, out, err, http.StatusOK)
	}))
	register("GET "+api+"/management/directory/{id}/path", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil || id == uuid.Nil {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		out, err := p.DirectoryPath(r.Context(), a, id)
		reply(w, out, err, http.StatusOK)
	}))
	register("GET "+api+"/management/me/applications", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		respond(w, p.Applications.PersonalApplications, r.Context(), a)
	}))
	register("POST "+api+"/management/me/applications/{id}/launch", g.protected(true, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil || id == uuid.Nil || !httpx.ReadJSON(w, r, &struct{}{}) {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		dbx.RequestAudit(r.Context()).Registration = id
		target, err := p.Applications.StartLaunch(r.Context(), a, id)
		reply(w, map[string]string{"launch_url": target}, err, http.StatusOK)
	}))
	register("GET "+api+"/management/organizations", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		org, err := httpx.QueryID(r, "acting_org_id")
		if err != nil {
			httpx.BusinessError(w, err)
			return
		}
		respond(w, func(ctx context.Context, a session.Actor) ([]organization.Organization, error) {
			return p.Organizations(ctx, a, org)
		}, r.Context(), a)
	}))
	register("GET "+api+"/management/accounts", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		org, err := httpx.QueryID(r, "acting_org_id")
		if err != nil {
			httpx.BusinessError(w, err)
			return
		}
		q := r.URL.Query()
		if !httpx.ValidForm(q, "acting_org_id", "q", "cursor", "state", "frozen", "kind") {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		out, err := p.MemberPage(r.Context(), a, org, q.Get("cursor"), platform.MemberFilter{
			Search: q.Get("q"), State: q.Get("state"), Frozen: q.Get("frozen"), Kind: q.Get("kind"),
		}, false)
		reply(w, out, err, http.StatusOK)
	}))
	register("GET "+api+"/management/accounts/{id}", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		org, scopeErr := httpx.QueryID(r, "acting_org_id")
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil || scopeErr != nil || id == uuid.Nil {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		out, err := p.MemberDetail(r.Context(), a, org, id)
		reply(w, out, err, http.StatusOK)
	}))
	register("GET "+api+"/management/organizations/{id}", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		org, scopeErr := httpx.QueryID(r, "acting_org_id")
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil || scopeErr != nil || id == uuid.Nil {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		out, err := p.OrganizationDetail(r.Context(), a, org, id)
		reply(w, out, err, http.StatusOK)
	}))
	register("GET "+api+"/management/accounts/export", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		org, err := httpx.QueryID(r, "acting_org_id")
		if err != nil {
			httpx.BusinessError(w, err)
			return
		}
		q := r.URL.Query()
		if !httpx.ValidForm(q, "acting_org_id", "q", "cursor", "state", "frozen", "kind") {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		page, err := p.MemberPage(r.Context(), a, org, q.Get("cursor"), platform.MemberFilter{
			Search: q.Get("q"), State: q.Get("state"), Frozen: q.Get("frozen"), Kind: q.Get("kind"),
		}, true)
		if err != nil {
			httpx.BusinessError(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="openauth-members.csv"`)
		if page.Next != "" {
			w.Header().Set("X-Next-Cursor", page.Next)
		}
		writer := csv.NewWriter(w)
		if q.Get("cursor") == "" {
			_ = writer.Write([]string{"account_id", "login_name", "display_name", "state", "frozen", "membership_id"})
		}
		for _, m := range page.Data {
			_ = writer.Write([]string{m.ID.String(), m.Login, safeCSV(m.Display), m.State, strconv.FormatBool(m.Frozen), m.Membership.String()})
		}
		writer.Flush()
	}))
	register("GET "+api+"/management/duties", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		org, err := httpx.QueryID(r, "acting_org_id")
		target, targetErr := httpx.QueryID(r, "target_org_id")
		if err != nil || targetErr != nil || (r.URL.Query().Has("target_org_id") && target == uuid.Nil) {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		if target != uuid.Nil {
			out, err := p.DutySummary(r.Context(), a, org, target)
			reply(w, out, err, http.StatusOK)
			return
		}
		if err := p.CheckOrganizationAccess(r.Context(), a, org); err != nil {
			httpx.BusinessError(w, err)
			return
		}
		out, err := p.ReadDuty(r.Context(), a, org)
		reply(w, out, err, http.StatusOK)
	}))
	register("GET "+api+"/management/requests", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		org, err := httpx.QueryID(r, "acting_org_id")
		request, idErr := httpx.QueryID(r, "request_id")
		query := r.URL.Query()
		view := query.Get("view")
		if err != nil || idErr != nil || !httpx.ValidForm(query, "acting_org_id", "view", "request_id") ||
			(view != "" && view != "personal" && view != "work") || (view == "personal" && org != uuid.Nil) {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		out, err := p.Requests(r.Context(), a, org, view, request)
		reply(w, out, err, http.StatusOK)
	}))
	register("GET "+api+"/management/registrations", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		org, err := httpx.QueryID(r, "acting_org_id")
		id, idErr := httpx.QueryID(r, "registration_id")
		if err != nil || idErr != nil {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		out, err := p.Applications.LookupRegistration(r.Context(), a, org, id)
		reply(w, out, err, http.StatusOK)
	}))
	register("GET "+api+"/management/registrations/{id}/sources", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		org, err := httpx.QueryID(r, "acting_org_id")
		id, idErr := uuid.Parse(r.PathValue("id"))
		source, sourceErr := httpx.QueryID(r, "source_id")
		if err != nil || idErr != nil || sourceErr != nil || id == uuid.Nil {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		out, err := p.Applications.Sources(r.Context(), a, org, id, source)
		reply(w, out, err, http.StatusOK)
	}))
	register("GET "+api+"/management/operations/by-key/{key}", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		out, err := p.OperationStatus(r.Context(), a, uuid.Nil, uuid.Nil, r.PathValue("key"), false)
		reply(w, out, err, http.StatusOK)
	}))
	register("GET "+api+"/management/operations/{id}", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		org, err := httpx.QueryID(r, "acting_org_id")
		view := r.URL.Query().Get("view")
		if err != nil || (view != "" && view != "work") {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		out, err := p.OperationStatus(r.Context(), a, id, org, "", view == "work")
		reply(w, out, err, http.StatusOK)
	}))
	register("POST "+api+"/management/accounts", writePlatform(g, p.CreateAccount))
	register("POST "+api+"/management/organizations", writePlatform(g, p.CreateOrganization))
	register("POST "+api+"/management/membership-requests", writePlatform(g, p.RequestMembership))
	register("POST "+api+"/management/duties", writePlatform(g, p.ChangeDuty))
	register("POST "+api+"/management/memberships", writePlatform(g, p.ChangeMembership))
	register("POST "+api+"/management/organizations/{id}", writePlatformID(g, p.ChangeOrganization))
	register("POST "+api+"/management/requests/{id}/decisions", writePlatformID(g, p.Decide))
	register("POST "+api+"/management/accounts/{id}/status", writePlatformID(g, p.ChangeStatus))
	register("POST "+api+"/management/accounts/{id}/display-name", writePlatformID(g, p.Profiles.ManagedName))
	register("POST "+api+"/management/accounts/{id}/login-alias", writePlatformID(g, p.ManageAlias))
	register("POST "+api+"/management/accounts/{id}/credential-actions", writePlatformID(g, p.Credentials.IssueCredential))
	register("POST "+api+"/management/registrations", writePlatform(g, p.Applications.RegisterApplication))
	register("POST "+api+"/management/grants", writePlatform(g, p.Applications.Grant))
	register("POST "+api+"/management/grants/{id}/revoke", writePlatformID(g, p.Applications.RevokeGrant))
	type profile struct {
		Display string `json:"display_name"`
		Phone   string `json:"phone"`
		Version uint64 `json:"expected_version,string"`
	}
	register("POST "+api+"/management/me/profile", writePlatform(g, func(ctx context.Context, a session.Actor, key string, in profile) (operation.Result, error) {
		return p.UpdateProfile(ctx, a, key, strings.TrimSpace(in.Display), strings.TrimSpace(in.Phone), in.Version)
	}))
}

func safeCSV(value string) string {
	trimmed := strings.TrimLeftFunc(value, unicode.IsSpace)
	if len(trimmed) > 0 && strings.ContainsRune("=+-@", rune(trimmed[0])) {
		return "'" + value
	}
	return value
}
