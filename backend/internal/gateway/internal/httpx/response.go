package httpx

import (
	"errors"
	"net/http"

	"open-auth/internal/authenticator"
	"open-auth/internal/engine"
)

func BusinessError(w http.ResponseWriter, err error) {
	status, code := http.StatusServiceUnavailable, "DEPENDENCY_UNAVAILABLE"
	switch {
	case errors.Is(err, authenticator.ErrForbidden):
		status, code = http.StatusForbidden, "ACCESS_DENIED"
	case errors.Is(err, authenticator.ErrSession):
		status, code = http.StatusUnauthorized, "SESSION_REQUIRED"
	case errors.Is(err, engine.ErrInput):
		status, code = http.StatusBadRequest, "INVALID_REQUEST"
	case errors.Is(err, engine.ErrGrant):
		status, code = http.StatusBadRequest, "INVALID_OR_EXPIRED"
	case errors.Is(err, authenticator.ErrMissing):
		status, code = http.StatusNotFound, "NOT_FOUND"
	case errors.Is(err, authenticator.ErrLastDuty):
		status, code = http.StatusConflict, "LAST_ADMINISTRATOR"
	case errors.Is(err, authenticator.ErrConflict):
		status, code = http.StatusConflict, "CONFLICT"
	case errors.Is(err, engine.ErrRateLimit):
		status, code = http.StatusTooManyRequests, "RATE_LIMITED"
		w.Header().Set("Retry-After", "60")
	}
	Error(w, status, code)
}
