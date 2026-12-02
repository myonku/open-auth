package platformapi

import (
	"net/http"

	"github.com/google/uuid"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/engine"
	"open-auth/internal/gateway/internal/httpx"
)

func (g routes) registerMessages(register registerRoute) {
	p := g.platform
	register("GET "+api+"/management/messages", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		q := r.URL.Query()
		unread := q.Get("unread")
		if !httpx.ValidForm(q, "cursor", "unread") || (unread != "" && unread != "true") {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		page, err := p.Messages(r.Context(), a, q.Get("cursor"), unread == "true")
		reply(w, page, err, http.StatusOK)
	}))
	register("GET "+api+"/management/messages/unread", g.protected(false, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
		out, err := p.UnreadMessages(r.Context(), a)
		reply(w, map[string]uint64{"unread": out}, err, http.StatusOK)
	}))
	for _, markRead := range []bool{false, true} {
		pattern := "GET " + api + "/management/messages/{id}"
		if markRead {
			pattern = "POST " + api + "/management/messages/{id}/read"
		}
		register(pattern, g.protected(markRead, func(w http.ResponseWriter, r *http.Request, a session.Actor) {
			id, err := uuid.Parse(r.PathValue("id"))
			if err != nil || id == uuid.Nil || (markRead && !httpx.ReadJSON(w, r, &struct{}{})) {
				httpx.BusinessError(w, engine.ErrInput)
				return
			}
			out, err := p.Message(r.Context(), a, id, markRead)
			reply(w, out, err, http.StatusOK)
		}))
	}
}
