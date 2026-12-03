package acceptance_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"open-auth/internal/authenticator/access"
	"open-auth/internal/authenticator/application"
	"open-auth/internal/authenticator/operation"
)

func TestP06ApplicationV2Contracts(t *testing.T) {
	f := newM3Fixture(t)
	s := f.s
	t.Run("A12 routes and published documents", func(t *testing.T) {
		for _, route := range []struct{ method, path string }{
			{"POST", "/v1/application/admissions"}, {"POST", "/v1/application/admissions/renew"},
			{"POST", "/v1/application/admissions/old-reference/renew"}, {"POST", "/v2/application/admissions/old-reference/renew"},
			{"POST", "/v1/application/heartbeat"}, {"GET", "/v1/application/status"}, {"GET", "/v1/application/subjects/old-subject"},
			{"GET", "/v1/application/branding"}, {"PUT", "/v1/application/branding/logo"}, {"DELETE", "/v1/application/branding/logo"},
			{"POST", "/v1/application/events/pull"}, {"POST", "/v1/application/events/ack"},
			{"POST", "/v1/application/events/reconcile"}, {"POST", "/v1/application/events/reconcile/ack"},
			{"GET", "/v1/application/directory/status"}, {"POST", "/v1/application/directory/lookup"},
			{"POST", "/v1/application/directory/snapshots"}, {"POST", "/v1/application/directory/snapshots/page"}, {"POST", "/v1/application/directory/snapshots/ack"},
			{"POST", "/v1/application/directory/events/pull"}, {"POST", "/v1/application/directory/events/ack"},
			{"GET", "/v1/public/integration"}, {"GET", "/v1/public/integration/guide.md"}, {"GET", "/v1/public/integration/protocol.md"},
			{"HEAD", "/v1/public/integration"}, {"HEAD", "/v1/public/integration/guide.md"}, {"HEAD", "/v1/public/integration/protocol.md"},
		} {
			res := resourceRequest(t, f.user, s.origin, route.method, route.path, "", "", "", "", nil)
			res.Body.Close()
			if res.StatusCode != http.StatusNotFound || res.Header.Get("Location") != "" {
				t.Errorf("%s %s returned %d, want direct 404", route.method, route.path, res.StatusCode)
			}
		}
		var index struct {
			Version, Status string
			Documents       []struct{ Path string }
		}
		requestJSON(t, f.user, s.origin, "GET", "/v2/public/integration", "", nil, &index, 200)
		if index.Version != "v2" || index.Status != "published" || len(index.Documents) != 2 {
			t.Fatalf("unexpected published index: %+v", index)
		}
		for _, path := range []string{"/v2/public/integration/guide.md", "/v2/public/integration/protocol.md"} {
			res := resourceRequest(t, f.user, s.origin, http.MethodHead, path, "", "", "", "", nil)
			res.Body.Close()
			if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/markdown; charset=utf-8" {
				t.Fatalf("published document %s is unavailable", path)
			}
		}
		var discovery struct{ Issuer string }
		requestJSON(t, f.user, s.origin, "GET", "/.well-known/openid-configuration", "", nil, &discovery, 200)
		if discovery.Issuer != s.origin || p06Me(t, s, f.user).ID != f.owner.ID {
			t.Fatal("application version cutover altered the OIDC issuer or platform session")
		}
	})
	t.Run("A13 explicit presets", func(t *testing.T) {
		const endpoint = "/v1/management/registrations"
		in := map[string]any{"base_id": f.owner.Base, "app_key": "p06-v2", "name": "Explicit preset", "client_id": "p06-v2-client",
			"audience": "p06-v2-api", "redirect_uri": s.origin + "/callback/p06-v2", "ttl_seconds": 86400, "reason": "Verify explicit presets"}
		requestJSON(t, f.admin, s.origin, "POST", endpoint, "", in, nil, 400)
		in["directory_preset"] = "legacy"
		requestJSON(t, f.admin, s.origin, "POST", endpoint, "", in, nil, 400)
		if count(t, s.db, "SELECT COUNT(*) FROM app_registration WHERE app_key='p06-v2'") != 0 {
			t.Fatal("an invalid preset created a registration")
		}
		in["directory_preset"] = "administrative"
		requestJSON(t, f.user, s.origin, "POST", endpoint, "", in, nil, 403)
		var app operation.Result
		requestJSON(t, f.admin, s.origin, "POST", endpoint, "", in, &app, 200)
		var policy application.DirectoryStatus
		appCall(t, s, app.AppCredential, "GET", "/directory/status", nil, &policy, 200)
		if policy.Preset != "administrative" || policy.LocalAccounts != "maintenance" || policy.Permission != "none" {
			t.Fatal("new administrative registration did not start in maintenance-only mode")
		}
		requestJSON(t, f.admin, s.origin, "POST", endpoint+"/"+app.ID.String()+"/directory", "", map[string]string{
			"permission": "none", "local_accounts": "disabled", "expected_version": "1", "reason": "Verify missing preset",
		}, nil, 400)
		p06Configure(t, f, f.admin, app.ID, "1", "legacy", "none", "disabled", false, nil, 400)
		p06Configure(t, f, f.admin, app.ID, "1", "administrative", "lookup", "maintenance", false, nil, 400)
		p06Configure(t, f, f.admin, app.ID, "1", "production", "mirror", "unmapped", false, nil, 400)
		p06Configure(t, f, f.user, app.ID, "1", "production", "none", "disabled", false, nil, 403)
		p06Configure(t, f, f.admin, app.ID, "1", "production", "none", "disabled", false, nil, 200)
		appCall(t, s, app.AppCredential, "GET", "/directory/status", nil, &policy, 200)
		if policy.Preset != "production" || policy.LocalAccounts != "disabled" || policy.ScopeVersion != 2 || policy.Epoch == uuid.Nil {
			t.Fatal("configuration did not apply the explicit production preset")
		}
	})
	t.Run("A14 admission retry checks current eligibility", func(t *testing.T) {
		app := f.register(t, "v2-retry")
		proof, err := json.Marshal(map[string]string{"access_token": f.applicationToken(t, app, "v2-retry")})
		if err != nil {
			t.Fatal(err)
		}
		key := uuid.NewString()
		admit := func() *http.Response {
			return resourceRequest(t, http.DefaultClient, s.origin, "POST", "/v2/application/admissions", app.AppCredential, "", key, "application/json", proof)
		}
		var first, retry access.Admission
		readJSONResponse(t, admit(), &first, 200)
		readJSONResponse(t, admit(), &retry, 200)
		if first.Reference != retry.Reference || first.Subject != f.owner.ID.String() {
			t.Fatal("idempotent retry lost its original subject or admission reference")
		}
		other := f.register(t, "v2-isolated")
		appCall(t, s, app.AppCredential, "POST", "/heartbeat", map[string]string{"instance_name": "v2-admission-instance"}, nil, 200)
		var connection application.ConnectionStatus
		appCall(t, s, other.AppCredential, "GET", "/status", nil, &connection, 200)
		if connection.Registration != other.ID || len(connection.Instances) != 0 {
			t.Fatal("connection status included another registration's heartbeat")
		}
		var subject application.KnownSubject
		appCall(t, s, app.AppCredential, "GET", "/subjects/"+first.Subject, nil, &subject, 200)
		if subject.Subject != first.Subject || !subject.Eligible {
			t.Fatal("the admitted registration could not query its subject")
		}
		appCall(t, s, other.AppCredential, "GET", "/subjects/"+first.Subject, nil, nil, 404)
		f.lifecycle(t, app.ID, "", "pause", "1", nil, 200)
		assertBusinessError(t, admit(), 403, "ACCESS_DENIED")
		if count(t, s.db, "SELECT COUNT(*) FROM admission WHERE registration_id=?", app.ID[:]) != 1 {
			t.Fatal("admission retry changed the original persisted admission")
		}
	})
}
