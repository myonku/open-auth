package applicationapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/access"
	"open-auth/internal/authenticator/application"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/engine"
	"open-auth/internal/gateway/internal/httpx"
	"open-auth/internal/imageasset"
)

func Register(mux *http.ServeMux, gate *access.Gate, apps *application.Service, budget time.Duration) {
	register := func(method, path string, h http.HandlerFunc) {
		mux.HandleFunc(method+" /v1/application"+path, httpx.WithRequest(budget, func(w http.ResponseWriter, r *http.Request) {
			w = httpx.Audited(w, r, func(ctx context.Context, status int, code string) error {
				return apps.AuditResponse(ctx, r.Pattern, status, code)
			}, httpx.BusinessError)
			if err := apps.Limit(r.Context(), httpx.Bearer(r)); err != nil {
				httpx.BusinessError(w, err)
				return
			}
			h(w, r)
		}))
	}
	register("POST", "/admissions", func(w http.ResponseWriter, r *http.Request) { admit(gate, w, r) })
	register("POST", "/admissions/renew", func(w http.ResponseWriter, r *http.Request) { renew(gate, w, r) })
	register("POST", "/admissions/{ref}/renew", func(w http.ResponseWriter, r *http.Request) { renew(gate, w, r) })
	register("POST", "/heartbeat", jsonCall(func(r *http.Request, in struct {
		Instance string `json:"instance_name"`
	}) (application.Heartbeat, error) {
		return apps.Heartbeat(r.Context(), httpx.Bearer(r), in.Instance)
	}))
	register("GET", "/status", func(w http.ResponseWriter, r *http.Request) {
		out, err := apps.Connection(r.Context(), httpx.Bearer(r))
		reply(w, out, err)
	})
	register("GET", "/subjects/{sub}", func(w http.ResponseWriter, r *http.Request) {
		out, err := apps.Subject(r.Context(), httpx.Bearer(r), r.PathValue("sub"))
		reply(w, out, err)
	})
	register("POST", "/events/pull", jsonCall(func(r *http.Request, in application.PullRequest) (any, error) {
		return apps.Pull(r.Context(), httpx.Bearer(r), in)
	}))
	register("POST", "/events/ack", jsonCall(func(r *http.Request, in application.AckRequest) (any, error) {
		return apps.Ack(r.Context(), httpx.Bearer(r), in)
	}))
	register("POST", "/events/reconcile", jsonCall(func(r *http.Request, in application.ReconcileRequest) (application.Snapshot, error) {
		return apps.Reconcile(r.Context(), httpx.Bearer(r), in)
	}))
	register("POST", "/events/reconcile/ack", jsonCall(func(r *http.Request, in struct {
		Ref string `json:"snapshot_ref"`
	}) (any, error) {
		return apps.ReconcileAck(r.Context(), httpx.Bearer(r), in.Ref)
	}))
	register("GET", "/branding", func(w http.ResponseWriter, r *http.Request) {
		out, err := apps.Branding(r.Context(), httpx.Bearer(r))
		brandingReply(w, out, err)
	})
	writeLogo := func(w http.ResponseWriter, r *http.Request) {
		raw := httpx.Bearer(r)
		// Authenticate before decoding an untrusted image.
		if err := apps.CheckCredential(r.Context(), raw); err != nil {
			httpx.BusinessError(w, err)
			return
		}
		version, ok := httpx.VersionHeader(w, r)
		if !ok {
			return
		}
		var img *imageasset.Image
		if r.Method == http.MethodPut {
			value, err := httpx.ReadImage(w, r, imageasset.Logo)
			if err != nil {
				httpx.BusinessError(w, err)
				return
			}
			img = &value
		}
		out, err := apps.ChangeLogo(r.Context(), raw, r.Header.Get("Idempotency-Key"), version, img)
		if err != nil {
			httpx.BusinessError(w, err)
			return
		}
		w.Header().Set("X-Operation-ID", out.Operation.String())
		brandingReply(w, *out.Branding, nil)
	}
	register("PUT", "/branding/logo", writeLogo)
	register("DELETE", "/branding/logo", writeLogo)
}

func brandingReply(w http.ResponseWriter, out operation.Branding, err error) {
	if err == nil {
		w.Header().Set("ETag", httpx.ETag(out.Version))
	}
	reply(w, out, err)
}

func reply(w http.ResponseWriter, out any, err error) {
	if err != nil {
		httpx.BusinessError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func jsonCall[I, O any](call func(*http.Request, I) (O, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in I
		if !httpx.ReadJSON(w, r, &in) {
			httpx.BusinessError(w, engine.ErrInput)
			return
		}
		out, err := call(r, in)
		reply(w, out, err)
	}
}
func admit(gate *access.Gate, w http.ResponseWriter, r *http.Request) {
	var request struct {
		Token   string `json:"access_token"`
		Seconds uint32 `json:"ttl_seconds"`
	}
	if !httpx.ReadJSON(w, r, &request) {
		httpx.Error(w, http.StatusBadRequest, "INVALID_REQUEST")
		return
	}
	result, err := gate.Admit(r.Context(), httpx.Bearer(r), request.Token, r.Header.Get("Idempotency-Key"), request.Seconds)
	switch {
	case errors.Is(err, access.ErrAppCredential):
		httpx.Error(w, http.StatusUnauthorized, "APP_CREDENTIAL_INVALID")
	case errors.Is(err, authenticator.ErrUserProof):
		httpx.Error(w, http.StatusUnauthorized, "USER_PROOF_INVALID")
	case errors.Is(err, engine.ErrGrant):
		httpx.Error(w, http.StatusForbidden, "ACCESS_DENIED")
	case err != nil:
		httpx.BusinessError(w, err)
	default:
		httpx.JSON(w, http.StatusOK, result)
	}
}

func renew(gate *access.Gate, w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reference string `json:"admission_ref"`
	}
	in.Reference = r.PathValue("ref")
	if (in.Reference == "" && !httpx.ReadJSON(w, r, &in)) || (r.PathValue("ref") != "" && (r.ContentLength != 0 || r.URL.RawQuery != "")) {
		httpx.Error(w, http.StatusBadRequest, "INVALID_REQUEST")
		return
	}
	out, err := gate.Renew(r.Context(), httpx.Bearer(r), in.Reference)
	switch {
	case errors.Is(err, access.ErrAppCredential):
		httpx.Error(w, http.StatusUnauthorized, "APP_CREDENTIAL_INVALID")
	case errors.Is(err, engine.ErrGrant):
		httpx.Error(w, http.StatusForbidden, "ACCESS_DENIED")
	case err != nil:
		httpx.BusinessError(w, err)
	default:
		httpx.JSON(w, http.StatusOK, out)
	}
}
