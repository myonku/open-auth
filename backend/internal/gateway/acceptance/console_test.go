package acceptance_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/uuid"
	"open-auth/internal/authenticator/application"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/platform"
	"open-auth/internal/gateway/webui"
)

type consoleIdentity struct {
	Login    string `json:"login"`
	Password string `json:"password"`
	id       uuid.UUID
	browser  *http.Client
}

type consoleBrowserFixture struct {
	Origin       string          `json:"origin"`
	System       consoleIdentity `json:"system"`
	Manager      consoleIdentity `json:"manager"`
	Member       consoleIdentity `json:"member"`
	Base         uuid.UUID       `json:"base"`
	OtherBase    uuid.UUID       `json:"otherBase"`
	Department   uuid.UUID       `json:"department"`
	Group        uuid.UUID       `json:"group"`
	OtherGroup   uuid.UUID       `json:"otherGroup"`
	Wide         uuid.UUID       `json:"wide"`
	MemberID     uuid.UUID       `json:"memberId"`
	Transfer     uuid.UUID       `json:"transfer"`
	Unchanged    uuid.UUID       `json:"unchangedMembership"`
	Registration uuid.UUID       `json:"registration"`
	Direct       uuid.UUID       `json:"direct"`
	Ended        uuid.UUID       `json:"ended"`
	Branch       uuid.UUID       `json:"branch"`
	Receipt      uuid.UUID       `json:"receipt"`
	DeptReceipt  uuid.UUID       `json:"departmentReceipt"`
	SameA        uuid.UUID       `json:"sameA"`
	SameB        uuid.UUID       `json:"sameB"`
	Archived     uuid.UUID       `json:"archived"`
	Candidate    consoleIdentity `json:"candidate"`
	CandidateID  uuid.UUID       `json:"candidateId"`
	PilotOrigin  string          `json:"pilotOrigin"`
	PilotSubject string          `json:"pilotSubject"`
	PilotID      uuid.UUID       `json:"pilotId"`
	GroupLead    uuid.UUID       `json:"groupLead"`
	OpenMatchA   uuid.UUID       `json:"openMatchA"`
	OpenMatchB   uuid.UUID       `json:"openMatchB"`
}

func consolePerson(t *testing.T, f m3Fixture, org uuid.UUID, name string) consoleIdentity {
	t.Helper()
	var result operation.Result
	requestJSON(t, f.admin, f.s.origin, "POST", "/v1/management/accounts", "", map[string]any{
		"acting_org_id": org, "display_name": name, "reason": "P04 acceptance account",
	}, &result, 200)
	browser := newBrowser(t)
	password := setManagedPassword(t, f, browser, result.ID, "activate")
	loginBrowser(t, browser, f.s.origin, result.Login, password, nil)
	return consoleIdentity{Login: result.Login, Password: password, id: result.ID, browser: browser}
}

