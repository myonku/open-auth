package platformapi

import (
	"encoding/csv"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/authenticator/platform"
	"open-auth/internal/authenticator/profile"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/engine"
	"open-auth/internal/gateway/internal/httpx"
	"open-auth/internal/imageasset"
)

func (g routes) registerM3(register registerRoute) {
	p := g.platform
	register("GET "+api+"/profile", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		out, err := p.Profiles.Read(r.Context(), a)
		if err == nil {
			w.Header().Set("ETag", httpx.ETag(out.Version))
		}
		reply(w, out, err, http.StatusOK)
	}))
	register("PATCH "+api+"/profile/display-name", writePlatform(g, p.Profiles.Name))
	register("PATCH "+api+"/profile/phone", g.protected(true, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		var in struct {
			Phone   jsontext.Value `json:"phone"`
			Version uint64         `json:"expected_version,string"`
		}
		var value *string
		if !httpx.ReadJSON(w, r, &in) || len(in.Phone) == 0 || json.Unmarshal(in.Phone, &value) != nil {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		out, err := p.Profiles.Phone(r.Context(), a, r.Header.Get("Idempotency-Key"), profile.PhonePatch{Phone: value, Version: in.Version})
		reply(w, out, err, http.StatusOK)
	}))
	register("GET "+api+"/profile/avatar", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		img, state, err := p.Profiles.Avatar(r.Context(), a)
		if err != nil {
			httpx.BusinessError(w, err)
			return
		}
		w.Header().Set("X-Avatar-State", state)
		if state != "available" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		httpx.WriteImage(w, img)
	}))
	writeAvatar := g.protected(true, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		version, ok := httpx.VersionHeader(w, r)
		if !ok || r.URL.RawQuery != "" {
			if ok {
				httpx.BusinessError(w, engine.ErrInput)
			}
			return
		}
		var img *imageasset.Image
		if r.Method == http.MethodPut {
			value, err := httpx.ReadImage(w, r, imageasset.Avatar)
			if err != nil {
				httpx.BusinessError(w, err)
				return
			}
			img = &value
		}
		out, err := p.Profiles.SetAvatar(r.Context(), a, r.Header.Get("Idempotency-Key"), version, img)
		reply(w, out, err, http.StatusOK)
	})
	register("PUT "+api+"/profile/avatar", writeAvatar)
	register("DELETE "+api+"/profile/avatar", writeAvatar)
	register("POST "+api+"/management/registrations/{id}/lifecycle", writePlatformID(g, p.Applications.ChangeRegistration))
	register("POST "+api+"/management/registrations/{id}/directory", writePlatformID(g, p.Applications.ConfigureDirectory))
	register("GET "+api+"/management/registrations/{id}/directory", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil || id == uuid.Nil || r.URL.RawQuery != "" {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		out, err := p.Applications.AdminDirectory(r.Context(), a, id)
		reply(w, out, err, http.StatusOK)
	}))
	register("GET "+api+"/management/registrations/{id}/delivery", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		out, err := p.Applications.AdminConnection(r.Context(), a, id)
		reply(w, out, err, http.StatusOK)
	}))
	register("GET "+api+"/management/registrations/{id}/logo", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		id, err := uuid.Parse(r.PathValue("id"))
		org, scopeErr := httpx.QueryID(r, "acting_org_id")
		if err != nil || scopeErr != nil {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		img, err := p.Applications.ManagementLogo(r.Context(), a, org, id)
		if err != nil {
			httpx.BusinessError(w, err)
			return
		}
		httpx.WriteImage(w, img)
	}))
	register("GET "+api+"/management/audit", g.audit(false))
	register("GET "+api+"/management/audit/export", g.audit(true))
	register("GET "+api+"/management/tasks/{id}", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		id, err := uuid.Parse(r.PathValue("id"))
		org, scopeErr := httpx.QueryID(r, "acting_org_id")
		if err != nil || scopeErr != nil {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		out, err := p.Task(r.Context(), a, id, org)
		reply(w, out, err, http.StatusOK)
	}))
	register("POST "+api+"/management/tasks/{id}/retry", writePlatformID(g, p.RetryTask))
}

func (g routes) audit(export bool) http.HandlerFunc {
	return g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		q := r.URL.Query()
		if !httpx.ValidForm(q, "acting_org_id", "from", "to", "action", "outcome", "cursor", "limit") {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		org, err := httpx.QueryID(r, "acting_org_id")
		value := platform.AuditFilter{Org: org, Action: q.Get("action"), Outcome: q.Get("outcome"), Cursor: q.Get("cursor"), Export: export}
		if err == nil && q.Has("from") {
			value.From, err = time.Parse(time.RFC3339, q.Get("from"))
		}
		if err == nil && q.Has("to") {
			value.To, err = time.Parse(time.RFC3339, q.Get("to"))
		}
		if err == nil && q.Has("limit") {
			value.Limit, err = strconv.Atoi(q.Get("limit"))
		}
		if err != nil {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		out, err := g.platform.AuditPage(r.Context(), a, value)
		if err != nil || !export {
			reply(w, out, err, http.StatusOK)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="openauth-audit.csv"`)
		if out.Next != "" {
			w.Header().Set("X-Next-Cursor", out.Next)
		}
		writer := csv.NewWriter(w)
		if value.Cursor == "" {
			_ = writer.Write([]string{"occurred_at", "action", "outcome", "result_code", "actor_id", "subject_id", "scope_org_id", "registration_id", "operation_id", "request_id"})
		}
		for _, e := range out.Data {
			_ = writer.Write([]string{e.At.UTC().Format(time.RFC3339Nano), e.Action, e.Outcome, e.Result, idString(e.Actor),
				idString(e.Subject), idString(e.Org), idString(e.Registration), idString(e.Operation), idString(e.Request)})
		}
		writer.Flush()
	})
}

func idString(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}
