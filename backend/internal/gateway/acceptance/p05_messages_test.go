package acceptance_test

import (
	"net/http"
	"sync"
	"testing"

	"github.com/google/uuid"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/platform"
)

func drainNotifications(t *testing.T, s *testServer) {
	t.Helper()
	for range 300 {
		done, err := s.platform.MaterializeNotification(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !done {
			return
		}
	}
	t.Fatal("test notification queue did not drain")
}

func TestP05Messages(t *testing.T) {
	f := newM3Fixture(t)
	s := f.s
	lead := consolePerson(t, f, f.owner.Base, "P05 Department Lead")
	member := consolePerson(t, f, f.owner.Base, "P05 Notification Recipient")
	var dept operation.Result
	requestJSON(t, f.user, s.origin, http.MethodPost, "/v1/management/organizations", "", map[string]any{
		"kind": "department", "name": "P05 Messages Department", "parent_id": f.owner.Base, "candidate_id": lead.id,
	}, &dept, 200)
	requestJSON(t, f.admin, s.origin, http.MethodPost, "/v1/management/duties", "", map[string]any{
		"organization_id": dept.ID, "candidate_id": f.owner.ID, "reason": "Second approver",
	}, nil, 200)
	drainNotifications(t, s)
	const endpoint = "/v1/management/messages"
	unread := func(browser *http.Client) uint64 {
		t.Helper()
		var out struct{ Unread uint64 }
		requestJSON(t, browser, s.origin, http.MethodGet, endpoint+"/unread", "", nil, &out, 200)
		return out.Unread
	}
	readMessages := func(browser *http.Client, query string) []platform.Message {
		t.Helper()
		var out platform.Page[platform.Message]
		requestJSON(t, browser, s.origin, http.MethodGet, endpoint+query, "", nil, &out, 200)
		return out.Data
	}
	find := func(browser *http.Client, request uuid.UUID, kind string) platform.Message {
		t.Helper()
		for _, m := range readMessages(browser, "") {
			if m.Request == request && m.Kind == kind {
				return m
			}
		}
		t.Fatalf("message for request %s kind %s is missing", request, kind)
		return platform.Message{}
	}
	requestInput := map[string]any{"kind": "join", "target_org_id": dept.ID, "reason": "P05 person requests membership"}
	var join operation.Result

	t.Run("A08 rollback, retries, restart and recipient isolation", func(t *testing.T) {
		const membership = "/v1/management/membership-requests"
		sqlExec(t, s.db, `CREATE TRIGGER p05_abort_audit BEFORE INSERT ON audit_entry FOR EACH ROW
			BEGIN IF NEW.action='request_membership' THEN SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='acceptance rollback'; END IF; END`)
		requestJSON(t, member.browser, s.origin, http.MethodPost, membership, "p05-rollback-approval", requestInput, nil, 503)
		sqlExec(t, s.db, "DROP TRIGGER p05_abort_audit")
		if count(t, s.db, "SELECT COUNT(*) FROM approval_request WHERE target_org_id=?", dept.ID[:]) != 0 ||
			count(t, s.db, "SELECT COUNT(*) FROM platform_notification_event WHERE delivered_at IS NULL") != 0 {
			t.Fatal("rolled back operation left a request or event")
		}
		requestJSON(t, member.browser, s.origin, http.MethodPost, membership, "p05-replayed-approval", requestInput, &join, 200)
		var replay operation.Result
		requestJSON(t, member.browser, s.origin, http.MethodPost, membership, "p05-replayed-approval", requestInput, &replay, 200)
		if replay.ID != join.ID || replay.Operation != join.Operation ||
			count(t, s.db, "SELECT COUNT(*) FROM platform_notification_event WHERE request_id=?", join.ID[:]) != 1 {
			t.Fatal("repeating the business action duplicated its event")
		}
		if unread(lead.browser) != 0 {
			t.Fatal("worker has not materialized the new request")
		}
		sqlExec(t, s.db, `CREATE TRIGGER p05_abort_notification BEFORE INSERT ON platform_message FOR EACH ROW
			SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='acceptance retries'`)
		if _, err := s.platform.MaterializeNotification(t.Context()); err == nil {
			t.Fatal("materialization fault did not surface")
		}
		if count(t, s.db, `SELECT COUNT(*) FROM platform_notification_event
			WHERE request_id=? AND delivered_at IS NULL AND next_attempt_at>UTC_TIMESTAMP(6)`, join.ID[:]) != 1 || unread(lead.browser) != 0 {
			t.Fatal("failed delivery left visible messages or lost the durable retry")
		}
		sqlExec(t, s.db, "DROP TRIGGER p05_abort_notification")
		s.rebuild(t)
		sqlExec(t, s.db, "UPDATE platform_notification_event SET next_attempt_at=UTC_TIMESTAMP(6) WHERE request_id=?", join.ID[:])
		drainNotifications(t, s)
		owned := find(lead.browser, join.ID, "approval")
		other := find(f.user, join.ID, "approval")
		if owned.ID == other.ID || owned.StepOrg != dept.ID || owned.Side != "target" {
			t.Fatal("recipient ID or actionable side is incorrect")
		}
		for _, message := range []platform.Message{owned, other} {
			if message.ID.Version() != 4 || message.ID.Variant() != uuid.RFC4122 {
				t.Fatal("recipient message ID is not UUIDv4")
			}
		}
		// Reprocess a committed event with concurrent workers, using the same durable event ID.
		sqlExec(t, s.db, "UPDATE platform_notification_event SET delivered_at=NULL WHERE request_id=?", join.ID[:])
		var workers sync.WaitGroup
		for range 2 {
			workers.Go(func() {
				if _, err := s.platform.MaterializeNotification(t.Context()); err != nil {
					t.Error(err)
				}
			})
		}
		workers.Wait()
		if count(t, s.db, `SELECT COUNT(*) FROM platform_message m JOIN platform_notification_event e ON e.id=m.event_id WHERE e.request_id=?`,
			join.ID[:]) != 2 {
			t.Fatal("retry duplicated a message for an existing recipient")
		}
		for _, browser := range []*http.Client{member.browser, f.user} {
			path := endpoint + "/" + owned.ID.String()
			requestJSON(t, browser, s.origin, http.MethodGet, path, "", nil, nil, 404)
			requestJSON(t, browser, s.origin, http.MethodPost, path+"/read", "", map[string]any{}, nil, 404)
		}
		var marked, repeated platform.Message
		mark := endpoint + "/" + owned.ID.String() + "/read"
		requestJSON(t, lead.browser, s.origin, http.MethodPost, mark, "", map[string]any{}, &marked, 200)
		requestJSON(t, lead.browser, s.origin, http.MethodPost, mark, "", map[string]any{}, &repeated, 200)
		if marked.ReadAt == nil || repeated.ReadAt == nil || !marked.ReadAt.Equal(*repeated.ReadAt) ||
			unread(lead.browser) != 0 || len(readMessages(lead.browser, "?unread=true")) != 0 {
			t.Fatal("mark-read is not persistent and idempotent")
		}
		newSession := newBrowser(t)
		loginBrowser(t, newSession, s.origin, lead.Login, lead.Password, nil)
		if find(newSession, join.ID, "approval").ReadAt == nil {
			t.Fatal("new platform session lost recipient read state")
		}
		var scope platform.Me
		requestJSON(t, f.user, s.origin, http.MethodGet, "/v1/management/me", "", nil, &scope, 200)
		for _, duty := range scope.Duties {
			if duty.Org == dept.ID {
				requestJSON(t, f.admin, s.origin, http.MethodPost, "/v1/management/duties", "", map[string]any{
					"organization_id": dept.ID, "remove_duty_id": duty.ID, "reason": "Withdraw notification scope",
				}, nil, 200)
			}
		}
		requestJSON(t, f.user, s.origin, http.MethodGet, endpoint+"/"+other.ID.String(), "", nil, nil, 404)
		requestJSON(t, f.user, s.origin, http.MethodPost, endpoint+"/"+other.ID.String()+"/read", "", map[string]any{}, nil, 404)
		requestJSON(t, f.user, s.origin, http.MethodGet, "/v1/management/requests/page?acting_org_id="+dept.ID.String(), "", nil, nil, 403)
		if uint64(len(readMessages(f.user, "?unread=true"))) != unread(f.user) {
			t.Fatal("listing and count use different current visibility rules")
		}
		t.Logf("request=%s operation=%s originated one event, recovered two recipients and hid revoked scope", join.ID, join.Operation)
	})

	t.Run("A07 approval result and candidate invitation", func(t *testing.T) {
		requestJSON(t, lead.browser, s.origin, http.MethodPost, "/v1/management/requests/"+join.ID.String()+"/decisions", "", map[string]any{
			"acting_org_id": dept.ID, "side": "target", "decision": "approve", "expected_version": "1", "reason": "Approve membership",
		}, nil, 200)
		drainNotifications(t, s)
		if find(member.browser, join.ID, "result").ResultState != "approved" {
			t.Fatal("member result did not reflect the real decision")
		}
		var logged []platform.RequestView
		requestJSON(t, lead.browser, s.origin, http.MethodGet, "/v1/management/requests?view=work&acting_org_id="+dept.ID.String()+"&request_id="+join.ID.String(), "", nil, &logged, 200)
		if len(logged) != 1 || logged[0].State != "approved" || logged[0].CanDecide {
			t.Fatal("closed notification did not open a terminal request")
		}
		var candidate, invite operation.Result
		requestJSON(t, f.admin, s.origin, http.MethodPost, "/v1/management/accounts", "", map[string]any{
			"display_name": "P05 Pending Candidate", "reason": "Invite a pending account",
		}, &candidate, 200)
		requestJSON(t, f.admin, s.origin, http.MethodPost, "/v1/management/organizations", "", map[string]any{
			"kind": "base", "name": "P05 Candidate Base", "candidate_id": candidate.ID, "reason": "Invite the first administrator",
		}, &invite, 200)
		drainNotifications(t, s)
		browser := newBrowser(t)
		requestJSON(t, browser, s.origin, http.MethodGet, endpoint, "", nil, nil, 401)
		password := setManagedPassword(t, f, browser, candidate.ID, "activate")
		loginBrowser(t, browser, s.origin, candidate.Login, password, nil)
		if find(browser, invite.ID, "invitation").ReadAt != nil {
			t.Fatal("the pending candidate could not receive the invitation upon activation")
		}
		requestJSON(t, browser, s.origin, http.MethodPost, "/v1/management/requests/"+invite.ID.String()+"/decisions", "", map[string]any{
			"decision": "accept", "expected_version": "1", "reason": "Accept invitation",
		}, nil, 200)
		drainNotifications(t, s)
		if find(f.admin, invite.ID, "approval").Side != "system" {
			t.Fatal("candidate confirmation did not notify the system administrator")
		}
		t.Logf("candidate invitation=%s became a system approval following candidate confirmation", invite.ID)
	})
}
