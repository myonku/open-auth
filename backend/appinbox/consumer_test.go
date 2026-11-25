package appinbox

import (
	"net/http"
	"testing"
)

func TestExplicitApplicationCredentialRejection(t *testing.T) {
	for _, test := range []struct {
		status int
		code   string
		stop   bool
	}{
		{http.StatusUnauthorized, credentialInvalid, true},
		{http.StatusUnauthorized, "USER_PROOF_INVALID", false},
		{http.StatusUnauthorized, "SESSION_REQUIRED", false},
		{http.StatusUnauthorized, "", false},
		{http.StatusForbidden, "ACCESS_DENIED", false},
		{http.StatusServiceUnavailable, "DEPENDENCY_UNAVAILABLE", false},
		{http.StatusServiceUnavailable, credentialInvalid, false},
	} {
		err := responseError{test.status, test.code}
		if err.rejectsCredential() != test.stop {
			t.Errorf("%v credential rejection: want %t", &err, test.stop)
		}
	}
}
