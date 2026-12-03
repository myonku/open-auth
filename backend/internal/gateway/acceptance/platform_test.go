package acceptance_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/access"
	"open-auth/internal/authenticator/application"
	"open-auth/internal/authenticator/credential"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/platform"
)

func TestIdentityAndPlatformSessions(t *testing.T) {
	server := newTestServer(t, "platform-test")
	db, origin, p := server.db, server.origin, server.platform
	ctx := t.Context()
	const oldAdmin = "first-admin"
	adminPassword := testSecret(24)
	if err := p.Sessions.Initialize(ctx, 1, oldAdmin, "", adminPassword); err != nil {
		t.Fatal(err)
	}
	if err := p.Sessions.Initialize(ctx, 1, oldAdmin, "", adminPassword); err != nil {
		t.Fatal(err)
	}
	if count(t, db, "SELECT COUNT(*) FROM system_admin") != 1 || count(t, db, "SELECT COUNT(*) FROM password_credential WHERE hash_version=1") != 1 {
		t.Fatal("identical retry reset the password or added an administrator")
	}
	admin := newBrowser(t)
	loginBrowser(t, admin, origin, oldAdmin, adminPassword, func() { server.rebuild(t); p = server.platform })
	var me platform.Me
	requestJSON(t, admin, origin, "GET", "/v1/management/me", "", nil, &me, 200)
	if !me.System {
		t.Fatal("administrator session is missing")
	}
	requestJSON(t, newBrowser(t), origin, "GET", "/v1/management/me", "", nil, nil, 401)

	newPerson := func(actor *http.Client, org uuid.UUID, name, email string) operation.Result {
		var out operation.Result
		requestJSON(t, actor, origin, "POST", "/v1/management/accounts", "", map[string]any{
			"acting_org_id": org, "display_name": name, "email": email, "reason": "验收代建",
		}, &out, 200)
		return out
	}
	issue := func(actor *http.Client, id, org uuid.UUID, password, purpose, key string) operation.Result {
		var out operation.Result
		requestJSON(t, actor, origin, "POST", "/v1/management/accounts/"+id.String()+"/credential-actions", key, map[string]any{
			"acting_org_id": org, "purpose": purpose, "channel": "in_person", "identity_verified": true, "current_password": password, "reason": "已核验本人",
		}, &out, 200)
		return out
	}
	redeem := func(code, password, key string, status int) {
		requestJSON(t, newBrowser(t), origin, "POST", "/v1/credentials/actions/redeem", key, map[string]any{"action_code": code, "new_password": password}, nil, status)
	}
	candidate := newPerson(admin, uuid.Nil, "基地管理员", "")
	invitePass := testSecret(24)
	initial := issue(admin, candidate.ID, uuid.Nil, adminPassword, "activate", uuid.NewString())
	redeem(initial.Action, invitePass, "", 200)
	if count(t, db, "SELECT COUNT(*) FROM mail_delivery") != 0 {
		t.Fatal("in-person activation created a mail job")
	}
	baseAdmin := newBrowser(t)
	loginBrowser(t, baseAdmin, origin, candidate.Login, invitePass, nil)
	var invite operation.Result
	requestJSON(t, admin, origin, "POST", "/v1/management/organizations", "", map[string]any{"name": "验收基地", "kind": "base",
		"parent_id": uuid.Nil, "candidate_id": candidate.ID, "reason": "建立基地", "initial_membership": false}, &invite, 200)
	decision := func(actor *http.Client, req, org uuid.UUID, side, choice string, version uint64, status int) {
		requestJSON(t, actor, origin, "POST", "/v1/management/requests/"+req.String()+"/decisions", "", map[string]any{
			"acting_org_id": org, "side": side, "decision": choice, "expected_version": strconv.FormatUint(version, 10), "reason": "验收审批",
		}, nil, status)
	}
	decision(admin, invite.ID, uuid.Nil, "system", "approve", 1, 409)
	decision(baseAdmin, invite.ID, uuid.Nil, "", "accept", 1, 200)
	decision(admin, invite.ID, uuid.Nil, "system", "approve", 2, 200)
	var baseMe platform.Me
	requestJSON(t, baseAdmin, origin, "GET", "/v1/management/me", "", nil, &baseMe, 200)
	base := baseMe.Base
	if base == uuid.Nil || len(baseMe.Duties) != 1 || len(baseMe.Memberships) != 0 {
		t.Fatal("bootstrap did not commit the specified relations")
	}

	employee := newPerson(baseAdmin, base, "组织成员", "")
	key := uuid.NewString()
	activation := issue(baseAdmin, employee.ID, base, invitePass, "activate", key)
	again := issue(baseAdmin, employee.ID, base, invitePass, "activate", key)
	if activation.Action == "" || again.Action != "" || again.ID != activation.ID || !again.SecretUnavailable {
		t.Fatal("action receipt replay disclosed the secret or changed the action")
	}
	var receipt operation.Result
	requestJSON(t, baseAdmin, origin, "GET", "/v1/management/operations/by-key/"+key, "", nil, &receipt, 200)
	if receipt.ID != activation.ID || receipt.Action != "" || !receipt.SecretUnavailable {
		t.Fatal("operation query changed or disclosed the credential")
	}
	requestJSON(t, baseAdmin, origin, "POST", "/v1/management/accounts/"+employee.ID.String()+"/credential-actions", key, map[string]any{
		"acting_org_id": base, "purpose": "activate", "channel": "in_person", "identity_verified": true, "current_password": invitePass, "reason": "different request",
	}, nil, 409)
	employeePass := testSecret(24)
	redeem(activation.Action, employeePass, "", 200)
	redeem(activation.Action, employeePass, "", 400)
	employeeBrowser := newBrowser(t)
	loginBrowser(t, employeeBrowser, origin, employee.Login, employeePass, nil)
	createOrg := func(parent uuid.UUID, kind string, candidate uuid.UUID, actor *http.Client, status int) uuid.UUID {
		var out operation.Result
		requestJSON(t, actor, origin, "POST", "/v1/management/organizations", "", map[string]any{"name": "验收 " + kind, "kind": kind,
			"parent_id": parent, "candidate_id": candidate, "reason": "建立子组织"}, &out, status)
		return out.ID
	}
	department := createOrg(base, "department", employee.ID, baseAdmin, 200)
	createOrg(base, "group", employee.ID, baseAdmin, 409)
	// The administrator can delegate a child to another active account in the base.
	groupLead := newPerson(admin, base, "工作组管理员", "lead@example.test")
	getMail := func(address string) credential.DeliveryMail {
		t.Helper()
		m, err := p.Credentials.PendingMail(ctx)
		if err != nil || m.Recipient != address || !m.Sendable() {
			t.Fatalf("mail work missing for %s: %v", address, err)
		}
		if err := p.Credentials.FinishMail(ctx, m, nil); err != nil {
			t.Fatal(err)
		}
		return m
	}
	codeFromMail := func(m credential.DeliveryMail) string {
		_, raw, _ := strings.Cut(m.Body, "#code=")
		if len(raw) != 43 {
			t.Fatal("missing opaque mail code")
		}
		return raw
	}
	leadPass := testSecret(24)
	redeem(codeFromMail(getMail("lead@example.test")), leadPass, "", 200)
	leadBrowser := newBrowser(t)
	loginBrowser(t, leadBrowser, origin, "LEAD@example.test", leadPass, nil)
	group := createOrg(department, "group", groupLead.ID, employeeBrowser, 200)
	worker := newPerson(leadBrowser, group, "业务使用人", "")
	workerPass := testSecret(24)
	replaced := issue(leadBrowser, worker.ID, group, leadPass, "activate", "")
	workerAction := issue(leadBrowser, worker.ID, group, leadPass, "activate", "")
	redeem(replaced.Action, workerPass, "", 400)
	redeem(workerAction.Action, workerPass, "", 200)
	workerBrowser := newBrowser(t)
	loginBrowser(t, workerBrowser, origin, worker.Login, workerPass, nil)
	var scopedMembers platform.MembersPage
	needle := url.QueryEscape(worker.Login)
	requestJSON(t, baseAdmin, origin, "GET", "/v1/management/accounts?acting_org_id="+base.String()+"&q="+needle, "", nil, &scopedMembers, 200)
	if len(scopedMembers.Data) != 0 {
		t.Fatal("base duty exposed a descendant's direct member")
	}
	requestJSON(t, baseAdmin, origin, "GET", "/v1/management/accounts/export?acting_org_id="+group.String(), "", nil, nil, 403)
	summary := resourceRequest(t, baseAdmin, origin, "GET", "/v1/management/accounts/export?acting_org_id="+base.String()+"&q="+needle, "", "", "", "", nil)
	data, err := io.ReadAll(summary.Body)
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, summary, 200)
	if strings.Contains(string(data), worker.Login) {
		t.Fatal("member summary exceeded the direct-member scope")
	}
	requestJSON(t, admin, origin, "GET", "/v1/management/accounts?q="+needle, "", nil, &scopedMembers, 200)
	if len(scopedMembers.Data) != 1 || scopedMembers.Data[0].ID != worker.ID {
		t.Fatal("system directory did not find the account")
	}

	registerApp := func(key string) operation.Result {
		var out operation.Result
		requestJSON(t, admin, origin, "POST", "/v1/management/registrations", "", map[string]any{
			"base_id": base, "app_key": key, "name": "App " + key, "client_id": "client-" + key, "audience": "api-" + key, "redirect_uri": origin + "/cb/" + key,
			"ttl_seconds": 86400, "directory_preset": "production", "reason": "登记验收应用",
		}, &out, 200)
		return out
	}
	appA, appB := registerApp("a"), registerApp("b")
	sources := func(actor *http.Client, app, org uuid.UUID) []application.SourceView {
		var list []application.SourceView
		requestJSON(t, actor, origin, "GET", "/v1/management/registrations/"+app.String()+"/sources?acting_org_id="+org.String(), "", nil, &list, 200)
		return list
	}
	root := sources(baseAdmin, appA.ID, base)[0]
	grant := func(actor *http.Client, org, target, upstream uuid.UUID, kind string) operation.Result {
		var out operation.Result
		requestJSON(t, actor, origin, "POST", "/v1/management/grants", "", map[string]any{
			"acting_org_id": org, "registration_id": appA.ID, "upstream_id": upstream, "target_org_id": target, "kind": kind, "reason": "资格测试",
		}, &out, 200)
		return out
	}
	branch := grant(baseAdmin, base, department, root.ID, "distribution")
	grant(employeeBrowser, department, group, branch.ID, "org_use")
	direct := grant(baseAdmin, base, group, root.ID, "org_use")
	provider, err := oidc.NewProvider(ctx, origin)
	if err != nil {
		t.Fatal(err)
	}
	exchange := func(client *http.Client, key, secret string) (*oauth2.Token, error) {
		t.Helper()
		c := oauth2.Config{ClientID: "client-" + key, ClientSecret: secret, Endpoint: provider.Endpoint(), RedirectURL: origin + "/cb/" + key, Scopes: []string{"openid"}}
		verifier := oauth2.GenerateVerifier()
		res, err := client.Get(c.AuthCodeURL(testSecret(12), oidc.Nonce(testSecret(12)), oauth2.S256ChallengeOption(verifier)))
		if err != nil {
			t.Fatal(err)
		}
		assertStatus(t, res, 303)
		next, err := res.Location()
		if err != nil {
			t.Fatal(err)
		}
		return c.Exchange(ctx, next.Query().Get("code"), oauth2.VerifierOption(verifier))
	}
	token, err := exchange(workerBrowser, "a", appA.OIDCSecret)
	if err != nil {
		t.Fatal("A denied eligible member", err)
	}
	if _, err := exchange(workerBrowser, "b", appB.OIDCSecret); err == nil {
		t.Fatal("B issued tokens without a use source")
	}
	var admission access.Admission
	requestAdmission(t, origin, "/v2/application/admissions", appA.AppCredential, map[string]string{"access_token": token.AccessToken}, &admission, 200)
	requestJSON(t, workerBrowser, origin, "POST", "/v1/platform/logout", "", map[string]string{}, nil, 204)
	requestJSON(t, workerBrowser, origin, "GET", "/v1/management/me", "", nil, nil, 401)
	var renewed access.Admission
	requestAdmission(t, origin, "/v2/application/admissions/renew", appA.AppCredential, map[string]string{"admission_ref": admission.Reference}, &renewed, 200)
	if renewed.Subject != admission.Subject || renewed.Reference == admission.Reference {
		t.Fatal("invalid renewed admission")
	}
	revoke := func(id uuid.UUID, status int) {
		requestJSON(t, baseAdmin, origin, "POST", "/v1/management/grants/"+id.String()+"/revoke", "", map[string]any{
			"acting_org_id": base, "immediate": true, "reason": "撤销测试",
		}, nil, status)
	}
	revoke(root.ID, 403)
	revoke(branch.ID, 200)
	var stillAllowed access.Admission
	requestAdmission(t, origin, "/v2/application/admissions/renew", appA.AppCredential, map[string]string{"admission_ref": renewed.Reference}, &stillAllowed, 200)
	revoke(direct.ID, 200)
	requestAdmission(t, origin, "/v2/application/admissions/renew", appA.AppCredential, map[string]string{"admission_ref": stillAllowed.Reference}, nil, 403)
	grant(baseAdmin, base, department, root.ID, "distribution")
	requestAdmission(t, origin, "/v2/application/admissions/renew", appA.AppCredential, map[string]string{"admission_ref": stillAllowed.Reference}, nil, 403)
	if count(t, db, "SELECT COUNT(*) FROM outbox_event WHERE event_type='access_revoked'") != 1 {
		t.Fatal("immediate revocation did not persist exactly one change for the known app subject")
	}

	testMembership := func() {
		loginBrowser(t, workerBrowser, origin, worker.Login, workerPass, nil)
		var owner platform.Me
		requestJSON(t, workerBrowser, origin, "GET", "/v1/management/me", "", nil, &owner, 200)
		var transfer operation.Result
		requestJSON(t, workerBrowser, origin, "POST", "/v1/management/membership-requests", "", map[string]any{
			"kind": "transfer", "target_org_id": department, "old_membership_id": owner.Memberships[0].ID, "reason": "调动",
		}, &transfer, 200)
		decision(workerBrowser, transfer.ID, group, "source", "approve", 1, 403)
		decision(baseAdmin, transfer.ID, department, "target", "approve", 1, 403)
		decision(leadBrowser, transfer.ID, group, "source", "approve", 1, 200)
		decision(employeeBrowser, transfer.ID, department, "target", "approve", 1, 409)
		decision(employeeBrowser, transfer.ID, department, "target", "approve", 2, 200)
		requestJSON(t, workerBrowser, origin, "GET", "/v1/management/me", "", nil, &owner, 200)
		if len(owner.Memberships) != 1 || owner.Memberships[0].Org != department {
			t.Fatal("transfer did not replace exactly one membership")
		}
		var leave operation.Result
		requestJSON(t, workerBrowser, origin, "POST", "/v1/management/membership-requests", "", map[string]any{
			"kind": "leave", "old_membership_id": owner.Memberships[0].ID, "reason": "测试退出",
		}, &leave, 200)
		decision(employeeBrowser, leave.ID, department, "source", "approve", 1, 200)
		requestJSON(t, workerBrowser, origin, "GET", "/v1/management/me", "", nil, &owner, 200)
		if len(owner.Memberships) != 0 || owner.Base != base {
			t.Fatal("exiting the last relationship removed the base restriction")
		}
		var rejoin operation.Result
		requestJSON(t, workerBrowser, origin, "POST", "/v1/management/membership-requests", "", map[string]any{
			"kind": "join", "target_org_id": group, "reason": "加入原基地",
		}, &rejoin, 200)
		decision(leadBrowser, rejoin.ID, group, "target", "approve", 1, 200)
	}
	testMembership()
	newWorkerPassword := testSecret(24)
	requestJSON(t, workerBrowser, origin, "POST", "/v1/credentials/password", "", map[string]string{
		"current_password": workerPass, "new_password": newWorkerPassword,
	}, nil, 200)
	requestJSON(t, workerBrowser, origin, "GET", "/v1/management/me", "", nil, nil, 401)
	loginBrowser(t, workerBrowser, origin, worker.Login, newWorkerPassword, nil)

	public := newBrowser(t)
	requestJSON(t, public, origin, "POST", "/v1/registration/email-verifications", "", map[string]string{"email": "registration@example.test"}, nil, 202)
	regCode := codeFromMail(getMail("registration@example.test"))
	queryRegistration := func(code string, status int) operation.Result {
		t.Helper()
		var out operation.Result
		requestJSON(t, public, origin, "POST", "/v1/registration/requests/status", "", map[string]string{"verification_code": code}, &out, status)
		return out
	}
	submitRegistration := func(code, display, key string, status int) operation.Result {
		t.Helper()
		var out operation.Result
		requestJSON(t, public, origin, "POST", "/v1/registration/requests", key, map[string]any{
			"verification_code": code, "display_name": display, "organization_id": department,
		}, &out, status)
		return out
	}
	queryRegistration(regCode, 404)
	regKey := uuid.NewString()
	reg := submitRegistration(regCode, "自助注册", regKey, 202)
	replayed := submitRegistration(regCode, "自助注册", regKey, 202)
	if replayed.ID != reg.ID || replayed.Operation != reg.Operation {
		t.Fatal("registration retry did not return the original receipt")
	}
	submitRegistration(regCode, "更改显示名", regKey, 409)
	queried := queryRegistration(regCode, 200)
	if queried.ID != reg.ID || queried.State != "pending" {
		t.Fatal("verified registration status mismatch")
	}
	decision(employeeBrowser, reg.ID, department, "target", "approve", 1, 200)
	regPassword := testSecret(24)
	resetRegistration := codeFromMail(getMail("registration@example.test"))
	if _, err := db.Exec(`CREATE TRIGGER reject_credential_audit BEFORE INSERT ON audit_entry FOR EACH ROW
		BEGIN IF NEW.action='redeem_activate' THEN SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='credential rollback test'; END IF; END`); err != nil {
		t.Fatal(err)
	}
	redemptionKey := uuid.NewString()
	redeem(resetRegistration, regPassword, redemptionKey, 503)
	if _, err := db.Exec("DROP TRIGGER reject_credential_audit"); err != nil {
		t.Fatal(err)
	}
	redeem(resetRegistration, regPassword, redemptionKey, 200)
	redeem(resetRegistration, regPassword, redemptionKey, 200)
	redeem(resetRegistration, regPassword, "", 400)
	requestJSON(t, public, origin, "POST", "/v1/registration/email-verifications", "", map[string]string{"email": "registration@example.test"}, nil, 202)
	if count(t, db, "SELECT COUNT(*) FROM mail_delivery WHERE kind='verify_address' AND recipient='registration@example.test'") != 1 {
		t.Fatal("an already bound address received a new registration verification")
	}

	requestJSON(t, public, origin, "POST", "/v1/registration/email-verifications", "", map[string]string{"email": "withdraw@example.test"}, nil, 202)
	withdrawCode := codeFromMail(getMail("withdraw@example.test"))
	withdrawing := submitRegistration(withdrawCode, "撤回申请", "", 202)
	if _, err := db.Exec(`UPDATE registration_verification_session SET created_at=TIMESTAMPADD(MINUTE,-29,UTC_TIMESTAMP(6)),
		expires_at=TIMESTAMPADD(SECOND,-1,UTC_TIMESTAMP(6)) WHERE submitted_request_id=?`, withdrawing.ID[:]); err != nil {
		t.Fatal(err)
	}
	queryRegistration(withdrawCode, 404)
	requestJSON(t, public, origin, "POST", "/v1/registration/email-verifications", "", map[string]string{"email": "withdraw@example.test"}, nil, 202)
	newCode := codeFromMail(getMail("withdraw@example.test"))
	requestsBefore := count(t, db, "SELECT COUNT(*) FROM approval_request WHERE kind='register'")
	duplicateKey := uuid.NewString()
	duplicate := submitRegistration(newCode, "重复申请", duplicateKey, 202)
	if duplicate.State != "accepted" || duplicate.ID != uuid.Nil || count(t, db, "SELECT COUNT(*) FROM approval_request WHERE kind='register'") != requestsBefore {
		t.Fatal("an occupied address disclosed or created a registration request")
	}
	submitRegistration(newCode, "更改重复申请", duplicateKey, 409)
	for range 2 {
		refreshed := queryRegistration(newCode, 200)
		if refreshed.ID != withdrawing.ID || refreshed.State != "pending" {
			t.Fatal("new verification code did not recover the original pending application")
		}
	}
	requestJSON(t, public, origin, "POST", "/v1/registration/email-verifications", "", map[string]string{"email": "withdraw@example.test"}, nil, 202)
	latestCode := codeFromMail(getMail("withdraw@example.test"))
	if refreshed := queryRegistration(latestCode, 200); refreshed.ID != withdrawing.ID {
		t.Fatal("re-verification replaced the pending application")
	}
	queryRegistration(newCode, 404)
	requestJSON(t, public, origin, "POST", "/v1/registration/requests/withdraw", "", map[string]string{"verification_code": newCode}, nil, 404)
	requestJSON(t, public, origin, "POST", "/v1/registration/requests/withdraw", "", map[string]string{"verification_code": latestCode}, nil, 200)
	queried = queryRegistration(latestCode, 200)
	if queried.State != "withdrawn" || count(t, db, "SELECT COUNT(*) FROM email_claim WHERE normalized='withdraw@example.test'") != 0 {
		t.Fatal("withdrawal did not release the verified registration claim")
	}

	requestJSON(t, public, origin, "POST", "/v1/credentials/recovery", "", map[string]string{"email": "not-registered@example.test"}, nil, 202)
	requestJSON(t, public, origin, "POST", "/v1/credentials/recovery", "", map[string]string{"email": "lead@example.test"}, nil, 202)
	reset := codeFromMail(getMail("lead@example.test"))
	changed := testSecret(24)
	redeem(reset, changed, "", 200)
	requestJSON(t, leadBrowser, origin, "GET", "/v1/management/me", "", nil, nil, 401)
	loginBrowser(t, leadBrowser, origin, groupLead.Login, changed, nil)
	requestJSON(t, leadBrowser, origin, "POST", "/v1/credentials/email-verifications", "", map[string]string{"email": "lead2@example.test", "current_password": changed}, nil, 200)
	bind := codeFromMail(getMail("lead2@example.test"))
	requestJSON(t, leadBrowser, origin, "POST", "/v1/credentials/email-binding", "", map[string]string{"email": "lead2@example.test", "current_password": changed, "verification_code": bind}, nil, 200)
	getMail("lead@example.test")
	requestJSON(t, leadBrowser, origin, "GET", "/v1/management/me", "", nil, nil, 401)
	loginBrowser(t, leadBrowser, origin, "lead2@example.test", changed, nil)
	requestJSON(t, leadBrowser, origin, "POST", "/v1/credentials/email-binding", "", map[string]string{"current_password": changed}, nil, 200)
	getMail("lead2@example.test")
	loginBrowser(t, leadBrowser, origin, groupLead.Login, changed, nil)
	var rebound platform.Me
	requestJSON(t, leadBrowser, origin, "GET", "/v1/management/me", "", nil, &rebound, 200)
	if rebound.ID != groupLead.ID || rebound.Email != "" {
		t.Fatal("email change altered the stable identity or kept old binding")
	}

	var delegated operation.Result
	requestJSON(t, admin, origin, "POST", "/v1/management/accounts/"+groupLead.ID.String()+"/credential-actions", "", map[string]any{
		"purpose": "change", "channel": "email", "email": "delegated@example.test", "identity_verified": true, "current_password": adminPassword, "reason": "核验后代办邮箱",
	}, &delegated, 200)
	if delegated.Action != "" || delegated.State != "mail_pending" {
		t.Fatal("delegated email change returned unexpected material")
	}
	delegatedMail := getMail("delegated@example.test")
	if !strings.Contains(delegatedMail.Body, "/credentials/email-confirm#") {
		t.Fatal("delegated mail opens the wrong confirmation page")
	}
	delegatedCode := codeFromMail(delegatedMail)
	requestJSON(t, public, origin, "POST", "/v1/credentials/email-actions/redeem", "", map[string]string{"action_code": delegatedCode}, nil, 200)
	requestJSON(t, public, origin, "POST", "/v1/credentials/email-actions/redeem", "", map[string]string{"action_code": delegatedCode}, nil, 400)
	loginBrowser(t, leadBrowser, origin, "delegated@example.test", changed, nil)

	// Finishing two removals concurrently must leave one live duty.
	dutyActor, err := p.Sessions.Authenticate(ctx, browserCookie(employeeBrowser, origin, "open_auth_management"), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.ChangeDuty(ctx, dutyActor, uuid.NewString(), platform.DutyChange{Org: department, Target: group, Account: worker.ID, Reason: "第二位管理人"}); err != nil {
		t.Fatal(err)
	}
	var one, two uuid.UUID
	if err := db.QueryRow("SELECT id FROM admin_duty WHERE org_id=? AND account_id=? AND live_slot=1", group[:], groupLead.ID[:]).Scan(&one); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT id FROM admin_duty WHERE org_id=? AND account_id=? AND live_slot=1", group[:], worker.ID[:]).Scan(&two); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, target := range []uuid.UUID{one, two} {
		go func() {
			<-start
			_, err := p.ChangeDuty(ctx, dutyActor, uuid.NewString(), platform.DutyChange{Org: department, Target: group, Remove: target, Reason: "并发免职"})
			results <- err
		}()
	}
	close(start)
	first, second := <-results, <-results
	if !((first == nil && errors.Is(second, authenticator.ErrLastDuty)) || (second == nil && errors.Is(first, authenticator.ErrLastDuty))) {
		t.Fatal("concurrent removals did not leave a sole administrator", first, second)
	}
	var last uuid.UUID
	var version uint64
	if err := db.QueryRow(`SELECT a.id,a.version FROM admin_duty d JOIN account a ON a.id=d.account_id WHERE d.org_id=? AND d.live_slot=1`, group[:]).Scan(&last, &version); err != nil {
		t.Fatal(err)
	}
	requestJSON(t, admin, origin, "POST", "/v1/management/accounts/"+last.String()+"/status", "", map[string]any{
		"state": "active", "frozen": true, "expected_version": fmt.Sprint(version), "reason": "实名应急代管",
	}, nil, 200)
	if count(t, db, "SELECT COUNT(*) FROM organization_custody WHERE live_slot=1") != 1 {
		t.Fatal("missing emergency custody record")
	}

	admin2 := testSecret(24)
	if err := p.Sessions.Initialize(ctx, 2, "recovered-admin", "", admin2); err != nil {
		t.Fatal(err)
	}
	if err := p.Sessions.Initialize(ctx, 1, oldAdmin, "", adminPassword); !errors.Is(err, authenticator.ErrConflict) {
		t.Fatal("older recovery inputs accepted", err)
	}
	requestJSON(t, admin, origin, "GET", "/v1/management/me", "", nil, nil, 401)
	loginBrowser(t, admin, origin, "recovered-admin", admin2, nil)
	var current platform.Me
	requestJSON(t, admin, origin, "GET", "/v1/management/me", "", nil, &current, 200)
	if current.ID != me.ID || !current.System {
		t.Fatal("administrator recovery changed the stable identity")
	}
}
