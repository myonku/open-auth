package applicationapi

import (
	"context"
	"net/http"

	"open-auth/internal/authenticator/application"
	"open-auth/internal/engine"
	"open-auth/internal/gateway/internal/httpx"
)

func registerDirectory(register func(string, string, http.HandlerFunc), apps *application.Service) {
	const path = "/directory"
	register("GET", path+"/status", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		out, err := apps.DirectoryStatus(r.Context(), httpx.Bearer(r))
		reply(w, out, err)
	})
	register("POST", path+"/lookup", directoryPost(apps.DirectoryLookup))
	register("POST", path+"/snapshots", directoryPost(apps.StartDirectorySnapshot))
	register("POST", path+"/snapshots/page", directoryPost(apps.DirectorySnapshotPage))
	register("POST", path+"/snapshots/ack", directoryPost(apps.AckDirectorySnapshot))
	register("POST", path+"/events/pull", directoryPost(apps.PullDirectory))
	register("POST", path+"/events/ack", directoryPost(apps.AckDirectory))
}

func directoryPost[I, O any](call func(context.Context, string, I) (O, error)) http.HandlerFunc {
	return jsonCall(func(r *http.Request, in I) (O, error) {
		if r.URL.RawQuery != "" {
			var out O
			return out, engine.ErrInput
		}
		return call(r.Context(), httpx.Bearer(r), in)
	})
}
