package applicationapi

import (
	"encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"open-auth/internal/authenticator/access"
	"open-auth/internal/engine"
	"open-auth/internal/gateway/internal/httpx"
)

func Register(mux *http.ServeMux, gate *access.Gate, budget time.Duration) {
	mux.HandleFunc("POST /v1/application/admissions", httpx.WithRequest(budget, func(w http.ResponseWriter, r *http.Request) { admit(gate, w, r) }))
	mux.HandleFunc("POST /v1/application/admissions/renew", httpx.WithRequest(budget, func(w http.ResponseWriter, r *http.Request) { renew(gate, w, r) }))
}
func admit(gate *access.Gate, w http.ResponseWriter, r *http.Request) {
	var request struct {
		Token string `json:"access_token"`
	}
	ct, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || ct != "application/json" || r.URL.RawQuery != "" {
		httpx.Error(w, http.StatusBadRequest, "INVALID_REQUEST")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
	if err != nil || json.Unmarshal(data, &request, json.RejectUnknownMembers(true)) != nil {
		httpx.Error(w, http.StatusBadRequest, "INVALID_REQUEST")
		return
	}
	result, err := gate.Admit(r.Context(), httpx.Bearer(r), request.Token)
	switch {
	case errors.Is(err, access.ErrAppCredential):
		httpx.Error(w, http.StatusUnauthorized, "APP_CREDENTIAL_INVALID")
	case errors.Is(err, engine.ErrGrant):
		httpx.Error(w, http.StatusForbidden, "ACCESS_DENIED")
	case err != nil:
		httpx.Error(w, http.StatusServiceUnavailable, "DEPENDENCY_UNAVAILABLE")
	default:
		httpx.JSON(w, http.StatusOK, result)
	}
}

func renew(gate *access.Gate, w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reference string `json:"admission_ref"`
	}
	if !httpx.ReadJSON(w, r, &in) {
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
