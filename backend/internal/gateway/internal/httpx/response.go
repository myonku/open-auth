package httpx

import (
	"context"
	"errors"
	"net/http"

	"open-auth/internal/authenticator"
	"open-auth/internal/engine"
	"open-auth/internal/imageasset"
)

func BusinessError(w http.ResponseWriter, err error) {
	status, code := http.StatusServiceUnavailable, "DEPENDENCY_UNAVAILABLE"
	switch {
	case errors.Is(err, imageasset.ErrSize):
		status, code = http.StatusRequestEntityTooLarge, imageasset.ErrSize.Error()
	case errors.Is(err, imageasset.ErrType):
		status, code = http.StatusUnsupportedMediaType, imageasset.ErrType.Error()
	case errors.Is(err, imageasset.ErrImage):
		status, code = http.StatusBadRequest, imageasset.ErrImage.Error()
	case errors.Is(err, context.DeadlineExceeded):
		status, code = http.StatusGatewayTimeout, "DEADLINE_EXCEEDED"
	case errors.Is(err, authenticator.ErrAppCredential):
		status, code = http.StatusUnauthorized, "APP_CREDENTIAL_INVALID"
	case errors.Is(err, authenticator.ErrTerminal):
		status, code = http.StatusGone, "TERMINAL_STATE"
	case errors.Is(err, authenticator.ErrPrecondition):
		status, code = http.StatusPreconditionFailed, "PRECONDITION_FAILED"
	case errors.Is(err, authenticator.ErrIdempotency):
		status, code = http.StatusConflict, "IDEMPOTENCY_CONFLICT"
	case errors.Is(err, authenticator.ErrVersion):
		status, code = http.StatusConflict, authenticator.ErrVersion.Error()
	case errors.Is(err, authenticator.ErrOrganization):
		status, code = http.StatusConflict, authenticator.ErrOrganization.Error()
	case errors.Is(err, authenticator.ErrReconcile):
		status, code = http.StatusConflict, authenticator.ErrReconcile.Error()
	case errors.Is(err, authenticator.ErrStaleEpoch):
		status, code = http.StatusConflict, authenticator.ErrStaleEpoch.Error()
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
