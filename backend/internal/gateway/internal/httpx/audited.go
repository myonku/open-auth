package httpx

import (
	"context"
	"net/http"
)

// Audited holds headers and body until a protected response has a durable audit.
func Audited(w http.ResponseWriter, r *http.Request, record func(context.Context, int, string) error, unavailable func(http.ResponseWriter, error)) http.ResponseWriter {
	return &auditedResponse{ResponseWriter: w, ctx: r.Context(), record: record, unavailable: unavailable}
}

type auditedResponse struct {
	http.ResponseWriter
	ctx              context.Context
	record           func(context.Context, int, string) error
	unavailable      func(http.ResponseWriter, error)
	code             string
	written, blocked bool
}

func (w *auditedResponse) WriteHeader(status int) {
	if w.written {
		return
	}
	w.written = true
	if err := w.record(w.ctx, status, w.code); err != nil {
		w.blocked = true
		for _, key := range []string{"Content-Length", "Content-Disposition", "Location", "Set-Cookie", "ETag", "X-Next-Cursor", "X-Operation-ID"} {
			w.Header().Del(key)
		}
		w.unavailable(w.ResponseWriter, err)
		return
	}
	w.ResponseWriter.WriteHeader(status)
}

func AuditCode(w http.ResponseWriter, code string) {
	if audited, ok := w.(*auditedResponse); ok {
		audited.code = code
	}
}

func (w *auditedResponse) Write(data []byte) (int, error) {
	if !w.written {
		w.WriteHeader(http.StatusOK)
	}
	if w.blocked {
		return len(data), nil
	}
	return w.ResponseWriter.Write(data)
}