func TestP04Console(t *testing.T) {
	f := newM3Fixture(t)
	s := f.s
	other := createTestBase(t, s, f.admin, f.adminPassword, "P04 Other Base")
	base := f.owner.Base
	deptLead := consolePerson(t, f, base, "P04 Department Lead")
	groupLead := consolePerson(t, f, base, "P04 Group Lead")
	member := consolePerson(t, f, base, "P04 Member")
	org := func(browser *http.Client, parent, candidate uuid.UUID, kind, name string) uuid.UUID {
		t.Helper()
		var out operation.Result
		requestJSON(t, browser, s.origin, "POST", "/v1/management/organizations", "", map[string]any{
			"parent_id": parent, "candidate_id": candidate, "kind": kind, "name": name, "reason": "P04 organization",
		}, &out, 200)
		return out.ID
	}
	dept := org(f.user, base, deptLead.id, "department", "P04 Department")
	group := org(deptLead.browser, dept, groupLead.id, "group", "P04 Group")
	otherGroup := org(deptLead.browser, dept, groupLead.id, "group", "P04 Other Group")
	wide := org(f.user, base, deptLead.id, "department", "P04 Wide Department")
	requestJSON(t, f.admin, s.origin, "POST", "/v1/management/duties", "", map[string]any{
		"organization_id": dept, "candidate_id": f.owner.ID, "reason": "P04 simultaneous duties",
	}, nil, 200)
	requestJSON(t, f.admin, s.origin, "POST", "/v1/management/memberships", "", map[string]any{
		"acting_org_id": group, "account_id": member.id, "reason": "P04 second direct relationship",
	}, nil, 200)

	// Bulk fixture rows exercise both pagination contracts without provisioning
	// unrelated login credentials and management duties.
	for i := range 51 {
		id, membership := uuid.New(), uuid.New()
		suffix := fmt.Sprintf("%03d", i)
		sqlExec(t, s.db, `INSERT INTO account (id,home_base_id,login_name,display_name,state,created_at)
			VALUES (?,?,?,?,'active',UTC_TIMESTAMP(6))`, id[:], base[:], "p04-roster-"+suffix, "P04 Roster "+suffix)
		sqlExec(t, s.db, "INSERT INTO membership (id,account_id,org_id,started_at) VALUES (?,?,?,UTC_TIMESTAMP(6))", membership[:], id[:], group[:])
	}
	for i := range 252 {
		id := uuid.New()
		sqlExec(t, s.db, "INSERT INTO organization (id,parent_id,kind,name,state) VALUES (?,?,'group',?,'active')",
			id[:], wide[:], fmt.Sprintf("P04 Branch %03d", i))
	}

	t.Run("A01 routes and login return", func(t *testing.T) {
		target := "/orgs/" + base.String() + "/children/" + dept.String() + "?action=rename"
		browser := newBrowser(t)
		loginBrowserTo(t, browser, s.origin, f.login, f.password, target, nil)
		r, err := browser.Get(s.origin + target)
		if err != nil {
			t.Fatal(err)
		}
		assertStatus(t, r, 200)
		r, err = browser.Get(s.origin + "/platform/login?return=" + url.QueryEscape("/account?token=redacted"))
		if err != nil {
			t.Fatal(err)
		}
		assertBusinessError(t, r, 400, "INVALID_RETURN_PATH")
	})

	scoped := func(path string, scope uuid.UUID) string {
		return "/v1/management/" + path + "?acting_org_id=" + scope.String()
	}
	t.Run("A02 and A03 organization and account scope", func(t *testing.T) {
		var detail platform.OrganizationDetail
		requestJSON(t, f.user, s.origin, "GET", scoped("organizations/"+dept.String(), base), "", nil, &detail, 200)
		if detail.ID != dept || detail.Parent != base || len(detail.Path) != 2 || detail.InCustody {
			t.Fatal("direct child summary differs from the organization hierarchy")
		}
		requestJSON(t, f.user, s.origin, "GET", scoped("organizations/"+group.String(), base), "", nil, nil, 403)
		requestJSON(t, f.user, s.origin, "GET", scoped("organizations/"+uuid.NewString(), base), "", nil, nil, 404)
		requestJSON(t, f.user, s.origin, "GET", scoped("accounts/export", group), "", nil, nil, 403)
		requestJSON(t, f.user, s.origin, "GET", scoped("accounts/"+member.id.String(), base), "", nil, nil, 200)
		requestJSON(t, f.user, s.origin, "GET", scoped("accounts/"+member.id.String(), dept), "", nil, nil, 404)
		requestJSON(t, member.browser, s.origin, "GET", scoped("accounts", uuid.Nil), "", nil, nil, 403)
		var duties []platform.DutySummary
		requestJSON(t, f.user, s.origin, "GET", scoped("duties", base)+"&target_org_id="+dept.String(), "", nil, &duties, 200)
		if len(duties) != 1 || duties[0].Display != "P04 Department Lead" || duties[0].ID == uuid.Nil {
			t.Fatal("handoff did not return the outgoing duty ID and display name")
		}
		requestJSON(t, f.user, s.origin, "GET", scoped("duties", base)+"&target_org_id="+group.String(), "", nil, nil, 403)
	})

	me := func(browser *http.Client) platform.Me {
		t.Helper()
		var out platform.Me
		requestJSON(t, browser, s.origin, "GET", "/v1/management/me", "", nil, &out, 200)
		return out
	}
	relationship := func(relations []platform.Relation, org uuid.UUID) uuid.UUID {
		t.Helper()
		for _, relation := range relations {
			if relation.Org == org {
				return relation.ID
			}
		}
		t.Fatalf("fixture has no relationship for organization %s", org)
		return uuid.Nil
	}
	original := me(member.browser)
	baseMembership := relationship(original.Memberships, base)
	groupMembership := relationship(original.Memberships, group)
	roster := "/v1/management/me/organizations/" + group.String() + "/members"
	var rosterPage platform.RosterPage
	t.Run("6.2 directory and A07 roster", func(t *testing.T) {
		requestJSON(t, member.browser, s.origin, "GET", roster, "", nil, &rosterPage, 200)
		if len(rosterPage.Data) != 50 || rosterPage.Next == "" {
			t.Fatal("direct roster did not paginate")
		}
		var tail platform.RosterPage
		requestJSON(t, member.browser, s.origin, "GET", roster+"?cursor="+url.QueryEscape(rosterPage.Next), "", nil, &tail, 200)
		if len(tail.Data) != 2 || tail.Next != "" {
			t.Fatal("direct roster did not return the last two records")
		}
		requestJSON(t, member.browser, s.origin, "GET", "/v1/management/me/organizations/"+dept.String()+"/members", "", nil, nil, 403)
		requestJSON(t, member.browser, s.origin, "GET", "/v1/management/directory/"+other.owner.Base.String()+"/path", "", nil, nil, 403)
		requestJSON(t, member.browser, s.origin, "GET", "/v1/management/directory/children?parent_id="+other.owner.Base.String(), "", nil, nil, 403)
		var last uuid.UUID
		var cursor string
		seen := map[uuid.UUID]bool{}
		for {
			var page platform.DirectoryPage
			requestJSON(t, member.browser, s.origin, "GET", "/v1/management/directory/children?parent_id="+wide.String()+"&cursor="+url.QueryEscape(cursor), "", nil, &page, 200)
			for _, node := range page.Data {
				if seen[node.ID] || node.Parent != wide {
					t.Fatal("directory cursor duplicated a record or changed branches")
				}
				seen[node.ID], last = true, node.ID
			}
			cursor = page.Next
			if cursor == "" {
				break
			}
		}
		var path []platform.DirectoryNode
		requestJSON(t, member.browser, s.origin, "GET", "/v1/management/directory/"+last.String()+"/path", "", nil, &path, 200)
		if len(seen) != 252 || len(path) != 3 || path[0].ID != base || path[1].ID != wide || path[2].ID != last {
			t.Fatal("paged directory did not preserve the full path")
		}
	})

	requestTransfer := func(old, target uuid.UUID) uuid.UUID {
		t.Helper()
		var out operation.Result
		requestJSON(t, member.browser, s.origin, "POST", "/v1/management/membership-requests", "", map[string]any{
			"kind": "transfer", "old_membership_id": old, "target_org_id": target, "reason": "P04 two-sided transfer",
		}, &out, 200)
		return out.ID
	}
	transfer := requestTransfer(baseMembership, dept)
	t.Run("A04 independent approval sides", func(t *testing.T) {
		decide := func(browser *http.Client, acting uuid.UUID, side, version string, status int) {
			t.Helper()
			requestJSON(t, browser, s.origin, "POST", "/v1/management/requests/"+transfer.String()+"/decisions", "", map[string]any{
				"acting_org_id": acting, "side": side, "decision": "approve", "expected_version": version, "reason": "P04 side",
			}, nil, status)
		}
		decide(member.browser, base, "source", "1", 403)
		decide(f.user, dept, "source", "1", 403)
		decide(f.user, base, "source", "1", 200)
		var work, personal []platform.RequestView
		requestJSON(t, f.user, s.origin, "GET", scoped("requests", base)+"&view=work&request_id="+transfer.String(), "", nil, &work, 200)
		requestJSON(t, member.browser, s.origin, "GET", scoped("requests", uuid.Nil)+"&view=personal&request_id="+transfer.String(), "", nil, &personal, 200)
		if len(work) != 1 || work[0].CanDecide || work[0].Decision != "approve" || work[0].State != "pending" ||
			len(personal) != 1 || len(personal[0].Steps) != 2 || personal[0].Steps[0].DecidedAt == nil || personal[0].State != "pending" {
			t.Fatal("completed source side did not remain readable independently of the request state")
		}
		decide(f.user, dept, "target", "1", 409)
		decide(f.user, dept, "target", "2", 200)
		relations := me(member.browser).Memberships
		if len(relations) != 2 || relationship(relations, group) != groupMembership || relationship(relations, dept) == baseMembership {
			t.Fatal("applying the transfer changed the independent group relationship")
		}
	})

	app := f.register(t, "p04")
	other.register(t, "p04-other")
	readSources := func(browser *http.Client, scope uuid.UUID) []application.SourceView {
		t.Helper()
		var out []application.SourceView
		requestJSON(t, browser, s.origin, "GET", scoped("registrations/"+app.ID.String()+"/sources", scope), "", nil, &out, 200)
		return out
	}
	root := readSources(f.user, base)[0].ID
	grant := func(browser *http.Client, acting, target, upstream uuid.UUID, kind string, status int) operation.Result {
		t.Helper()
		var out operation.Result
		requestJSON(t, browser, s.origin, "POST", "/v1/management/grants", "", map[string]any{
			"acting_org_id": acting, "registration_id": app.ID, "upstream_id": upstream, "target_org_id": target, "kind": kind, "reason": "P04 grant branch",
		}, &out, status)
		return out
	}
	branch := grant(f.user, base, dept, root, "distribution", 200)
	delegated := grant(f.user, dept, group, branch.ID, "org_use", 200)
	direct := grant(f.user, base, group, root, "org_use", 200)
	requestJSON(t, groupLead.browser, s.origin, "POST", "/v1/management/grants", "", map[string]any{
		"acting_org_id": group, "registration_id": app.ID, "upstream_id": direct.ID, "target_org_id": group,
		"membership_id": groupMembership, "kind": "member_use", "reason": "P04 use-only source cannot delegate",
	}, nil, 403)
	personalApps := func() []application.PersonalApplication {
		t.Helper()
		var out []application.PersonalApplication
		requestJSON(t, member.browser, s.origin, "GET", "/v1/management/me/applications", "", nil, &out, 200)
		return out
	}
	var revoke, replacement operation.Result
	t.Run("A05 and A06 grant and registration facts", func(t *testing.T) {
		apps := personalApps()
		if len(apps) != 1 || len(apps[0].Sources) != 2 || !apps[0].Available || apps[0].BaseMember || apps[0].BaseDuty {
			t.Fatal("personal app projection did not show independent sources")
		}
		for _, source := range readSources(groupLead.browser, group) {
			if source.CanRevoke {
				t.Fatal("the holder of a use grant received a revoke action")
			}
		}
		requestJSON(t, f.user, s.origin, "POST", "/v1/management/grants/"+branch.ID.String()+"/revoke", "", map[string]any{
			"acting_org_id": base, "immediate": true, "reason": "P04 revoke only the delegated branch",
		}, &revoke, 200)
		replacement = grant(f.user, base, dept, root, "distribution", 200)
		if replacement.ID == branch.ID {
			t.Fatal("regrant reused a terminated source")
		}
		visible := readSources(f.user, base)
		if !slices.ContainsFunc(visible, func(s application.SourceView) bool { return s.ID == delegated.ID && !s.Active && !s.CanRevoke }) {
			t.Fatal("regrant reactivated a terminated downstream source")
		}
		var preview []application.SourceView
		requestJSON(t, f.user, s.origin, "GET", scoped("registrations/"+app.ID.String()+"/sources", base)+"&source_id="+direct.ID.String(), "", nil, &preview, 200)
		if len(preview) != 1 || !preview[0].CanRevoke || preview[0].ActiveDescendants == nil || *preview[0].ActiveDescendants != 0 {
			t.Fatal("revocation preview did not use the exact permitted source")
		}
		apps = personalApps()
		if len(apps) != 1 || len(apps[0].Sources) != 1 || apps[0].Sources[0].ID != direct.ID || !apps[0].Available {
			t.Fatal("independent direct grant did not survive branch revocation")
		}
		user := f
		user.user = member.browser
		_ = user.admit(t, app, "p04")

		var personalGrant operation.Result
		requestJSON(t, f.user, s.origin, "POST", "/v1/management/grants", "", map[string]any{
			"acting_org_id": dept, "registration_id": app.ID, "upstream_id": replacement.ID, "target_org_id": dept,
			"membership_id": relationship(me(member.browser).Memberships, dept), "kind": "member_use", "reason": "P04 direct personal grant",
		}, &personalGrant, 200)
		apps = personalApps()
		if len(apps) != 1 || len(apps[0].Sources) != 2 || !slices.ContainsFunc(apps[0].Sources, func(source application.PersonalSource) bool {
			return source.ID == personalGrant.ID && source.Kind == "member_use"
		}) {
			t.Fatal("personal use grant did not appear next to the independent organization use grant")
		}

		f.lifecycle(t, app.ID, "", "pause", "1", nil, 200)
		apps = personalApps()
		if len(apps) != 1 || apps[0].Available || apps[0].State != "paused" || len(apps[0].Sources) != 2 {
			t.Fatal("availability was conflated with eligibility")
		}
		requestJSON(t, f.user, s.origin, "GET", "/v1/management/registrations/"+app.ID.String()+"/delivery", "", nil, nil, 403)
		f.lifecycle(t, app.ID, "", "resume", "2", nil, 200)
		var receipt operation.Result
		requestJSON(t, f.user, s.origin, "GET", scoped("operations/"+revoke.Operation.String(), base), "", nil, &receipt, 200)
		if receipt.State != "revoked" || receipt.Action != "" || receipt.AppCredential != "" || receipt.OIDCSecret != "" {
			t.Fatal("scoped receipt changed the result or disclosed a secret")
		}
		requestJSON(t, f.user, s.origin, "GET", scoped("operations/"+delegated.Operation.String(), base)+"&view=work", "", nil, nil, 404)
		requestJSON(t, f.user, s.origin, "GET", scoped("operations/"+delegated.Operation.String(), dept)+"&view=work", "", nil, nil, 200)
	})
	if t.Failed() {
		return
	}

	if os.Getenv("OPEN_AUTH_P04_BROWSER") == "1" {
		t.Run("P04 and P05 production build in Chromium", func(t *testing.T) {
			sameA := org(f.admin, dept, f.owner.ID, "group", "P05 同名小组")
			sameB := org(f.admin, wide, f.owner.ID, "group", "P05 同名小组")
			openMatchA := org(f.admin, base, f.owner.ID, "department", "P06 同路径部门")
			openMatchB := org(f.admin, base, f.owner.ID, "department", "P06 同路径部门")
			archived := uuid.New()
			sqlExec(t, s.db, "INSERT INTO organization (id,parent_id,kind,name,state) VALUES (?,?,'group','P05 Browser Archived','archived')", archived[:], wide[:])
			var candidate operation.Result
			requestJSON(t, f.admin, s.origin, "POST", "/v1/management/accounts", "", map[string]any{
				"display_name": "P05 Browser Candidate", "reason": "Prepare invitation recipient",
			}, &candidate, 200)
			// Begin an independent reauthentication window after bulk fixture setup.
			adminID := me(f.admin).ID
			bucket := s.keys.Make("login-name", "issue-credential:"+adminID.String())
			sqlExec(t, s.db, "DELETE FROM rate_limit_bucket WHERE purpose='login-name' AND fingerprint_version=? AND bucket_digest=?", bucket.Version, bucket.Digest[:])
			password := setManagedPassword(t, f, newBrowser(t), candidate.ID, "activate")
			pilot := startP05Pilot(t, f, "p05-browser-pilot", "P05 Browser Pilot", true)
			var subject string
			if err := s.db.QueryRow("SELECT subject FROM engine_subject WHERE account_id=?", member.id[:]).Scan(&subject); err != nil {
				t.Fatal(err)
			}
			fixture := consoleBrowserFixture{
				Origin: s.origin, System: consoleIdentity{Login: "acceptance-admin", Password: f.adminPassword},
				Manager: consoleIdentity{Login: f.login, Password: f.password}, Member: member, Base: base,
				OtherBase: other.owner.Base, Department: dept, Group: group, OtherGroup: otherGroup, Wide: wide, MemberID: member.id,
				Transfer: requestTransfer(relationship(me(member.browser).Memberships, dept), base), Unchanged: groupMembership,
				Registration: app.ID, Direct: direct.ID, Ended: delegated.ID, Branch: replacement.ID, Receipt: revoke.Operation,
				DeptReceipt: delegated.Operation,
				SameA:       sameA, SameB: sameB, Archived: archived, CandidateID: candidate.ID,
				Candidate: consoleIdentity{Login: candidate.Login, Password: password}, PilotOrigin: pilot.origin, PilotSubject: subject, PilotID: pilot.app.ID,
				GroupLead:  groupLead.id,
				OpenMatchA: openMatchA, OpenMatchB: openMatchB,
			}
			runConsoleBrowser(t, s, fixture)
		})
	}

	t.Run("A02 and A07 rights revoked between requests", func(t *testing.T) {
		holder := me(f.user)
		requestJSON(t, f.admin, s.origin, "POST", "/v1/management/duties", "", map[string]any{
			"organization_id": dept, "remove_duty_id": relationship(holder.Duties, dept), "reason": "P04 revoke the old scope",
		}, nil, 200)
		requestJSON(t, f.user, s.origin, "GET", scoped("accounts/export", dept), "", nil, nil, 403)
		requestJSON(t, f.user, s.origin, "GET", scoped("requests", dept)+"&view=work", "", nil, nil, 403)
		requestJSON(t, f.admin, s.origin, "POST", "/v1/management/memberships", "", map[string]any{
			"acting_org_id": group, "account_id": member.id, "membership_id": groupMembership, "reason": "P04 remove a single relationship",
		}, nil, 200)
		requestJSON(t, member.browser, s.origin, "GET", roster+"?cursor="+url.QueryEscape(rosterPage.Next), "", nil, nil, 403)
		if len(me(member.browser).Memberships) != 1 {
			t.Fatal("removing the group relationship changed another direct relationship")
		}
	})
}

func runConsoleBrowser(t *testing.T, s *testServer, fixture consoleBrowserFixture) {
	t.Helper()
	frontend, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "web", "frontend"))
	if err != nil {
		t.Fatal(err)
	}
	s.pages, err = webui.Open(filepath.Join(frontend, "dist"))
	if err != nil {
		t.Fatalf("run npm run build before browser acceptance: %v", err)
	}
	s.rebuild(t)
	worker := s.platform
	ctx, cancel := context.WithCancel(t.Context())
	workerDone := make(chan struct{})
	go func() { defer close(workerDone); worker.RunNotifications(ctx) }()
	defer func() { cancel(); <-workerDone }()
	input, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "node", filepath.Join(frontend, "scripts", "p04-console.mjs"))
	cmd.Stdin = bytes.NewReader(input)
	cmd.Dir = frontend
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("console browser acceptance: %v\n%s", err, output)
	}
	if count(t, s.db, "SELECT COUNT(*) FROM admission WHERE registration_id=? AND account_id=?", fixture.PilotID[:], fixture.MemberID[:]) != 1 {
		t.Fatal("browser did not commit an admission for its launched identity")
	}
	t.Log(string(output))
}
