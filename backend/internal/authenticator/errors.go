package authenticator

import (
	"errors"
)

var (
	ErrSession       = errors.New("SESSION_REQUIRED")
	ErrForbidden     = errors.New("ACCESS_DENIED")
	ErrConflict      = errors.New("CONFLICT")
	ErrMissing       = errors.New("NOT_FOUND")
	ErrLastDuty      = errors.New("LAST_ADMINISTRATOR")
	ErrAppCredential = errors.New("APP_CREDENTIAL_INVALID")
	ErrUserProof     = errors.New("USER_PROOF_INVALID")
	ErrVersion       = errors.New("VERSION_CONFLICT")
	ErrIdempotency   = errors.New("IDEMPOTENCY_CONFLICT")
	ErrTerminal      = errors.New("TERMINAL_STATE")
	ErrReconcile     = errors.New("RECONCILE_REQUIRED")
	ErrStaleEpoch    = errors.New("STALE_EPOCH")
	ErrPrecondition  = errors.New("PRECONDITION_FAILED")
	ErrOrganization  = errors.New("ORGANIZATION_UNAVAILABLE")
)
