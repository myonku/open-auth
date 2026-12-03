package acceptance_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
	"open-auth/internal/authenticator/access"
	"open-auth/internal/authenticator/application"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/platform"
)

func TestCrossBaseAccountAcrossRegistrations(t *testing.T) {
	first := newM3Fixture(t)
	s, admin := first.s, first.admin
	second := createTestBase(t, s, admin, first.adminPassword, "Second base")
	appA, appB := first.register(t, "cross-a"), second.register(t, "cross-b")
	const accounts = "/v1/management/accounts"
	in := map[string]string{"kind": "cross_base", "display_name": "Cross-base test", "reason": "Cross-base application access"}
	requestJSON(t, first.user, s.origin, "POST", accounts, "", in, nil, 403)
	var created operation.Result
	requestJSON(t, admin, s.origin, "POST", accounts, "", in, &created, 200)
	accountPath := accounts + "/" + created.ID.String()
	var managed platform.MembersPage
	requestJSON(t, admin, s.origin, "GET", accounts+"?q="+created.ID.String(), "", nil, &managed, 200)
	if len(managed.Data) != 1 || managed.Data[0].Kind != "cross_base" || managed.Data[0].State != "pending" {
		t.Fatal("global directory did not identify the pending cross-base account")
	}

	browser := newBrowser(t)
	password := setManagedPassword(t, first, browser, created.ID, "activate")
	namePatch := map[string]string{"display_name": "Managed display name", "reason": "Verify name change", "expected_version": "1"}
	requestJSON(t, first.user, s.origin, "POST", accountPath+"/display-name", "", namePatch, nil, 403)
	requestJSON(t, admin, s.origin, "POST", accounts+"/"+first.owner.ID.String()+"/display-name", "", namePatch, nil, 403)
	requestJSON(t, admin, s.origin, "POST", accountPath+"/display-name", "", namePatch, nil, 409)
	namePatch["expected_version"] = fmt.Sprint(count(t, s.db, "SELECT version FROM account WHERE id=?", created.ID[:]))
	requestJSON(t, admin, s.origin, "POST", accountPath+"/display-name", "", namePatch, nil, 200)
	if count(t, s.db, "SELECT COUNT(*) FROM account WHERE id=? AND home_base_id IS NULL AND display_name='Managed display name'", created.ID[:]) != 1 {
		t.Fatal("name maintenance did not update the unassigned account")
	}

	requestJSON(t, admin, s.origin, "POST", "/v1/management/memberships", "", map[string]any{
		"acting_org_id": first.owner.Base, "account_id": created.ID, "reason": "Verify candidate scope",
	}, nil, 409)
	requestJSON(t, admin, s.origin, "POST", "/v1/management/duties", "", map[string]any{
		"organization_id": first.owner.Base, "candidate_id": created.ID, "reason": "Verify candidate scope",
	}, nil, 409)
	requestJSON(t, admin, s.origin, "POST", "/v1/management/organizations", "", map[string]any{
		"name": "Unavailable candidate", "kind": "base", "candidate_id": created.ID, "reason": "Verify candidate scope",
	}, nil, 409)
	requestJSON(t, admin, s.origin, "POST", accountPath+"/credential-actions", "", map[string]any{
		"purpose": "change", "channel": "email", "email": "cross-base@example.test",
		"identity_verified": true, "current_password": first.adminPassword, "reason": "Verify credential channel",
	}, nil, 403)

	admit := func(app operation.Result, key, loginPassword string) access.Admission {
		t.Helper()
		client := first.oauth(t, key, app.OIDCSecret)
		verifier := oauth2.GenerateVerifier()
		callback := authorizeApplication(t, browser, s.origin, client.AuthCodeURL(testSecret(16), oidc.Nonce(testSecret(16)),
			oauth2.S256ChallengeOption(verifier)), created.Login, loginPassword)
		token, err := client.Exchange(t.Context(), callback.Query().Get("code"), oauth2.VerifierOption(verifier))
		if err != nil {
			t.Fatal(err)
		}
		var out access.Admission
		appCall(t, s, app.AppCredential, "POST", "/admissions", map[string]string{"access_token": token.AccessToken}, &out, 200)
		return out
	}
	beforeA, beforeB := admit(appA, "cross-a", password), admit(appB, "cross-b", "")
	if beforeA.Subject != beforeB.Subject || beforeA.RegistrationID == beforeB.RegistrationID {
		t.Fatal("the same account must be admitted independently by both applications")
	}
	existingSSO := browserCookie(browser, s.origin, "open_auth_sso")
	for _, path := range []string{"/platform/login", "/login"} {
		res, err := browser.Get(s.origin + path)
		if err != nil {
			t.Fatal(err)
		}
		assertStatus(t, res, 303)
		start, err := res.Location()
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		res, err = browser.Get(start.String())
		if err != nil {
			t.Fatal(err)
		}
		assertStatus(t, res, 200)
		res.Body.Close()
		if browserCookie(browser, s.origin, "open_auth_interaction") == "" ||
			browserCookie(browser, s.origin, "open_auth_sso") != existingSSO {
			t.Fatalf("%s must offer credential entry and preserve the business SSO cookie", path)
		}
	}
	interaction := browserCookie(browser, s.origin, "open_auth_interaction")
	res, err := browser.PostForm(s.origin+"/oidc/login", url.Values{
		"username": {created.Login}, "password": {password}, "interaction": {interaction},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, res, 303)
	callback, err := res.Location()
	res.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	res, err = browser.Get(callback.String())
	if err != nil {
		t.Fatal(err)
	}
	assertBusinessError(t, res, 400, "INVALID_OR_EXPIRED")
	requestJSON(t, browser, s.origin, "GET", "/v1/management/me", "", nil, nil, 401)

	status := func(frozen bool) operation.Result {
		t.Helper()
		var out operation.Result
		requestJSON(t, admin, s.origin, "POST", accountPath+"/status", "", map[string]any{
			"state": "active", "frozen": frozen, "reason": "Verify cross-base state",
			"expected_version": fmt.Sprint(count(t, s.db, "SELECT version FROM account WHERE id=?", created.ID[:])),
		}, &out, 200)
		return out
	}
	freeze := status(true)
	if count(t, s.db, "SELECT COUNT(*) FROM outbox_event WHERE operation_id=? AND event_type='access_revoked'", freeze.Operation[:]) != 2 {
		t.Fatal("freezing did not publish revocation in both registrations")
	}
	for _, app := range []operation.Result{appA, appB} {
		var known application.KnownSubject
		appCall(t, s, app.AppCredential, "GET", "/subjects/"+beforeA.Subject, nil, &known, 200)
		if known.Eligible || known.Cutoff == 0 {
			t.Fatal("frozen subject remained eligible or lacked a cutoff")
		}
	}
	status(false)
	password = setManagedPassword(t, first, browser, created.ID, "reset")
	for _, item := range []struct {
		app operation.Result
		old access.Admission
	}{{appA, beforeA}, {appB, beforeB}} {
		appCall(t, s, item.app.AppCredential, "POST", "/admissions/renew", map[string]string{"admission_ref": item.old.Reference}, nil, 403)
	}
	if after := admit(appA, "cross-a", password); after.Sequence <= beforeA.Sequence || after.Subject != beforeA.Subject {
		t.Fatal("the restored account did not receive a fresh admission under its original subject")
	}
	afterB := admit(appB, "cross-b", "")
	second.lifecycle(t, appB.ID, "", "pause", "1", nil, 200)
	appCall(t, s, appB.AppCredential, "POST", "/admissions/renew", map[string]string{"admission_ref": afterB.Reference}, nil, 403)
}

func authorizeApplication(t *testing.T, browser *http.Client, origin, authorizationURL, login, password string) *url.URL {
	t.Helper()
	res, err := browser.Get(authorizationURL)
	if err != nil {
		t.Fatal(err)
	}
	if password != "" {
		assertStatus(t, res, 200)
		interaction := browserCookie(browser, origin, "open_auth_interaction")
		res, err = browser.PostForm(origin+"/oidc/login", url.Values{"username": {login}, "password": {password}, "interaction": {interaction}})
		if err != nil {
			t.Fatal(err)
		}
	}
	assertStatus(t, res, 303)
	callback, err := res.Location()
	if err != nil || callback.Query().Get("code") == "" {
		t.Fatal("authorization did not return a code")
	}
	return callback
}

func setManagedPassword(t *testing.T, f m3Fixture, recipient *http.Client, id uuid.UUID, purpose string) string {
	t.Helper()
	var action operation.Result
	requestJSON(t, f.admin, f.s.origin, "POST", "/v1/management/accounts/"+id.String()+"/credential-actions", "", map[string]any{
		"purpose": purpose, "channel": "in_person", "identity_verified": true, "current_password": f.adminPassword, "reason": "Verify managed credentials",
	}, &action, 200)
	password := testSecret(24)
	requestJSON(t, recipient, f.s.origin, "POST", "/v1/credentials/actions/redeem", "", map[string]string{
		"action_code": action.Action, "new_password": password,
	}, nil, 200)
	return password
}

func TestDirectOrganizationRoster(t *testing.T) {
	f := newM3Fixture(t)
	s := f.s
	dept, peerDept, child, otherBase := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	sqlExec(t, s.db, `INSERT INTO organization (id,parent_id,kind,name,state) VALUES
		(?,?,'department','Own department','active'),(?,?,'department','Other membership','active'),
		(?,?,'group','Child group','active'),(?,NULL,'base','Other base','active')`,
		dept[:], f.owner.Base[:], peerDept[:], f.owner.Base[:], child[:], dept[:], otherBase[:])
	var viewer operation.Result
	requestJSON(t, f.admin, s.origin, "POST", "/v1/management/accounts", "", map[string]any{
		"acting_org_id": dept, "display_name": "Roster viewer", "reason": "Verify roster scope",
	}, &viewer, 200)
	browser := newBrowser(t)
	password := setManagedPassword(t, f, browser, viewer.ID, "activate")
	loginBrowser(t, browser, s.origin, viewer.Login, password, nil)
	requestJSON(t, f.admin, s.origin, "POST", "/v1/management/memberships", "", map[string]any{
		"acting_org_id": peerDept, "account_id": viewer.ID, "reason": "Verify two direct relationships",
	}, nil, 200)

	peer := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	for i := range 51 {
		id := uuid.New()
		if i == 0 {
			id = peer
		}
		sqlExec(t, s.db, `INSERT INTO account (id,home_base_id,login_name,display_name,phone,state,created_at)
			VALUES (?,?,?,'Roster peer','private','active',UTC_TIMESTAMP(6))`, id[:], f.owner.Base[:], fmt.Sprintf("roster-%d", i))
		member := uuid.New()
		sqlExec(t, s.db, "INSERT INTO membership (id,account_id,org_id,started_at) VALUES (?,?,?,UTC_TIMESTAMP(6))", member[:], id[:], dept[:])
	}
	sqlExec(t, s.db, `INSERT INTO email_claim (normalized,display_email,kind,account_id,created_at,verified_at)
		VALUES ('peer@example.test','peer@example.test','bound',?,UTC_TIMESTAMP(6),UTC_TIMESTAMP(6))`, peer[:])
	roster := func(org uuid.UUID) string { return "/v1/management/me/organizations/" + org.String() + "/members" }
	requestJSON(t, newBrowser(t), s.origin, "GET", roster(dept), "", nil, nil, 401)
	for _, org := range []uuid.UUID{f.owner.Base, child, otherBase} {
		requestJSON(t, browser, s.origin, "GET", roster(org), "", nil, nil, 403)
	}
	requestJSON(t, f.user, s.origin, "GET", roster(dept), "", nil, nil, 403)
	requestJSON(t, browser, s.origin, "GET", "/v1/management/accounts/export?acting_org_id="+dept.String(), "", nil, nil, 403)

	var page struct {
		Data []map[string]json.RawMessage `json:"data"`
		Next string                       `json:"next_cursor"`
	}
	requestJSON(t, browser, s.origin, "GET", roster(dept), "", nil, &page, 200)
	if len(page.Data) != 50 || page.Next == "" || len(page.Data[0]) != 4 ||
		string(page.Data[0]["email"]) != `"peer@example.test"` || string(page.Data[0]["state"]) != `"active"` {
		t.Fatal("roster projection or pagination did not match the member contract")
	}
	next := "?cursor=" + url.QueryEscape(page.Next)
	var peers platform.RosterPage
	requestJSON(t, browser, s.origin, "GET", roster(dept)+next, "", nil, &peers, 200)
	if len(peers.Data) != 2 || peers.Next != "" {
		t.Fatal("the second page did not contain the remaining direct members")
	}
	requestJSON(t, browser, s.origin, "GET", roster(peerDept)+next, "", nil, nil, 400)
	requestJSON(t, browser, s.origin, "GET", roster(peerDept), "", nil, &peers, 200)
	if len(peers.Data) != 1 || peers.Data[0].ID != viewer.ID || peers.Data[0].Email != "" {
		t.Fatal("second direct membership did not have its own roster")
	}
	var me platform.Me
	requestJSON(t, browser, s.origin, "GET", "/v1/management/me", "", nil, &me, 200)
	for _, relation := range me.Memberships {
		if relation.Org == dept {
			requestJSON(t, f.admin, s.origin, "POST", "/v1/management/memberships", "", map[string]any{
				"acting_org_id": dept, "account_id": viewer.ID, "membership_id": relation.ID, "reason": "End direct membership",
			}, nil, 200)
		}
	}
	requestJSON(t, browser, s.origin, "GET", roster(dept)+next, "", nil, nil, 403)
	requestJSON(t, browser, s.origin, "GET", roster(peerDept), "", nil, nil, 200)
}

func TestP03UpgradeBaseline5(t *testing.T) {
	db := databaseAtBaseline(t, p03Migration)
	s := startTestServer(t, "upgrade-p03", db)
	adminPassword := testSecret(24)
	if err := s.platform.Sessions.Initialize(t.Context(), 1, "legacy-admin", "", adminPassword); err != nil {
		t.Fatal(err)
	}
	if count(t, db, "SELECT baseline_version FROM schema_baseline WHERE singleton=1") != 5 {
		t.Fatal("upgrade fixture must start at baseline 5")
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "schemas", "mysql", p03Migration))
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range strings.Split(string(data), ";") {
		if strings.TrimSpace(query) != "" {
			sqlExec(t, db, query)
		}
	}
	if count(t, db, "SELECT baseline_version FROM schema_baseline WHERE singleton=1") != 6 ||
		count(t, db, "SELECT COUNT(*) FROM account WHERE kind='standard' AND login_name='legacy-admin'") != 1 {
		t.Fatal("baseline upgrade did not preserve the administrator as a platform account")
	}
	admin := newBrowser(t)
	loginBrowser(t, admin, s.origin, "legacy-admin", adminPassword, nil)
}
