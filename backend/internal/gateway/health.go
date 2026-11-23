package gateway

import (
	"context"
	"io"
	"net/http"
	"time"
)

// RegisterHealth publishes the process and readiness probes.
func RegisterHealth(mux *http.ServeMux, budget time.Duration, ready func(context.Context) bool) {
	mux.HandleFunc("GET /health/live", func(w http.ResponseWriter, r *http.Request) {
		healthResponse(w, http.StatusOK, "alive\n")
	})
	mux.HandleFunc("GET /health/ready", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), budget)
		defer cancel()
		if !ready(ctx) {
			healthResponse(w, http.StatusServiceUnavailable, "unavailable\n")
			return
		}
		healthResponse(w, http.StatusOK, "ready\n")
	})
}

func healthResponse(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	io.WriteString(w, body)
}
