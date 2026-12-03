package acceptance_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/access"
	"open-auth/internal/authenticator/account"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/platform"
	"open-auth/internal/engine"
)

func p06Me(t *testing.T, s *testServer, browser *http.Client) platform.Me {
	t.Helper()
	var out platform.Me
	requestJSON(t, browser, s.origin, "GET", "/v1/management/me", "", nil, &out, 200)
	return out
}

func p06Alias(t *testing.T, s *testServer, browser *http.Client, name, password, key string, version uint64, status int) operation.Result {
	t.Helper()
	var out operation.Result
	requestJSON(t, browser, s.origin, "POST", "/v1/credentials/login-alias", key, map[string]any{
		"login_alias": name, "current_password": password, "expected_version": fmt.Sprint(version),
	}, &out, status)
	return out
}

func p06Organization(t *testing.T, f m3Fixture, parent, owner uuid.UUID, kind, name string) uuid.UUID {
	t.Helper()
	var org operation.Result
	requestJSON(t, f.admin, f.s.origin, "POST", "/v1/management/organizations", "", map[string]any{
		"parent_id": parent, "candidate_id": owner, "kind": kind, "name": name, "reason": "P06 organization fixture",
	}, &org, 200)
	return org.ID
}

func p06Member(t *testing.T, f m3Fixture, organization, person uuid.UUID) uuid.UUID {
	t.Helper()
	var out operation.Result
	requestJSON(t, f.admin, f.s.origin, "POST", "/v1/management/memberships", "", map[string]any{
		"acting_org_id": organization, "account_id": person, "reason": "P06 direct membership fixture",
	}, &out, 200)
	return out.ID
}

func p06NewEmail(t *testing.T, s *testServer, id uuid.UUID, name string) {
	t.Helper()
	sqlExec(t, s.db, `INSERT INTO email_claim (normalized,display_email,kind,account_id,created_at,verified_at)
		VALUES (?,?,'bound',?,UTC_TIMESTAMP(6),UTC_TIMESTAMP(6))`, strings.ToLower(name), name, id[:])
}

