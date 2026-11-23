package authenticator

import (
	"errors"
)

var (
	ErrSession   = errors.New("SESSION_REQUIRED")
	ErrForbidden = errors.New("ACCESS_DENIED")
	ErrConflict  = errors.New("CONFLICT")
	ErrMissing   = errors.New("NOT_FOUND")
	ErrLastDuty  = errors.New("LAST_ADMINISTRATOR")
)
