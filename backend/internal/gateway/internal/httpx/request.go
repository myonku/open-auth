package httpx

import (
	"context"
	"encoding/json/v2"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

func Bearer(r *http.Request) string {
	prefix, value, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(prefix, "Bearer") || len(r.Header.Values("Authorization")) != 1 ||
		len(value) > 8192 || strings.ContainsAny(value, " \t\r\n") {
		return ""
	}
	return value
}

func ReadForm(w http.ResponseWriter, r *http.Request, allowed ...string) bool {
	ct, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || ct != "application/x-www-form-urlencoded" || r.URL.RawQuery != "" {
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	return r.ParseForm() == nil && ValidForm(r.PostForm, allowed...)
}

func ValidForm(form url.Values, allowed ...string) bool {
	for key, values := range form {
		if len(values) != 1 {
			return false
		}
		found := false
		for _, field := range allowed {
			if field == key {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func Error(w http.ResponseWriter, status int, code string) {
	AuditCode(w, code)
	JSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": http.StatusText(status),
		"retryable": status == http.StatusServiceUnavailable}, "request_id": w.Header().Get("X-Request-ID")})
}

func JSON(w http.ResponseWriter, status int, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		AuditCode(w, "DEPENDENCY_UNAVAILABLE")
		http.Error(w, "response unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	w.Write(data)
}

func ReadJSON(w http.ResponseWriter, r *http.Request, value any) bool {
	ct, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || ct != "application/json" || r.URL.RawQuery != "" {
		return false
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
	return err == nil && strings.HasPrefix(strings.TrimSpace(string(data)), "{") && json.Unmarshal(data, value, json.RejectUnknownMembers(true)) == nil
}

func QueryID(r *http.Request, key string) (uuid.UUID, error) {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return uuid.Nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, engine.ErrInput
	}
	return id, nil
}

func WithRequest(budget time.Duration, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := uuid.New()
		ctx, cancel := context.WithTimeout(dbx.WithRequestID(r.Context(), id), budget)
		defer cancel()
		w.Header().Set("X-Request-ID", id.String())
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		h(w, r.WithContext(ctx))
	}
}