func TestP06AccountsAndCandidates(t *testing.T) {
	f := newM3Fixture(t)
	s := f.s
	other := createTestBase(t, s, f.admin, f.adminPassword, "P06 other base")
	staff := consolePerson(t, f, f.owner.Base, "P06 Approval Subject")
	department := p06Organization(t, f, f.owner.Base, f.owner.ID, "department", "P06 Same Department")
	another := p06Organization(t, f, f.owner.Base, f.owner.ID, "department", "P06 Same Department")
	otherDepartment := p06Organization(t, f, other.owner.Base, other.owner.ID, "department", "P06 Same Department")

	t.Run("A01 identity, self service and managed alias", func(t *testing.T) {
		before := p06Me(t, s, staff.browser)
		p06Alias(t, s, staff.browser, "acceptance-admin", staff.Password, "", before.Version, 409)
		key := uuid.NewString()
		first := p06Alias(t, s, staff.browser, " P06.Staff ", staff.Password, key, before.Version, 200)
		replay := p06Alias(t, s, staff.browser, "p06.staff", staff.Password, key, before.Version, 200)
		if first.Operation != replay.Operation || p06Me(t, s, staff.browser).Alias != "p06.staff" {
			t.Fatal("alias write was not normalized or idempotent")
		}
		p06NewEmail(t, s, staff.id, "P06-StAfF@example.test")
		for _, name := range []string{"P06.STAFF", staff.Login, "p06-staff@example.test"} {
			browser := newBrowser(t)
			loginBrowser(t, browser, s.origin, name, staff.Password, nil)
			if p06Me(t, s, browser).ID != before.ID {
				t.Fatal("login changed the platform identity")
			}
		}
		var cross operation.Result
		requestJSON(t, f.admin, s.origin, "POST", "/v1/management/accounts", "", map[string]string{
			"kind": "cross_base", "display_name": "P06 Cross Base", "reason": "P06 cross-base identity",
		}, &cross, 200)
		browser := newBrowser(t)
		password := setManagedPassword(t, f, browser, cross.ID, "activate")
		version := count(t, s.db, "SELECT version FROM account WHERE id=?", cross.ID[:])
		requestJSON(t, browser, s.origin, "GET", "/v1/management/me", "", nil, nil, 401)
		requestJSON(t, f.admin, s.origin, "POST", "/v1/management/accounts/"+cross.ID.String()+"/login-alias", "", map[string]string{
			"login_alias": "cross-managed", "current_password": f.adminPassword, "expected_version": fmt.Sprint(version), "reason": "Verify managed login alias",
		}, nil, 200)
		registered := f.register(t, "p06-cross")
		client := f.oauth(t, "p06-cross", registered.OIDCSecret)
		verifier := oauth2.GenerateVerifier()
		callback := authorizeApplication(t, browser, s.origin, client.AuthCodeURL(testSecret(16), oidc.Nonce(testSecret(16)),
			oauth2.S256ChallengeOption(verifier)), "CROSS-MANAGED", password)
		token, err := client.Exchange(t.Context(), callback.Query().Get("code"), oauth2.VerifierOption(verifier))
		if err != nil {
			t.Fatal(err)
		}
		var admitted access.Admission
		appCall(t, s, registered.AppCredential, "POST", "/admissions", map[string]string{"access_token": token.AccessToken}, &admitted, 200)
		if admitted.Subject != cross.ID.String() || admitted.Issuer != s.origin {
			t.Fatal("cross-base alias changed the application subject")
		}
	})
	if t.Failed() {
		return
	}

	t.Run("A02 global uniqueness and commit-time binding", func(t *testing.T) {
		clients := []*http.Client{f.user, other.user}
		passwords := []string{f.password, other.password}
		responses := make(chan int, 2)
		for i, browser := range clients {
			version := p06Me(t, s, browser).Version
			go func() {
				data, _ := json.Marshal(map[string]string{"login_alias": " P06-RACE ", "current_password": passwords[i], "expected_version": fmt.Sprint(version)})
				req, _ := http.NewRequestWithContext(t.Context(), "POST", s.origin+"/v1/credentials/login-alias", bytes.NewReader(data))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Idempotency-Key", uuid.NewString())
				req.Header.Set("Origin", s.origin)
				req.Header.Set("X-CSRF-Token", browserCookie(browser, s.origin, "open_auth_csrf"))
				res, err := browser.Do(req)
				if err != nil {
					responses <- 0
					return
				}
				res.Body.Close()
				responses <- res.StatusCode
			}()
		}
		statuses := []int{<-responses, <-responses}
		slices.Sort(statuses)
		if !slices.Equal(statuses, []int{200, 409}) {
			t.Fatalf("concurrent reservations returned %v", statuses)
		}
		t.Log("cross-base same-name claims returned one success and one conflict")

		checked := make(chan struct{})
		release := make(chan struct{})
		a := stoppedLookup{Authority: account.Authority{DB: s.db}, checked: checked, release: release}
		login, err := engine.NewService(s.db, a, s.settings, s.keys)
		if err != nil {
			t.Fatal(err)
		}
		challenge := sha256.Sum256([]byte("P06 password request fixture"))
		start, err := login.StartAuthorization(t.Context(), engine.AuthorizationRequest{
			ClientID: s.settings.OIDC.PlatformClientID, RedirectURI: s.settings.OIDC.PlatformRedirect, ResponseType: "code",
			Scope: "openid", State: "p06-password-state", Nonce: "p06-password-nonce", CodeChallenge: base64.RawURLEncoding.EncodeToString(challenge[:]), ChallengeMethod: "S256",
		}, "")
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			_, err := login.Login(t.Context(), start.Interaction, "p06.staff", staff.Password, "192.0.2.16")
			done <- err
		}()
		select {
		case <-checked:
		case err := <-done:
			t.Fatalf("login did not resolve the alias: %v", err)
		}
		func() {
			defer close(release)
			p06Alias(t, s, staff.browser, "", staff.Password, "", p06Me(t, s, staff.browser).Version, 200)
		}()
		if err := <-done; !errors.Is(err, engine.ErrGrant) {
			t.Fatalf("login committed after its alias was cleared: %v", err)
		}
		p06Alias(t, s, other.user, "p06.staff", other.password, "", p06Me(t, s, other.user).Version, 409)
		p06Alias(t, s, staff.browser, "p06.staff", staff.Password, "", p06Me(t, s, staff.browser).Version, 200)
		fp := s.keys.Make("login-account", staff.id.String())
		if got := count(t, s.db, "SELECT attempts FROM rate_limit_bucket WHERE purpose='login-account' AND bucket_digest=?", fp.Digest[:]); got < 4 {
			t.Fatalf("distinct login identifiers or IPs did not share the same account bucket: %d", got)
		}
	})
	if t.Failed() {
		return
	}

	t.Run("A03 approval scope and exact matching", func(t *testing.T) {
		reauth := s.keys.Make("login-name", "change_login_alias:"+staff.id.String())
		sqlExec(t, s.db, "DELETE FROM rate_limit_bucket WHERE purpose='login-name' AND bucket_digest=?", reauth.Digest[:])
		p06Alias(t, s, staff.browser, "P06.Approval", staff.Password, "", p06Me(t, s, staff.browser).Version, 200)
		var approved operation.Result
		requestJSON(t, staff.browser, s.origin, "POST", "/v1/management/membership-requests", "", map[string]any{
			"kind": "join", "target_org_id": department, "reason": "Locate this approval by stable identity",
		}, &approved, 200)
		readPage := func(browser *http.Client, org uuid.UUID, q, side, cursor string, status int) platform.Page[platform.RequestView] {
			t.Helper()
			var page platform.Page[platform.RequestView]
			params := url.Values{"acting_org_id": {org.String()}, "q": {q}, "side": {side}, "cursor": {cursor}}
			requestJSON(t, browser, s.origin, "GET", "/v1/management/requests/page?"+params.Encode(), "", nil, &page, status)
			return page
		}
		for _, query := range []string{"P06.APPROVAL", staff.Login} {
			page := readPage(f.user, department, query, "target", "", 200)
			if len(page.Data) != 1 || page.Data[0].ID != approved.ID {
				t.Fatal("exact query missed the scoped approval")
			}
		}
		for _, pair := range [][2]string{{"p06.approva", "target"}, {"p06.staff", "target"}, {"p06.approval", "source"}} {
			if page := readPage(f.user, department, pair[0], pair[1], "", 200); len(page.Data) != 0 {
				t.Fatal("partial alias or wrong side matched")
			}
		}
		if page := readPage(other.user, otherDepartment, "p06.approval", "target", "", 200); len(page.Data) != 0 {
			t.Fatal("approval from another duty scope was visible")
		}
		var reg uuid.UUID
		for range 51 {
			reg = uuid.New()
			sqlExec(t, s.db, `INSERT INTO approval_request (id,kind,declared_base_id,target_org_id,requested_display_name,state,created_at,expires_at)
				VALUES (?,'register',?,?,'P06 Application Fixture','pending',UTC_TIMESTAMP(6),TIMESTAMPADD(DAY,1,UTC_TIMESTAMP(6)))`, reg[:], f.owner.Base[:], department[:])
			sqlExec(t, s.db, "INSERT INTO approval_step (request_id,side,org_id) VALUES (?,'target',?)", reg[:], department[:])
		}
		first := readPage(f.user, department, "Application Fixture", "target", "", 200)
		if len(first.Data) != 50 || first.Next == "" || len(readPage(f.user, department, reg.String(), "target", "", 200).Data) != 1 {
			t.Fatal("pending registration query did not match by display name and ID before paging")
		}
		_ = readPage(f.user, department, reg.String(), "target", first.Next, 400)
		requestJSON(t, f.user, s.origin, "POST", "/v1/management/requests/"+approved.ID.String()+"/decisions", "", map[string]any{
			"acting_org_id": department, "side": "target", "decision": "approve", "expected_version": "2", "reason": "Reject the stale approval version",
		}, nil, 409)
		requestJSON(t, f.user, s.origin, "POST", "/v1/management/requests/"+approved.ID.String()+"/decisions", "", map[string]any{
			"acting_org_id": department, "side": "target", "decision": "approve", "expected_version": "1", "reason": "Approve the scoped identity",
		}, nil, 200)
	})

	t.Run("A04 contacts and CSV", func(t *testing.T) {
		sqlExec(t, s.db, "UPDATE account SET phone='010-55550100' WHERE id=?", staff.id[:])
		path := "/v1/management/accounts?acting_org_id=" + department.String() + "&q=p06.approval"
		var page platform.MembersPage
		requestJSON(t, f.user, s.origin, "GET", path, "", nil, &page, 200)
		if len(page.Data) != 1 || page.Data[0].Phone != "010-55550100" || page.Data[0].Email != "P06-StAfF@example.test" || page.Data[0].Alias != "p06.approval" {
			t.Fatal("authorized list did not return exact current contact values")
		}
		requestJSON(t, f.admin, s.origin, "GET", "/v1/management/accounts?q=p06.approval", "", nil, &page, 200)
		if len(page.Data) != 1 || page.Data[0].ID != staff.id {
			t.Fatal("system directory alias search failed")
		}
		requestJSON(t, staff.browser, s.origin, "GET", path, "", nil, nil, 403)
		res, err := f.user.Get(s.origin + strings.Replace(path, "/accounts?", "/accounts/export?", 1))
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(res.Body)
		assertStatus(t, res, 200)
		if bytes.Contains(data, []byte("55550100")) || bytes.Contains(data, []byte("example.test")) || bytes.Contains(data, []byte("p06.approval")) {
			t.Fatal("contact fields escaped the approved CSV projection")
		}
		sqlExec(t, s.db, "DELETE FROM email_claim WHERE account_id=? AND kind='bound'", staff.id[:])
		sqlExec(t, s.db, `INSERT INTO email_claim (normalized,display_email,kind,account_id,created_at,expires_at)
			VALUES ('unverified-p06@example.test','unverified-p06@example.test','reservation',?,UTC_TIMESTAMP(6),TIMESTAMPADD(DAY,1,UTC_TIMESTAMP(6)))`, staff.id[:])
		page = platform.MembersPage{}
		requestJSON(t, f.user, s.origin, "GET", path, "", nil, &page, 200)
		if len(page.Data) != 1 || page.Data[0].Email != "" {
			t.Fatal("a reserved or removed email appeared as verified")
		}
		p06NewEmail(t, s, staff.id, "updated-p06@example.test")
		requestJSON(t, f.user, s.origin, "GET", path, "", nil, &page, 200)
		if page.Data[0].Email != "updated-p06@example.test" {
			t.Fatal("current verified replacement was not projected")
		}
		var roster struct{ Data []map[string]any }
		requestJSON(t, staff.browser, s.origin, "GET", "/v1/management/me/organizations/"+department.String()+"/members", "", nil, &roster, 200)
		if len(roster.Data) != 1 || roster.Data[0]["email"] != "updated-p06@example.test" || len(roster.Data[0]) != 4 {
			t.Fatal("ordinary member roster did not preserve its minimal projection")
		}
	})

	t.Run("A05 scoped path search and large candidate set", func(t *testing.T) {
		var open platform.Page[platform.OrganizationCandidate]
		requestJSON(t, newBrowser(t), s.origin, "GET", "/v1/registration/organization-candidates?q=P06+Same+Department", "", nil, &open, 200)
		if len(open.Data) != 3 {
			t.Fatalf("public department search counted %d", len(open.Data))
		}
		for _, row := range open.Data {
			if row.Ambiguous != (row.ID == department || row.ID == another) || row.Path == "" {
				t.Fatal("same-path candidates did not provide the expected disambiguation")
			}
		}
		var last uuid.UUID
		for i := range 252 {
			last = uuid.New()
			sqlExec(t, s.db, "INSERT INTO organization (id,parent_id,kind,name,state) VALUES (?,?,'group',?,'active')", last[:], department[:], fmt.Sprintf("P06 Candidate %03d", i))
		}
		cursor, total := "", 0
		path := "/v1/management/organization-candidates?action=join&q=" + url.QueryEscape("P06 Same Department / P06 Candidate")
		for {
			var page platform.Page[platform.OrganizationCandidate]
			requestJSON(t, staff.browser, s.origin, "GET", path+"&cursor="+url.QueryEscape(cursor), "", nil, &page, 200)
			total += len(page.Data)
			if page.Next == "" {
				break
			}
			cursor = page.Next
		}
		if total != 252 {
			t.Fatalf("scoped path search returned %d of 252 candidates", total)
		}
		sqlExec(t, s.db, "UPDATE organization SET state='archived' WHERE id=?", last[:])
		requestJSON(t, staff.browser, s.origin, "POST", "/v1/management/membership-requests", "", map[string]any{
			"kind": "join", "target_org_id": last, "reason": "The candidate was archived after selection",
		}, nil, 409)
	})

	t.Run("A01-A02 system configuration alias", func(t *testing.T) {
		if err := s.platform.Sessions.Initialize(t.Context(), 2, "p06.approval", "", f.adminPassword); !errors.Is(err, authenticator.ErrConflict) {
			t.Fatalf("deployment login bypassed the existing alias reservation: %v", err)
		}
		if err := s.platform.Sessions.Initialize(t.Context(), 2, "acceptance-admin", "p06.staff", f.adminPassword); !errors.Is(err, authenticator.ErrConflict) {
			t.Fatalf("system alias accepted another account's claim: %v", err)
		}
		if err := s.platform.Sessions.Initialize(t.Context(), 2, "acceptance-admin", "P06-Root", f.adminPassword); err != nil {
			t.Fatal(err)
		}
		if err := s.platform.Sessions.Initialize(t.Context(), 2, "acceptance-admin", "different-root", f.adminPassword); err == nil {
			t.Fatal("same bootstrap version accepted a different alias")
		}
		browser := newBrowser(t)
		loginBrowser(t, browser, s.origin, "P06-ROOT", f.adminPassword, nil)
		if who := p06Me(t, s, browser); !who.System || who.Alias != "p06-root" {
			t.Fatal("versioned alias did not preserve the sole administrator")
		}
	})
}

type stoppedLookup struct {
	account.Authority
	checked chan struct{}
	release chan struct{}
}

func (a stoppedLookup) FindLogin(ctx context.Context, name string) (uuid.UUID, error) {
	id, err := a.Authority.FindLogin(ctx, name)
	close(a.checked)
	select {
	case <-a.release:
		return id, err
	case <-ctx.Done():
		return uuid.Nil, ctx.Err()
	}
}
