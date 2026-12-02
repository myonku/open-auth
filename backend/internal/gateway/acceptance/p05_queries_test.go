package acceptance_test

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"open-auth/internal/authenticator/application"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/platform"
)

func TestP05ConsoleQueries(t *testing.T) {
	f := newM3Fixture(t)
	s := f.s
	other := createTestBase(t, s, f.admin, f.adminPassword, "P05 Other Base")
	manager := consolePerson(t, f, f.owner.Base, "P05 Approver")
	member := consolePerson(t, f, f.owner.Base, "P05 Read-only Member")
	var dept operation.Result
	requestJSON(t, f.user, s.origin, "POST", "/v1/management/organizations", "", map[string]any{
		"parent_id": f.owner.Base, "candidate_id": manager.id, "kind": "department", "name": "P05 Department",
	}, &dept, 200)
	organizationID := dept.ID.String()
	scope := "acting_org_id=" + organizationID
	const management = "/v1/management/"

	t.Run("A04 activation queue uses live facts and capability", func(t *testing.T) {
		add := func(name, kind, email string, org uuid.UUID) operation.Result {
			t.Helper()
			var out operation.Result
			requestJSON(t, f.admin, s.origin, "POST", management+"accounts", "", map[string]any{
				"acting_org_id": org, "display_name": name, "email": email, "kind": kind, "reason": "P05 create pending fixture",
			}, &out, 200)
			return out
		}
		inPerson := add("P05 In Person", "standard", "", dept.ID)
		email := add("P05 Email", "standard", "p05-test@example.com", dept.ID)
		cross := add("P05 Cross Base", "cross_base", "", uuid.Nil)
		queue := func(who *http.Client, org uuid.UUID, state string) []platform.PendingActivation {
			t.Helper()
			var out platform.Page[platform.PendingActivation]
			requestJSON(t, who, s.origin, "GET", management+"accounts/activations?acting_org_id="+org.String()+"&state="+state, "", nil, &out, 200)
			return out.Data
		}
		has := func(rows []platform.PendingActivation, id uuid.UUID) bool {
			return slices.ContainsFunc(rows, func(row platform.PendingActivation) bool { return row.ID == id })
		}
		if pending := queue(manager.browser, dept.ID, "needs_action"); !has(pending, inPerson.ID) || has(pending, email.ID) || has(pending, cross.ID) {
			t.Fatal("organization activation queue did not separate pending action and mail")
		}
		if pending := queue(manager.browser, dept.ID, "mail_pending"); !has(pending, email.ID) || has(pending, inPerson.ID) {
			t.Fatal("queued activation email not visible")
		}
		if !has(queue(f.admin, uuid.Nil, "needs_action"), cross.ID) {
			t.Fatal("global queue omitted the cross-base account")
		}
		for i := range 52 {
			id, relation := uuid.New(), uuid.New()
			sqlExec(t, s.db, `INSERT INTO account (id,home_base_id,login_name,display_name,state,created_at)
				VALUES (?,?,?,?,'pending',UTC_TIMESTAMP(6))`, id[:], f.owner.Base[:],
				fmt.Sprintf("p05-activation-%03d", i), fmt.Sprintf("P05 Pending Fixture %03d", i))
			sqlExec(t, s.db, "INSERT INTO engine_subject (account_id,issuer,subject) VALUES (?,?,?)", id[:], s.origin, id.String())
			sqlExec(t, s.db, "INSERT INTO membership (id,account_id,org_id,started_at) VALUES (?,?,?,UTC_TIMESTAMP(6))", relation[:], id[:], dept.ID[:])
		}
		var firstPage, nextPage platform.Page[platform.PendingActivation]
		activationQueue := management + "accounts/activations?" + scope + "&state=needs_action"
		requestJSON(t, manager.browser, s.origin, "GET", activationQueue, "", nil, &firstPage, 200)
		if len(firstPage.Data) != 50 || firstPage.Next == "" {
			t.Fatal("activation queue must paginate before the first page ends")
		}
		requestJSON(t, manager.browser, s.origin, "GET", activationQueue+"&cursor="+url.QueryEscape(firstPage.Next), "", nil, &nextPage, 200)
		if len(nextPage.Data) != 3 {
			t.Fatal("activation queue omitted pending fixtures after the first page")
		}
		requestJSON(t, member.browser, s.origin, "GET", management+"accounts/activations?"+scope, "", nil, nil, 403)
		requestJSON(t, manager.browser, s.origin, "GET", management+"accounts/"+cross.ID.String()+"?"+scope, "", nil, nil, 404)
		issue := func(target uuid.UUID, version string, status int) operation.Result {
			t.Helper()
			var out operation.Result
			requestJSON(t, manager.browser, s.origin, "POST", management+"accounts/"+target.String()+"/credential-actions", "", map[string]any{
				"acting_org_id": dept.ID, "purpose": "activate", "channel": "in_person", "expected_version": version,
				"current_password": manager.Password, "identity_verified": true, "reason": "P05 verification and in-person handover",
			}, &out, status)
			return out
		}
		issue(cross.ID, "1", 403)
		issue(inPerson.ID, "800", 409)
		var detail platform.MemberDetail
		requestJSON(t, manager.browser, s.origin, "GET", management+"accounts/"+inPerson.ID.String()+"?"+scope, "", nil, &detail, 200)
		issued := issue(inPerson.ID, fmt.Sprint(detail.Version), 200)
		resent := issue(inPerson.ID, fmt.Sprint(detail.Version), 200)
		if issued.Action == "" || resent.Action == "" || issued.Action == resent.Action ||
			!has(queue(manager.browser, dept.ID, "awaiting_recipient"), inPerson.ID) {
			t.Fatal("resend failed to replace the in-person action")
		}
		var receipt operation.Result
		requestJSON(t, manager.browser, s.origin, "GET", management+"operations/"+resent.Operation.String()+"?"+scope+"&view=work", "", nil, &receipt, 200)
		if receipt.Action != "" || !receipt.SecretUnavailable {
			t.Fatal("activation receipt disclosed the code")
		}
		mail, err := s.platform.Credentials.PendingMail(t.Context())
		if err != nil || !mail.Sendable() {
			t.Fatalf("expected durable activation email: %v", err)
		}
		if err := s.platform.Credentials.FinishMail(t.Context(), mail, nil); err != nil {
			t.Fatal(err)
		}
		if !has(queue(manager.browser, dept.ID, "awaiting_recipient"), email.ID) {
			t.Fatal("sent mail did not move to awaiting recipient")
		}
		requestJSON(t, newBrowser(t), s.origin, "POST", "/v1/credentials/actions/redeem", "", map[string]string{
			"action_code": resent.Action, "new_password": testSecret(24),
		}, nil, 200)
		if has(queue(manager.browser, dept.ID, "awaiting_recipient"), inPerson.ID) {
			t.Fatal("activated account still has a pending task")
		}
		t.Logf("activation account=%s replacement operation=%s was redeemed and removed", inPerson.ID, resent.Operation)
	})

	t.Run("A05 system tree includes full paginated hierarchy", func(t *testing.T) {
		last := uuid.MustParse("ffffffff-ffff-4fff-8fff-fffffffffff1")
		archived := uuid.MustParse("ffffffff-ffff-4fff-8fff-fffffffffff2")
		for i := range 253 {
			id := uuid.New()
			sqlExec(t, s.db, "INSERT INTO organization (id,parent_id,kind,name,state) VALUES (?,?,'group',?,'active')",
				id[:], dept.ID[:], fmt.Sprintf("P05 Branch %03d", i))
		}
		sqlExec(t, s.db, "INSERT INTO organization (id,parent_id,kind,name,state) VALUES (?,?,'group','P05 Last Node','active'),(?,?,'group','P05 Archived Node','archived')",
			last[:], dept.ID[:], archived[:], dept.ID[:])
		draft := uuid.New()
		sqlExec(t, s.db, "INSERT INTO organization (id,kind,name,state) VALUES (?,'base','P05 Draft','draft')", draft[:])
		path := management + "system-organizations/"
		var page platform.DirectoryPage
		requestJSON(t, f.admin, s.origin, "GET", path+"children", "", nil, &page, 200)
		for _, id := range []uuid.UUID{f.owner.Base, other.owner.Base, draft} {
			if !slices.ContainsFunc(page.Data, func(node platform.DirectoryNode) bool { return node.ID == id }) {
				t.Fatalf("base %s missing from system tree", id)
			}
		}
		branch := path + "children?parent_id=" + organizationID
		cursor, total := "", 0
		for {
			page = platform.DirectoryPage{}
			requestJSON(t, f.admin, s.origin, "GET", branch+"&cursor="+url.QueryEscape(cursor), "", nil, &page, 200)
			total += len(page.Data)
			if page.Next == "" {
				break
			}
			requestJSON(t, f.admin, s.origin, "GET", branch+"&include_archived=true&cursor="+url.QueryEscape(page.Next), "", nil, nil, 400)
			cursor = page.Next
		}
		if total != 254 || page.Data[len(page.Data)-1].ID != last {
			t.Fatal("system branch pagination truncated or included hidden archive nodes")
		}
		requestJSON(t, f.admin, s.origin, "GET", path+"search?kind=group&state=active&q=Last+Node", "", nil, &page, 200)
		if len(page.Data) != 1 || page.Data[0].ID != last {
			t.Fatal("system tree search could not find the last result in a large branch")
		}
		requestJSON(t, f.admin, s.origin, "GET", path+"search?kind=group&state=archived&q=Archived+Node", "", nil, &page, 200)
		if len(page.Data) != 1 || page.Data[0].ID != archived {
			t.Fatal("state/name/kind search did not locate archived organization")
		}
		var ancestry []platform.DirectoryNode
		requestJSON(t, f.admin, s.origin, "GET", path+archived.String()+"/path", "", nil, &ancestry, 200)
		if len(ancestry) != 3 || ancestry[0].ID != f.owner.Base || ancestry[2].ID != archived {
			t.Fatal("full path could not be resolved from the archived hit")
		}
		requestJSON(t, f.admin, s.origin, "GET", management+"organizations/"+archived.String(), "", nil, nil, 200)
		requestJSON(t, manager.browser, s.origin, "GET", branch, "", nil, nil, 403)
		requestJSON(t, member.browser, s.origin, "GET", path+"search", "", nil, nil, 403)
		requestJSON(t, member.browser, s.origin, "GET", management+"directory/"+other.owner.Base.String()+"/path", "", nil, nil, 403)
	})

	t.Run("A06 scoped filtered pages and export use the same full data", func(t *testing.T) {
		after := uuid.MustParse("ffffffff-ffff-4fff-8fff-fffffffffff5")
		for i := range 53 {
			id := uuid.New()
			sqlExec(t, s.db, `INSERT INTO approval_request (id,kind,declared_base_id,requested_display_name,target_org_id,state,created_at,expires_at)
				VALUES (?,'register',?,?,?,'pending',UTC_TIMESTAMP(6),TIMESTAMPADD(DAY,7,UTC_TIMESTAMP(6)))`,
				id[:], f.owner.Base[:], fmt.Sprintf("P05 Applicant %d", i), dept.ID[:])
			sqlExec(t, s.db, "INSERT INTO approval_step (request_id,side,org_id) VALUES (?,'target',?)", id[:], dept.ID[:])
		}
		sqlExec(t, s.db, `INSERT INTO approval_request (id,kind,subject_id,initiator_id,declared_base_id,target_org_id,state,created_at,expires_at)
			VALUES (?,'join',?,?,?,?,'pending',UTC_TIMESTAMP(6),TIMESTAMPADD(DAY,7,UTC_TIMESTAMP(6)))`,
			after[:], member.id[:], member.id[:], f.owner.Base[:], dept.ID[:])
		sqlExec(t, s.db, "INSERT INTO approval_step (request_id,side,org_id) VALUES (?,'target',?)", after[:], dept.ID[:])
		requests := management + "requests/page?" + scope + "&actionable=true"
		var approvals platform.Page[platform.RequestView]
		requestJSON(t, manager.browser, s.origin, "GET", requests, "", nil, &approvals, 200)
		if len(approvals.Data) != 50 || approvals.Next == "" || slices.ContainsFunc(approvals.Data, func(row platform.RequestView) bool { return row.ID == after }) {
			t.Fatal("fixture must have the join outside the first page")
		}
		next := "&cursor=" + url.QueryEscape(approvals.Next)
		requestJSON(t, manager.browser, s.origin, "GET", requests+"&kind=join"+next, "", nil, nil, 400)
		requestJSON(t, manager.browser, s.origin, "GET", requests+"&kind=join&state=pending", "", nil, &approvals, 200)
		if len(approvals.Data) != 1 || approvals.Data[0].ID != after || !approvals.Data[0].CanDecide {
			t.Fatal("server-side filtering missed the join beyond the first page")
		}

		for i := range 53 {
			id, membership := uuid.New(), uuid.New()
			if i == 52 {
				id = after
			}
			sqlExec(t, s.db, `INSERT INTO account (id,home_base_id,login_name,display_name,state,frozen,created_at)
				VALUES (?,?,?,?,'active',TRUE,UTC_TIMESTAMP(6))`, id[:], f.owner.Base[:], fmt.Sprintf("p05-filter-%03d", i), fmt.Sprintf("P05 Frozen %03d", i))
			sqlExec(t, s.db, "INSERT INTO membership (id,account_id,org_id,started_at) VALUES (?,?,?,UTC_TIMESTAMP(6))", membership[:], id[:], dept.ID[:])
		}
		filter := scope + "&q=P05+Frozen&state=active&frozen=true"
		var accounts platform.MembersPage
		requestJSON(t, manager.browser, s.origin, "GET", management+"accounts?"+filter, "", nil, &accounts, 200)
		next = "&cursor=" + url.QueryEscape(accounts.Next)
		if len(accounts.Data) != 50 || accounts.Next == "" {
			t.Fatal("filtered member data was not paginated")
		}
		requestJSON(t, manager.browser, s.origin, "GET", management+"accounts?"+scope+"&state=active"+next, "", nil, nil, 400)
		requestJSON(t, f.admin, s.origin, "GET", management+"accounts?"+filter+next, "", nil, nil, 400)
		var ids []string
		for _, row := range accounts.Data {
			ids = append(ids, row.ID.String())
		}
		requestJSON(t, manager.browser, s.origin, "GET", management+"accounts?"+filter+next, "", nil, &accounts, 200)
		for _, row := range accounts.Data {
			ids = append(ids, row.ID.String())
		}
		var exported []string
		next = ""
		for {
			res, err := manager.browser.Get(s.origin + management + "accounts/export?" + filter + next)
			if err != nil {
				t.Fatal(err)
			}
			rows, err := csv.NewReader(res.Body).ReadAll()
			assertStatus(t, res, 200)
			if err != nil {
				t.Fatal(err)
			}
			if next == "" {
				rows = rows[1:]
			}
			for _, row := range rows {
				exported = append(exported, row[0])
			}
			if res.Header.Get("X-Next-Cursor") == "" {
				break
			}
			next = "&cursor=" + url.QueryEscape(res.Header.Get("X-Next-Cursor"))
		}
		if len(ids) != 53 || ids[len(ids)-1] != after.String() || !slices.Equal(ids, exported) {
			t.Fatal("CSV and JSON did not traverse identical filtered rows in order")
		}
		requestJSON(t, manager.browser, s.origin, "GET", management+"accounts?"+scope+"&q=P05+Frozen+052&state=active&frozen=true", "", nil, &accounts, 200)
		if len(accounts.Data) != 1 || accounts.Data[0].ID != after {
			t.Fatal("member query missed the match outside the first page")
		}
		registrationsBehindFirstPage := make([]uuid.UUID, 0, 52)
		for i := range 52 {
			reg := f.register(t, fmt.Sprintf("p05-list-%03d", i))
			registrationsBehindFirstPage = append(registrationsBehindFirstPage, reg.ID)
		}
		slices.SortFunc(registrationsBehindFirstPage, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
		lastRegistration := registrationsBehindFirstPage[len(registrationsBehindFirstPage)-1]
		f.lifecycle(t, lastRegistration, "", "pause", "1", nil, 200)
		archived := other.register(t, "p05-list-paused")
		other.lifecycle(t, archived.ID, "", "pause", "1", nil, 200)
		var registrations platform.Page[application.ApplicationView]
		query := management + "registrations/page?base_id=" + f.owner.Base.String()
		requestJSON(t, f.admin, s.origin, "GET", query, "", nil, &registrations, 200)
		if len(registrations.Data) != 50 || registrations.Next == "" ||
			slices.ContainsFunc(registrations.Data, func(row application.ApplicationView) bool { return row.ID == lastRegistration }) {
			t.Fatal("registration fixture must put the paused result beyond the first page")
		}
		requestJSON(t, f.admin, s.origin, "GET", query+"&state=paused&cursor="+url.QueryEscape(registrations.Next), "", nil, nil, 400)
		requestJSON(t, f.admin, s.origin, "GET", query+"&state=paused", "", nil, &registrations, 200)
		if len(registrations.Data) != 1 || registrations.Data[0].ID != lastRegistration {
			t.Fatal("application filter missed the paused registration beyond its first page")
		}
		registry := management + "registrations/page?base_id=" + other.owner.Base.String() + "&state=paused"
		requestJSON(t, f.admin, s.origin, "GET", registry, "", nil, &registrations, 200)
		if len(registrations.Data) != 1 || registrations.Data[0].ID != archived.ID {
			t.Fatal("system app filter did not honor both base and lifecycle state")
		}
		requestJSON(t, manager.browser, s.origin, "GET", registry, "", nil, nil, 403)
		requestJSON(t, f.admin, s.origin, "GET", management+"accounts?kind=cross_base", "", nil, &accounts, 200)
		if len(accounts.Data) != 1 || !strings.HasPrefix(accounts.Data[0].Display, "P05 Cross") {
			t.Fatal("system type filter omitted the cross-base account")
		}
	})
}

func TestP05ActivationQueueAfterDutyHandover(t *testing.T) {
	f := newM3Fixture(t)
	s := f.s
	issuer := consolePerson(t, f, f.owner.Base, "P05 Activation Issuer")
	const management = "/v1/management/"

	var department operation.Result
	requestJSON(t, f.user, s.origin, "POST", management+"organizations", "", map[string]any{
		"parent_id": f.owner.Base, "candidate_id": issuer.id, "kind": "department", "name": "P05 Handover Department",
	}, &department, 200)
	appoint := func(candidate uuid.UUID) {
		t.Helper()
		requestJSON(t, f.admin, s.origin, "POST", management+"duties", "", map[string]any{
			"organization_id": department.ID, "candidate_id": candidate, "reason": "Appoint the department administrator",
		}, nil, 200)
	}
	appoint(f.owner.ID)

	var pending operation.Result
	requestJSON(t, f.admin, s.origin, "POST", management+"accounts", "", map[string]any{
		"acting_org_id": department.ID, "display_name": "P05 Pending Handover", "reason": "Create an account for activation",
	}, &pending, 200)
	issue := func(actor *http.Client, password string) operation.Result {
		t.Helper()
		var issued operation.Result
		requestJSON(t, actor, s.origin, "POST", management+"accounts/"+pending.ID.String()+"/credential-actions", "", map[string]any{
			"acting_org_id": department.ID, "purpose": "activate", "channel": "in_person", "identity_verified": true,
			"current_password": password, "reason": "Verify the recipient and issue an activation code",
		}, &issued, 200)
		if issued.Action == "" {
			t.Fatal("activation code was not issued")
		}
		return issued
	}
	find := func(state string) (platform.PendingActivation, bool) {
		t.Helper()
		var page platform.Page[platform.PendingActivation]
		query := management + "accounts/activations?acting_org_id=" + department.ID.String() + "&state=" + state
		requestJSON(t, f.user, s.origin, "GET", query, "", nil, &page, 200)
		for _, row := range page.Data {
			if row.ID == pending.ID {
				return row, true
			}
		}
		return platform.PendingActivation{}, false
	}
	requiresReissue := func() {
		t.Helper()
		row, found := find("needs_action")
		if !found || row.Channel != "" || row.MailState != "" || row.ActionExpiresAt != nil {
			current, _ := find("")
			t.Fatalf("expected pending account to require reissue without stale action metadata, got state %q", current.ActivationState)
		}
		if _, found := find("awaiting_recipient"); found {
			t.Fatal("invalid activation remained in the awaiting-recipient filter")
		}
	}

	original := issue(issuer.browser, issuer.Password)
	if _, found := find("awaiting_recipient"); !found {
		t.Fatal("valid activation was not awaiting the recipient")
	}
	var me platform.Me
	requestJSON(t, issuer.browser, s.origin, "GET", management+"me", "", nil, &me, 200)
	index := slices.IndexFunc(me.Duties, func(duty platform.Relation) bool { return duty.Org == department.ID })
	if index < 0 {
		t.Fatal("issuer did not have the original department duty")
	}
	requestJSON(t, f.admin, s.origin, "POST", management+"duties", "", map[string]any{
		"organization_id": department.ID, "remove_duty_id": me.Duties[index].ID, "reason": "Complete the duty handover",
	}, nil, 200)
	recipient := newBrowser(t)
	redeem := func(action string, status int) {
		t.Helper()
		requestJSON(t, recipient, s.origin, "POST", "/v1/credentials/actions/redeem", "", map[string]string{
			"action_code": action, "new_password": testSecret(24),
		}, nil, status)
	}
	redeem(original.Action, 400)
	requiresReissue()
	appoint(issuer.id)
	requiresReissue()

	replacement := issue(f.user, f.password)
	if _, found := find("awaiting_recipient"); !found {
		t.Fatal("successor's activation was not awaiting the recipient")
	}
	redeem(replacement.Action, 200)
	if _, found := find(""); found {
		t.Fatal("the activated account remained in the queue")
	}
}
