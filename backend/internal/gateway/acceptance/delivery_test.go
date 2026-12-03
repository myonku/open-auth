package acceptance_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
	"open-auth/appinbox"
	"open-auth/internal/authenticator/access"
	"open-auth/internal/authenticator/application"
	"open-auth/internal/authenticator/delivery"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/platform"
	"open-auth/internal/dbx"
)

type m3Fixture struct {
	s               *testServer
	admin, user     *http.Client
	owner           platform.Me
	login, password string
	adminPassword   string
}

func newM3Fixture(t *testing.T) m3Fixture {
	t.Helper()
	s := newTestServer(t, "m3-acceptance")
	adminPassword := testSecret(24)
	if err := s.platform.Sessions.Initialize(t.Context(), 1, "acceptance-admin", "", adminPassword); err != nil {
		t.Fatal(err)
	}
	admin := newBrowser(t)
	loginBrowser(t, admin, s.origin, "acceptance-admin", adminPassword, nil)
	return createTestBase(t, s, admin, adminPassword, "M3 base")
}

func createTestBase(t *testing.T, s *testServer, admin *http.Client, adminPassword, name string) m3Fixture {
	t.Helper()
	user := newBrowser(t)
	var candidate, activation, invite operation.Result
	password := testSecret(24)
	requestJSON(t, admin, s.origin, "POST", "/v1/management/accounts", "", map[string]any{"display_name": "M3 owner", "reason": "Create test account"}, &candidate, 200)
	requestJSON(t, admin, s.origin, "POST", "/v1/management/accounts/"+candidate.ID.String()+"/credential-actions", "", map[string]any{
		"purpose": "activate", "channel": "in_person", "identity_verified": true, "current_password": adminPassword, "reason": "Activate test account",
	}, &activation, 200)
	requestJSON(t, user, s.origin, "POST", "/v1/credentials/actions/redeem", "", map[string]string{"action_code": activation.Action, "new_password": password}, nil, 200)
	loginBrowser(t, user, s.origin, candidate.Login, password, nil)
	requestJSON(t, admin, s.origin, "POST", "/v1/management/organizations", "", map[string]any{
		"name": name, "kind": "base", "candidate_id": candidate.ID, "initial_membership": true, "reason": "Create test base",
	}, &invite, 200)
	path := "/v1/management/requests/" + invite.ID.String() + "/decisions"
	requestJSON(t, user, s.origin, "POST", path, "", map[string]string{"decision": "accept", "expected_version": "1", "reason": "Accept the invitation"}, nil, 200)
	requestJSON(t, admin, s.origin, "POST", path, "", map[string]string{"side": "system", "decision": "approve", "expected_version": "2", "reason": "Approve the invitation"}, nil, 200)
	var owner platform.Me
	requestJSON(t, user, s.origin, "GET", "/v1/management/me", "", nil, &owner, 200)
	return m3Fixture{s: s, admin: admin, user: user, owner: owner, login: candidate.Login, password: password, adminPassword: adminPassword}
}

func (f m3Fixture) register(t *testing.T, key string) operation.Result {
	t.Helper()
	var out operation.Result
	requestJSON(t, f.admin, f.s.origin, "POST", "/v1/management/registrations", "", map[string]any{
		"base_id": f.owner.Base, "app_key": key, "name": "M3 " + key, "client_id": "m3-" + key, "audience": "api-" + key,
		"redirect_uri": f.s.origin + "/callback/" + key, "ttl_seconds": 172800, "directory_preset": "production", "reason": "Register M3 application",
	}, &out, 200)
	return out
}

func (f m3Fixture) lifecycle(t *testing.T, id uuid.UUID, key, action, version string, fields map[string]any, status int) operation.Result {
	t.Helper()
	in := map[string]any{"action": action, "expected_version": version, "reason": "M3 lifecycle verification"}
	for k, v := range fields {
		in[k] = v
	}
	var out operation.Result
	requestJSON(t, f.admin, f.s.origin, "POST", "/v1/management/registrations/"+id.String()+"/lifecycle", key, in, &out, status)
	return out
}

func (f m3Fixture) oauth(t *testing.T, name, secret string) oauth2.Config {
	t.Helper()
	p, err := oidc.NewProvider(t.Context(), f.s.origin)
	if err != nil {
		t.Fatal(err)
	}
	return oauth2.Config{ClientID: "m3-" + name, ClientSecret: secret, RedirectURL: f.s.origin + "/callback/" + name, Scopes: []string{"openid"}, Endpoint: p.Endpoint()}
}

func (f m3Fixture) applicationToken(t *testing.T, app operation.Result, name string) string {
	t.Helper()
	client := f.oauth(t, name, app.OIDCSecret)
	v := oauth2.GenerateVerifier()
	res, err := f.user.Get(client.AuthCodeURL(testSecret(16), oidc.Nonce(testSecret(16)), oauth2.S256ChallengeOption(v)))
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, res, 303)
	callback, err := res.Location()
	if err != nil {
		t.Fatal(err)
	}
	token, err := client.Exchange(t.Context(), callback.Query().Get("code"), oauth2.VerifierOption(v))
	if err != nil {
		t.Fatal(err)
	}
	return token.AccessToken
}

func (f m3Fixture) admit(t *testing.T, app operation.Result, name string) appinbox.Admission {
	t.Helper()
	var admitted appinbox.Admission
	requestAdmission(t, f.s.origin, "/v2/application/admissions", app.AppCredential, map[string]string{"access_token": f.applicationToken(t, app, name)}, &admitted, 200)
	return admitted
}

func (f m3Fixture) freeze(t *testing.T, frozen bool, status int) {
	t.Helper()
	var version string
	if err := f.s.db.QueryRow("SELECT CAST(version AS CHAR) FROM account WHERE id=?", f.owner.ID[:]).Scan(&version); err != nil {
		t.Fatal(err)
	}
	requestJSON(t, f.admin, f.s.origin, "POST", "/v1/management/accounts/"+f.owner.ID.String()+"/status", "", map[string]any{
		"state": "active", "frozen": frozen, "immediate": frozen, "expected_version": version, "reason": "Verify shared revocation",
	}, nil, status)
	if !frozen && status == 200 {
		loginBrowser(t, f.user, f.s.origin, f.login, f.password, nil)
	}
}

func appCall(t *testing.T, s *testServer, credential, method, path string, body any, out any, status int) {
	t.Helper()
	appCallAt(t, s.origin, "/v2/application", credential, method, path, body, out, status)
}

func appCallAt(t *testing.T, origin, prefix, credential, method, path string, body any, out any, status int) {
	t.Helper()
	var data []byte
	if body != nil {
		data, _ = json.Marshal(body)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, origin+prefix+path, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+credential)
	if prefix == "/v2/application" && path == "/admissions" {
		req.Header.Set("Idempotency-Key", uuid.NewString())
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	readJSONResponse(t, res, out, status)
}

func sqlExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestM3DeliveryAcrossTwoApplicationInstances(t *testing.T) {
	f := newM3Fixture(t)
	a, b := f.register(t, "a"), f.register(t, "b")
	old := f.admit(t, a, "a")
	otherAdmission := f.admit(t, b, "b")
	business := testDatabase(t)
	sql, err := os.ReadFile(filepath.Join("..", "..", "..", "appinbox", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range strings.Split(string(sql), ";") {
		if strings.TrimSpace(statement) != "" {
			sqlExec(t, business, statement)
		}
	}
	nodes := make([]*appinbox.Consumer, 2)
	servers := make([]*httptest.Server, 2)
	sessions := map[string]appinbox.Admission{"/before": old}
	var sessionLock sync.RWMutex
	var beforeAck, beforeBaselineAck func()
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if beforeBaselineAck != nil && r.URL.Path == "/v2/application/events/reconcile/ack" {
			beforeBaselineAck()
		}
		if beforeAck != nil && r.URL.Path == "/v2/application/events/ack" {
			copy, err := r.GetBody()
			if err != nil {
				return nil, err
			}
			var body map[string]string
			err = json.NewDecoder(copy).Decode(&body)
			copy.Close()
			if err != nil {
				return nil, err
			}
			if body["seq"] == "2" {
				beforeAck()
			}
		}
		return http.DefaultTransport.RoundTrip(r)
	})}
	for i := range nodes {
		consumer, err := appinbox.New(business, client, f.s.origin, a.ID.String(), a.AppCredential)
		if err != nil {
			t.Fatal(err)
		}
		nodes[i] = consumer
		servers[i] = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sessionLock.RLock()
			admission := sessions[r.URL.Path]
			sessionLock.RUnlock()
			ok, err := consumer.Allows(r.Context(), admission)
			switch {
			case err != nil:
				w.WriteHeader(http.StatusServiceUnavailable)
			case !ok:
				w.WriteHeader(http.StatusForbidden)
			default:
				w.WriteHeader(http.StatusOK)
			}
		}))
		t.Cleanup(servers[i].Close)
		if err := consumer.Sync(t.Context(), fmt.Sprintf("node-%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	checkNodes := func(path string, status int) {
		t.Helper()
		for _, s := range servers {
			res, err := s.Client().Get(s.URL + path)
			if err != nil {
				t.Fatal(err)
			}
			assertStatus(t, res, status)
		}
	}
	checkNodes("/before", 200)
	ack := func(app operation.Result, epoch, seq string, status int) {
		appCall(t, f.s, app.AppCredential, "POST", "/events/ack", map[string]string{"stream_epoch": epoch, "seq": seq}, nil, status)
	}
	pull := func(after string, status int) application.PullResult {
		var out application.PullResult
		appCall(t, f.s, a.AppCredential, "POST", "/events/pull", map[string]string{"stream_epoch": old.Epoch, "acked_seq": after}, &out, status)
		return out
	}
	// If the audit write fails, neither the freeze nor its outbox may commit.
	sqlExec(t, f.s.db, `CREATE TRIGGER reject_freeze_audit BEFORE INSERT ON audit_entry FOR EACH ROW
		BEGIN IF NEW.action='change_account_status' THEN SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='audit unavailable'; END IF; END`)
	f.freeze(t, true, 503)
	if count(t, f.s.db, "SELECT COUNT(*) FROM outbox_event") != 0 {
		t.Fatal("outbox survived a rolled back freeze")
	}
	sqlExec(t, f.s.db, "DROP TRIGGER reject_freeze_audit")
	f.freeze(t, true, 200)
	f.freeze(t, false, 200)
	fresh := f.admit(t, a, "a")
	// Model a permitted 5-second lead of the application clock over MySQL at publication.
	sqlExec(t, f.s.db, `UPDATE app_subject s JOIN outbox_event e ON e.registration_id=s.registration_id
		SET s.first_admitted_at=TIMESTAMPADD(SECOND,5,e.committed_at) WHERE s.registration_id=? AND e.seq=1`, a.ID[:])
	sessionLock.Lock()
	sessions["/after"] = fresh
	sessions["/before"] = old
	sessionLock.Unlock()
	worker := delivery.Worker{DB: f.s.db}
	if got := pull("0", 200); got.Committed != 2 || got.Materialized != 0 || len(got.Events) != 0 {
		t.Fatalf("bad pending progress: %+v", got.Progress)
	}
	ack(a, old.Epoch, "1", 409)
	ack(b, old.Epoch, "1", 409)
	sqlExec(t, f.s.db, `CREATE TRIGGER fail_one_materialization BEFORE INSERT ON app_event FOR EACH ROW
		BEGIN IF NEW.registration_id=UUID_TO_BIN('`+a.ID.String()+`') THEN SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='write unavailable'; END IF; END`)
	if err := worker.Step(t.Context()); err == nil {
		t.Fatal("expected an independent materialization failure")
	}
	if count(t, f.s.db, "SELECT COUNT(*) FROM app_event") != 1 {
		t.Fatal("a failed registration blocked another inbox or skipped its own gap")
	}
	sqlExec(t, f.s.db, "DROP TRIGGER fail_one_materialization")
	var nextTask uuid.UUID
	if err := f.s.db.QueryRow("SELECT event_id FROM outbox_event WHERE registration_id=? AND seq=1", a.ID[:]).Scan(&nextTask); err != nil {
		t.Fatal(err)
	}
	var task platform.Task
	taskPath := "/v1/management/tasks/" + nextTask.String()
	requestJSON(t, f.admin, f.s.origin, "GET", taskPath, "", nil, &task, 200)
	if task.Attempts != 1 || task.Code != "MATERIALIZATION_FAILED" {
		t.Fatal("failure state was not persisted")
	}
	requestJSON(t, f.admin, f.s.origin, "POST", taskPath+"/retry", "", map[string]string{"expected_version": "2"}, nil, 409)
	requestJSON(t, f.admin, f.s.origin, "POST", taskPath+"/retry", "", map[string]string{"expected_version": "1"}, nil, 200)
	f.s.rebuild(t)
	for range 3 {
		if err := worker.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	first, second := pull("0", 200), pull("0", 200)
	if len(first.Events) != 2 || len(second.Events) != 2 || first.Events[0].ID != second.Events[0].ID ||
		first.Events[0].Cutoff == nil || *first.Events[0].Cutoff != 1 || first.Events[1].Sequence != 2 {
		t.Fatalf("replay, ordering or cutoff mismatch: %+v", first.Events)
	}
	checkNodes("/before", 200)
	sqlExec(t, f.s.db, "UPDATE app_event SET event_type='unknown_fixture_event' WHERE registration_id=? AND seq=1", a.ID[:])
	if err := nodes[0].Sync(t.Context(), "node-0"); err == nil {
		t.Fatal("consumer accepted an unknown event type")
	}
	if count(t, business, "SELECT COUNT(*) FROM open_auth_inbox") != 0 {
		t.Fatal("consumer advanced beyond an unrecognized event")
	}
	sqlExec(t, f.s.db, "UPDATE app_event SET event_type='access_revoked' WHERE registration_id=? AND seq=1", a.ID[:])
	checkedBeforeAck := false
	beforeAck = func() {
		checkNodes("/before", 403)
		checkNodes("/after", 200)
		checkedBeforeAck = true
	}
	if err := nodes[0].Sync(t.Context(), "node-0"); err != nil {
		t.Fatal(err)
	}
	beforeAck = nil
	if !checkedBeforeAck {
		t.Fatal("did not observe both protected APIs before event acknowledgment")
	}
	checkNodes("/before", 403)
	checkNodes("/after", 200)
	ack(a, old.Epoch, "2", 200)
	ack(a, old.Epoch, "3", 409)
	if count(t, business, "SELECT COUNT(*) FROM open_auth_inbox") != 2 {
		t.Fatal("the shared inbox duplicated processed events")
	}

	// The oldest unacknowledged task remains broken both before and after the replay window.
	f.freeze(t, true, 200)
	f.freeze(t, false, 200)
	latest := f.admit(t, a, "a")
	sessionLock.Lock()
	sessions["/latest"] = latest
	sessionLock.Unlock()
	sqlExec(t, f.s.db, `CREATE TRIGGER fail_expired_head BEFORE INSERT ON app_event FOR EACH ROW
		BEGIN IF NEW.registration_id=UUID_TO_BIN('`+a.ID.String()+`') AND NEW.seq=3 THEN SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='isolated queue fault'; END IF; END`)
	if err := worker.Step(t.Context()); err == nil {
		t.Fatal("expected the next event to fail materialization")
	}
	var tooSoon application.Snapshot
	appCall(t, f.s, a.AppCredential, "POST", "/events/reconcile", map[string]string{"reason": "scheduled"}, &tooSoon, 200)
	appCall(t, f.s, a.AppCredential, "POST", "/events/reconcile/ack", map[string]string{"snapshot_ref": tooSoon.Ref}, nil, 409)
	sqlExec(t, f.s.db, `UPDATE outbox_event SET committed_at=TIMESTAMPADD(DAY,-8,UTC_TIMESTAMP(6)),next_attempt_at=UTC_TIMESTAMP(6)
		WHERE registration_id=? AND seq=3`, a.ID[:])
	if err := worker.Step(t.Context()); err == nil {
		t.Fatal("the aged queue head unexpectedly materialized")
	}
	var other application.PullResult
	appCall(t, f.s, b.AppCredential, "POST", "/events/pull", map[string]string{"stream_epoch": otherAdmission.Epoch, "acked_seq": "0"}, &other, 200)
	if len(other.Events) != 4 || other.Materialized != 4 {
		t.Fatalf("the independent registration stopped at %+v", other.Progress)
	}
	pull("2", 409)
	ack(a, old.Epoch, "4", 409)
	var baseline application.Snapshot
	appCall(t, f.s, a.AppCredential, "POST", "/events/reconcile", map[string]string{"reason": "gap"}, &baseline, 200)
	if baseline.Watermark != 4 || len(baseline.Items) != 1 || !baseline.Items[0].Eligible || baseline.Items[0].Cutoff != 3 {
		t.Fatalf("missing current eligibility or recent cutoff: %+v", baseline)
	}
	appCall(t, f.s, b.AppCredential, "POST", "/events/reconcile/ack", map[string]string{"snapshot_ref": baseline.Ref}, nil, 404)
	checkedBeforeBaselineAck := false
	beforeBaselineAck = func() {
		checkNodes("/after", 403)
		checkNodes("/latest", 200)
		checkedBeforeBaselineAck = true
	}
	if err := nodes[0].Sync(t.Context(), "node-0"); err != nil {
		t.Fatal(err)
	}
	beforeBaselineAck = nil
	if !checkedBeforeBaselineAck {
		t.Fatal("did not check both services before baseline acknowledgment")
	}
	checkNodes("/after", 403)
	checkNodes("/latest", 200)
	if got := pull("4", 200); got.Materialized != 2 || got.Delivered != 2 || got.EventAcked != 2 ||
		got.Reconciled != 4 || got.Acked != 4 || len(got.Events) != 0 {
		t.Fatalf("snapshot was counted as ordinary delivery: %+v", got.Progress)
	}
	var failedEvent, failedOp uuid.UUID
	if err := f.s.db.QueryRow(`SELECT event_id,operation_id FROM outbox_event WHERE registration_id=? AND seq=3
		AND materialized_at IS NULL AND NOT event_delivered AND NOT event_acked AND attempts=2`, a.ID[:]).Scan(&failedEvent, &failedOp); err != nil {
		t.Fatal("failed task and sequence were not retained", err)
	}
	var covered platform.OperationStatus
	requestJSON(t, f.admin, f.s.origin, "GET", "/v1/management/operations/"+failedOp.String(), "", nil, &covered, 200)
	if covered.Delivery == nil || covered.Delivery.Delivered != 1 || covered.Delivery.Acked != 0 || covered.Delivery.Reconciled != 1 {
		t.Fatalf("operation delivery did not distinguish snapshot coverage: %+v", covered.Delivery)
	}
	requestJSON(t, f.admin, f.s.origin, "GET", "/v1/management/tasks/"+failedEvent.String(), "", nil, &task, 200)
	if task.State != "reconciled" || task.Code != "MATERIALIZATION_FAILED" || task.Version != 3 {
		t.Fatalf("failed task was not queryable after reconciliation: %+v", task)
	}
	f.lifecycle(t, a.ID, "", "pause", "1", nil, 200)
	if err := worker.Step(t.Context()); err != nil {
		t.Fatal(err)
	}
	ack(a, old.Epoch, "5", 409)
	if got := pull("4", 200); len(got.Events) != 1 || got.Events[0].Sequence != 5 || got.Delivered != 5 {
		t.Fatalf("event delivery did not resume at the next sequence: %+v", got.Progress)
	}
	if err := nodes[0].Sync(t.Context(), "node-0"); err != nil {
		t.Fatal(err)
	}
	if got := pull("5", 200); got.EventAcked != 5 || got.Reconciled != 4 || len(got.Events) != 0 {
		t.Fatalf("bad resumed progress: %+v", got.Progress)
	}
	for i := 0; i < 100; i++ {
		id := uuid.New()
		login := fmt.Sprintf("snapshot-fixture-%03d", i)
		sqlExec(t, f.s.db, `INSERT INTO account(id,home_base_id,login_name,display_name,state,created_at)
			VALUES (?,?,?,?,'active',UTC_TIMESTAMP(6))`, id[:], f.owner.Base[:], login, login)
		sqlExec(t, f.s.db, `INSERT INTO app_subject(registration_id,account_id,external_subject,first_bound_at,first_admitted_at)
			VALUES (?,?,?,UTC_TIMESTAMP(6),UTC_TIMESTAMP(6))`, a.ID[:], id[:], id.String())
	}
	var page1, page2 application.Snapshot
	appCall(t, f.s, a.AppCredential, "POST", "/events/reconcile", map[string]string{"reason": "scheduled"}, &page1, 200)
	if len(page1.Items) != 100 || page1.Next == nil {
		t.Fatal("snapshot first page is incomplete")
	}
	appCall(t, f.s, a.AppCredential, "POST", "/events/reconcile/ack", map[string]string{"snapshot_ref": page1.Ref}, nil, 409)
	appCall(t, f.s, a.AppCredential, "POST", "/events/reconcile", map[string]any{"snapshot_ref": page1.Ref, "offset": 200}, nil, 409)
	appCall(t, f.s, a.AppCredential, "POST", "/events/reconcile", map[string]any{"snapshot_ref": page1.Ref, "offset": *page1.Next}, &page2, 200)
	if page1.Watermark != page2.Watermark || page1.Epoch != page2.Epoch || page2.Next != nil || len(page2.Items) != 1 {
		t.Fatal("snapshot changed between pages")
	}
	appCall(t, f.s, a.AppCredential, "POST", "/events/reconcile/ack", map[string]string{"snapshot_ref": page1.Ref}, nil, 200)
	appCall(t, f.s, a.AppCredential, "POST", "/events/reconcile/ack", map[string]string{"snapshot_ref": page1.Ref}, nil, 200)
	stale := uuid.New()
	sqlExec(t, f.s.db, `UPDATE reconcile_batch SET stream_epoch=? WHERE registration_id=? AND acknowledged_at IS NOT NULL
		ORDER BY created_at DESC LIMIT 1`, stale[:], a.ID[:])
	appCall(t, f.s, a.AppCredential, "POST", "/events/reconcile/ack", map[string]string{"snapshot_ref": page1.Ref}, nil, 409)
	rotated := f.lifecycle(t, a.ID, "", "reissue_application", "2", nil, 200)
	if err := nodes[0].Sync(t.Context(), "node-0"); err == nil {
		t.Fatal("old pipe reported healthy after explicit denial")
	}
	checkNodes("/latest", 403)
	restarted, err := appinbox.New(business, http.DefaultClient, f.s.origin, a.ID.String(), a.AppCredential)
	if err != nil {
		t.Fatal(err)
	}
	if allow, err := restarted.Allows(t.Context(), latest); err != nil || allow {
		t.Fatalf("old credential denial lost on restart: %t %v", allow, err)
	}
	replacement, err := appinbox.New(business, http.DefaultClient, f.s.origin, a.ID.String(), rotated.AppCredential)
	if err != nil {
		t.Fatal(err)
	}
	if err := replacement.Sync(t.Context(), "node-0"); err != nil {
		t.Fatal(err)
	}
	if allow, err := replacement.Allows(t.Context(), latest); err != nil || !allow {
		t.Fatal("replacement credential did not preserve valid newer admission")
	}
	t.Logf("registration=%s epoch=%s ordinary and baseline ACKs reached 2 and %d; failed task=%s operation=%s; resumed seq=5. Both APIs before each ACK: older=403, renewed=200; admissions=%d/%d/%d",
		a.ID, old.Epoch, baseline.Watermark, failedEvent, failedOp, old.Sequence, fresh.Sequence, latest.Sequence)
}

func TestM3CredentialLifecycle(t *testing.T) {
	f := newM3Fixture(t)
	a := f.register(t, "credentials")
	cred := a.AppCredential
	hb := func(raw, name string, status int) application.Heartbeat {
		t.Helper()
		var out application.Heartbeat
		appCall(t, f.s, raw, "POST", "/heartbeat", map[string]string{"instance_name": name}, &out, status)
		return out
	}
	first := hb(cred, "one", 200)
	second := hb(cred, "two", 200)
	if second.ExpiresAt.Before(first.ExpiresAt) || first.Version != 1 {
		t.Fatal("heartbeat regressed credential expiry")
	}
	var status application.ConnectionStatus
	appCall(t, f.s, cred, "GET", "/status", nil, &status, 200)
	if len(status.Instances) != 2 || !status.Instances[1].Connected {
		t.Fatal("missing instance heartbeats")
	}
	f.lifecycle(t, a.ID, "", "pause", "1", nil, 200)
	hb(cred, "one", 200)
	f.lifecycle(t, a.ID, "", "resume", "1", nil, 409)
	f.lifecycle(t, a.ID, "", "configure", "2", map[string]any{"redirect_uri": f.s.origin + "/changed"}, 200)
	f.lifecycle(t, a.ID, "", "resume", "3", nil, 200)
	closeAt := time.Now().UTC().Add(time.Hour)
	f.lifecycle(t, a.ID, "", "schedule_close", "4", map[string]any{"close_at": closeAt}, 200)
	scheduled := hb(cred, "one", 200)
	if scheduled.CloseAt == nil || status.ExpiresAt == nil || scheduled.ExpiresAt.Before(*status.ExpiresAt) {
		t.Fatal("planned closure shortened the credential deadline")
	}
	if again := hb(cred, "two", 200); !again.ExpiresAt.Equal(scheduled.ExpiresAt) {
		t.Fatal("heartbeat extended a scheduled credential")
	}
	key := uuid.NewString()
	newApp := f.lifecycle(t, a.ID, key, "reissue_application", "5", nil, 200)
	if newApp.AppCredential == "" || newApp.OIDCSecret != "" {
		t.Fatal("wrong secret was issued")
	}
	replay := f.lifecycle(t, a.ID, key, "reissue_application", "5", nil, 200)
	if replay.Operation != newApp.Operation || replay.AppCredential != "" || !replay.SecretUnavailable {
		t.Fatal("credential replay re-exposed secret")
	}
	appCall(t, f.s, cred, "POST", "/events/ack", map[string]string{"stream_epoch": first.Epoch.String(), "seq": "0"}, nil, 401)
	if v := hb(newApp.AppCredential, "one", 200); v.CloseAt == nil || !v.CloseAt.Equal(*scheduled.CloseAt) || v.Version != 2 {
		t.Fatal("application reissue changed the close plan")
	}
	newOIDC := f.lifecycle(t, a.ID, "", "reissue_oidc", "6", nil, 200)
	if newOIDC.OIDCSecret == "" || newOIDC.AppCredential != "" || hb(newApp.AppCredential, "one", 200).Version != 2 {
		t.Fatal("OIDC rotation replaced application credential")
	}
	client := f.oauth(t, "credentials", a.OIDCSecret)
	client.RedirectURL = f.s.origin + "/changed"
	v := oauth2.GenerateVerifier()
	res, err := f.user.Get(client.AuthCodeURL(testSecret(16), oidc.Nonce(testSecret(16)), oauth2.S256ChallengeOption(v)))
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, res, 303)
	u, _ := res.Location()
	if _, err := client.Exchange(t.Context(), u.Query().Get("code"), oauth2.VerifierOption(v)); err == nil {
		t.Fatal("old OIDC secret accepted")
	}
	client.ClientSecret = newOIDC.OIDCSecret
	token, err := client.Exchange(t.Context(), u.Query().Get("code"), oauth2.VerifierOption(v))
	if err != nil {
		t.Fatal(err)
	}
	var admitted, again, renewed, retry access.Admission
	proof := map[string]any{"access_token": token.AccessToken, "ttl_seconds": 120}
	admitKey := uuid.NewString()
	callAdmit := func(credential, key string) *http.Response {
		data, _ := json.Marshal(proof)
		return resourceRequest(t, http.DefaultClient, f.s.origin, "POST", "/v2/application/admissions", credential, "", key, "application/json", data)
	}
	assertBusinessError(t, callAdmit(newApp.AppCredential, ""), 400, "INVALID_REQUEST")
	assertBusinessError(t, callAdmit(newApp.AppCredential, "bad key!"), 400, "INVALID_REQUEST")
	if count(t, f.s.db, "SELECT COUNT(*) FROM admission WHERE registration_id=?", a.ID[:]) != 0 {
		t.Fatal("an invalid idempotency key created an admission")
	}
	readJSONResponse(t, callAdmit(newApp.AppCredential, admitKey), &admitted, 200)
	readJSONResponse(t, callAdmit(newApp.AppCredential, admitKey), &again, 200)
	if admitted.Reference != again.Reference || admitted.ExpiresAt.Sub(admitted.ConfirmedAt) != 2*time.Minute || !admitted.ExpiresAt.Equal(again.ExpiresAt) {
		t.Fatal("idempotent admission changed the session basis or deadline")
	}
	proof["ttl_seconds"] = 121
	assertBusinessError(t, callAdmit(newApp.AppCredential, admitKey), 409, "IDEMPOTENCY_CONFLICT")
	proof["ttl_seconds"] = 120
	assertBusinessError(t, callAdmit(testSecret(32), admitKey), 401, "APP_CREDENTIAL_INVALID")
	other := f.register(t, "credential-scope")
	assertBusinessError(t, callAdmit(other.AppCredential, admitKey), 403, "ACCESS_DENIED")
	proof["access_token"] = "invalid-user-proof"
	assertBusinessError(t, callAdmit(newApp.AppCredential, admitKey), 401, "USER_PROOF_INVALID")
	proof["access_token"] = token.AccessToken
	appCall(t, f.s, newApp.AppCredential, "POST", "/admissions/renew", map[string]string{"admission_ref": admitted.Reference}, &renewed, 200)
	appCall(t, f.s, newApp.AppCredential, "POST", "/admissions/renew", map[string]string{"admission_ref": admitted.Reference}, &retry, 200)
	if renewed.Reference != retry.Reference || renewed.Reference == admitted.Reference {
		t.Fatal("renewal retry forked the session")
	}
	badRenew, _ := json.Marshal(map[string]string{"admission_ref": admitted.Reference})
	assertBusinessError(t, resourceRequest(t, http.DefaultClient, f.s.origin, "POST", "/v2/application/admissions/renew", other.AppCredential,
		"", "", "application/json", badRenew), 403, "ACCESS_DENIED")
	f.lifecycle(t, a.ID, "", "cancel_close", "7", nil, 200)
	sqlExec(t, f.s.db, "UPDATE app_registration SET credential_expires_at=TIMESTAMPADD(SECOND,-1,UTC_TIMESTAMP(6)) WHERE id=?", a.ID[:])
	hb(newApp.AppCredential, "two", 401)
	requestJSON(t, f.admin, f.s.origin, "GET", "/v1/management/registrations/"+a.ID.String()+"/delivery", "", nil, &status, 200)
	if status.State != "active" {
		t.Fatal("credential expiry closed the registration")
	}
	newApp = f.lifecycle(t, a.ID, "", "reissue_application", "8", nil, 200)
	f.lifecycle(t, a.ID, "", "schedule_close", "9", map[string]any{"close_at": closeAt}, 200)
	sqlExec(t, f.s.db, "UPDATE app_registration SET close_at=TIMESTAMPADD(SECOND,-1,UTC_TIMESTAMP(6)) WHERE id=?", a.ID[:])
	sqlExec(t, f.s.db, `CREATE TRIGGER reject_due_receipt BEFORE INSERT ON operation_receipt FOR EACH ROW
		BEGIN IF NEW.operation_name='registration_close_due' THEN SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='receipt unavailable'; END IF; END`)
	if err := f.s.platform.Applications.CloseDue(t.Context()); err == nil {
		t.Fatal("planned closure should fail if its receipt cannot be saved")
	}
	if count(t, f.s.db, "SELECT COUNT(*) FROM app_registration WHERE id=? AND state='active' AND version=10", a.ID[:]) != 1 ||
		count(t, f.s.db, "SELECT COUNT(*) FROM outbox_event WHERE registration_id=? AND safe_payload->>'$.registration_state'='closed'", a.ID[:]) != 0 ||
		count(t, f.s.db, "SELECT COUNT(*) FROM audit_entry WHERE action='registration_close_due'") != 0 {
		t.Fatal("plan closure survived a rolled-back receipt")
	}
	sqlExec(t, f.s.db, "DROP TRIGGER reject_due_receipt")
	if err := f.s.platform.Applications.CloseDue(t.Context()); err != nil {
		t.Fatal(err)
	}
	hb(newApp.AppCredential, "one", 401)
	f.lifecycle(t, a.ID, "", "cancel_close", "10", nil, 410)
	requestJSON(t, f.admin, f.s.origin, "GET", "/v1/management/registrations/"+a.ID.String()+"/delivery", "", nil, &status, 200)
	if status.State != "closed" || !status.UnconfirmedClosure || status.Cutoff == 0 {
		t.Fatalf("missing terminal cutoff: %+v", status)
	}
	var audits platform.AuditPage
	requestJSON(t, f.admin, f.s.origin, "GET", "/v1/management/audit?action=registration_close_due", "", nil, &audits, 200)
	if len(audits.Data) != 1 || audits.Data[0].Operation == nil || audits.Data[0].Registration == nil || *audits.Data[0].Registration != a.ID {
		t.Fatalf("planned closure audit link missing: %+v", audits)
	}
	autoClose := *audits.Data[0].Operation
	f.s.rebuild(t)
	if err := f.s.platform.Applications.CloseDue(t.Context()); err != nil {
		t.Fatal(err)
	}
	var receipt platform.OperationStatus
	requestJSON(t, f.admin, f.s.origin, "GET", "/v1/management/operations/"+autoClose.String(), "", nil, &receipt, 200)
	if receipt.Operation != autoClose || receipt.ID != a.ID || receipt.State != "closed" || receipt.Version != "11" || receipt.Delivery == nil ||
		receipt.Delivery.Events != 1 || receipt.Delivery.Unconfirmed != 1 || receipt.Delivery.Acked != 0 {
		t.Fatalf("bad planned closure receipt after restart: %+v", receipt)
	}
	appCall(t, f.s, newApp.AppCredential, "POST", "/events/reconcile", map[string]string{"reason": "reconnect"}, nil, 401)
	var next operation.Result
	requestJSON(t, f.admin, f.s.origin, "POST", "/v1/management/registrations", "", map[string]any{
		"base_id": f.owner.Base, "app_key": "credentials", "name": "New registration", "client_id": "new-credentials-client",
		"audience": "new-credentials-api", "redirect_uri": f.s.origin + "/replacement", "ttl_seconds": 172800, "directory_preset": "production", "reason": "New client registration",
	}, &next, 200)
	if next.ID == a.ID {
		t.Fatal("new registration reused old identity")
	}
	t.Logf("registration=%s scheduled close operation=%s cutoff=%d, same receipt after worker restarted, terminal event unconfirmed; v2 admission idempotency and JSON renewal verified", a.ID, autoClose, status.Cutoff)
	race := f.register(t, "racing-credentials")
	f.lifecycle(t, race.ID, "", "schedule_close", "1", map[string]any{"close_at": closeAt}, 200)
	type raceResult struct {
		action string
		status int
		err    error
	}
	start := make(chan struct{})
	got := make(chan raceResult, 3)
	for _, action := range []string{"cancel_close", "reissue_application", "heartbeat"} {
		go func() {
			<-start
			path := "/v1/management/registrations/" + race.ID.String() + "/lifecycle"
			client := f.admin
			body := map[string]string{"action": action, "expected_version": "2", "reason": "Concurrent M3 test"}
			headers := map[string]string{"Origin": f.s.origin, "X-CSRF-Token": browserCookie(f.admin, f.s.origin, "open_auth_csrf"),
				"Idempotency-Key": uuid.NewString(), "Content-Type": "application/json"}
			if action == "heartbeat" {
				path, client = "/v2/application/heartbeat", http.DefaultClient
				body = map[string]string{"instance_name": "racing-node"}
				headers["Authorization"] = "Bearer " + race.AppCredential
			}
			data, _ := json.Marshal(body)
			req, err := http.NewRequestWithContext(t.Context(), "POST", f.s.origin+path, bytes.NewReader(data))
			if err != nil {
				got <- raceResult{action: action, err: err}
				return
			}
			for k, v := range headers {
				req.Header.Set(k, v)
			}
			res, err := client.Do(req)
			if err != nil {
				got <- raceResult{action: action, err: err}
				return
			}
			res.Body.Close()
			got <- raceResult{action: action, status: res.StatusCode}
		}()
	}
	close(start)
	winner := ""
	for range 3 {
		result := <-got
		if result.err != nil {
			t.Fatal(result.err)
		}
		switch {
		case result.action == "heartbeat":
			if result.status != 200 && result.status != 401 {
				t.Fatalf("unexpected heartbeat race outcome: %d", result.status)
			}
		case result.status == 200 && winner == "":
			winner = result.action
		case result.status != 409:
			t.Fatalf("concurrent mutation was not rejected: %+v", result)
		}
	}
	requestJSON(t, f.admin, f.s.origin, "GET", "/v1/management/registrations/"+race.ID.String()+"/delivery", "", nil, &status, 200)
	if winner == "" || (winner == "reissue_application") != (status.CloseAt != nil) ||
		status.ExpiresAt == nil || status.ExpiresAt.Before(first.ServerTime) {
		t.Fatalf("race corrupted registration state: winner %s", winner)
	}
}

func TestM3UpgradeBaseline3(t *testing.T) {
	db := databaseAtBaseline(t, m3Migration)
	base, reg, epoch, op, event, person := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	admitted, admittedEvent, prior, newer := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	closedReg, closeOp, terminalEvent := uuid.New(), uuid.New(), uuid.New()
	priorProgress, priorBatch, deliveredEvent := uuid.New(), uuid.New(), uuid.New()
	sqlExec(t, db, "INSERT INTO organization (id,kind,name,state) VALUES (?,'base','Legacy base','active')", base[:])
	sqlExec(t, db, `INSERT INTO app_registration (id,app_key,name,base_id,state,ttl_seconds,credential_version,fingerprint_version,credential_digest,credential_expires_at)
		VALUES (?,'legacy-app','Legacy application',?,'active',86400,1,1,REPEAT('a',32),UTC_TIMESTAMP(6)+INTERVAL 1 DAY)`, reg[:], base[:])
	sqlExec(t, db, `INSERT INTO account (id,home_base_id,login_name,display_name,state,created_at)
		VALUES (?,?,'legacy-member','Legacy member','active',UTC_TIMESTAMP(6))`, person[:], base[:])
	sqlExec(t, db, `INSERT INTO app_subject (registration_id,account_id,external_subject,first_bound_at,instant_cutoff)
		VALUES (?,?,?,UTC_TIMESTAMP(6),1)`, reg[:], person[:], person.String())
	sqlExec(t, db, "INSERT INTO delivery_progress(registration_id,stream_epoch,committed_seq) VALUES (?,?,2)", reg[:], epoch[:])
	sqlExec(t, db, `INSERT INTO outbox_event(event_id,operation_id,registration_id,stream_epoch,seq,event_type,safe_payload,committed_at,next_attempt_at)
		VALUES (?,?,?,?,1,'access_revoked',JSON_OBJECT('scope','subject','subject',?,'revocation_mode','immediate','instant_cutoff','1'),UTC_TIMESTAMP(6),UTC_TIMESTAMP(6))`,
		event[:], op[:], reg[:], epoch[:], person.String())
	sqlExec(t, db, `INSERT INTO account (id,home_base_id,login_name,display_name,state,created_at)
		VALUES (?,?,'legacy-admitted','Legacy admitted member','active',UTC_TIMESTAMP(6))`, admitted[:], base[:])
	sqlExec(t, db, `INSERT INTO app_subject (registration_id,account_id,external_subject,first_bound_at,first_admitted_at,instant_cutoff)
		VALUES (?,?,?,TIMESTAMPADD(SECOND,-5,UTC_TIMESTAMP(6)),TIMESTAMPADD(SECOND,5,UTC_TIMESTAMP(6)),2)`, reg[:], admitted[:], admitted.String())
	sqlExec(t, db, `UPDATE app_subject SET first_admitted_at=first_bound_at WHERE registration_id=? AND account_id=?`, reg[:], person[:])
	for _, item := range []struct {
		id, account uuid.UUID
		seq         int
	}{{prior, admitted, 0}, {newer, person, 1}} {
		previous := uuid.New()
		sqlExec(t, db, `INSERT INTO admission (id,fingerprint_version,ref_digest,registration_id,account_id,previous_id,recovery_generation,
			stream_epoch,admitted_seq,confirmed_at,expires_at) VALUES (?,1,UNHEX(SHA2(?,256)),?,?,?,0,?,?,UTC_TIMESTAMP(6),TIMESTAMPADD(HOUR,1,UTC_TIMESTAMP(6)))`,
			item.id[:], item.id[:], reg[:], item.account[:], previous[:], epoch[:], item.seq)
	}
	sqlExec(t, db, `INSERT INTO outbox_event(event_id,operation_id,registration_id,stream_epoch,seq,event_type,safe_payload,committed_at,next_attempt_at)
		VALUES (?,?,?,?,2,'access_revoked',JSON_OBJECT('scope','subject','subject',?,'revocation_mode','immediate','instant_cutoff','2'),UTC_TIMESTAMP(6),UTC_TIMESTAMP(6))`,
		admittedEvent[:], op[:], reg[:], epoch[:], admitted.String())
	sqlExec(t, db, `INSERT INTO app_registration (id,app_key,name,base_id,state,ttl_seconds) VALUES (?,'legacy-closed','Legacy closed',?,'closed',86400)`,
		closedReg[:], base[:])
	sqlExec(t, db, `INSERT INTO delivery_progress (registration_id,stream_epoch,committed_seq,instant_cutoff) VALUES (?,?,1,1)`, closedReg[:], epoch[:])
	sqlExec(t, db, `INSERT INTO outbox_event(event_id,operation_id,registration_id,stream_epoch,seq,event_type,safe_payload,committed_at,next_attempt_at)
		VALUES (?,?,?,?,1,'registration_changed',JSON_OBJECT('scope','registration','registration_state','closed','revocation_mode','instant','instant_cutoff','1'),UTC_TIMESTAMP(6),UTC_TIMESTAMP(6))`,
		terminalEvent[:], closeOp[:], closedReg[:], epoch[:])
	audit := uuid.New()
	sqlExec(t, db, `INSERT INTO audit_entry (id,occurred_at,retain_until,category,registration_id,scope_org_id,action,outcome,result_code,operation_id)
		VALUES (?,UTC_TIMESTAMP(6),TIMESTAMPADD(DAY,365,UTC_TIMESTAMP(6)),'business_write',?,?,'registration_close_due','success','OK',?)`,
		audit[:], closedReg[:], base[:], closeOp[:])
	sqlExec(t, db, `INSERT INTO app_registration (id,app_key,name,base_id,state,ttl_seconds) VALUES (?,'legacy-progress','Legacy progress',?,'paused',86400)`,
		priorProgress[:], base[:])
	sqlExec(t, db, `INSERT INTO delivery_progress (registration_id,stream_epoch,committed_seq,materialized_seq,delivered_seq,ack_seq)
		VALUES (?,?,2,2,2,1)`, priorProgress[:], epoch[:])
	sqlExec(t, db, `INSERT INTO reconcile_batch (id,fingerprint_version,ref_digest,registration_id,stream_epoch,watermark,registration_cutoff,
		snapshot_payload,item_count,created_at,expires_at,acknowledged_at)
		VALUES (?,1,UNHEX(SHA2(?,256)),?,?,1,0,JSON_ARRAY(),0,TIMESTAMPADD(SECOND,-1,UTC_TIMESTAMP(6)),TIMESTAMPADD(MINUTE,1,UTC_TIMESTAMP(6)),UTC_TIMESTAMP(6))`,
		priorBatch[:], priorBatch[:], priorProgress[:], epoch[:])
	sqlExec(t, db, `INSERT INTO outbox_event(event_id,operation_id,registration_id,stream_epoch,seq,event_type,safe_payload,committed_at,next_attempt_at,materialized_at)
		VALUES (?,?,?,?,2,'watermark',JSON_OBJECT('scope','registration'),UTC_TIMESTAMP(6),UTC_TIMESTAMP(6),UTC_TIMESTAMP(6))`,
		deliveredEvent[:], op[:], priorProgress[:], epoch[:])
	if count(t, db, "SELECT baseline_version FROM schema_baseline WHERE singleton=1") != 3 {
		t.Fatal("migration fixture must start at version 3")
	}
	for _, migration := range []string{m3Migration, p02Migration} {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "schemas", "mysql", migration))
		if err != nil {
			t.Fatal(err)
		}
		for _, query := range strings.Split(string(data), ";") {
			if strings.TrimSpace(query) != "" {
				sqlExec(t, db, query)
			}
		}
	}
	if count(t, db, "SELECT baseline_version FROM schema_baseline WHERE singleton=1") != 5 ||
		count(t, db, "SELECT COUNT(*) FROM app_registration WHERE version=1 AND credential_digest=REPEAT('a',32)") != 1 {
		t.Fatal("M3 upgrade replaced existing application state")
	}
	tx, err := dbx.Begin(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	progress, err := delivery.ReadProgress(t.Context(), tx, priorProgress)
	_ = tx.Rollback()
	if err != nil || progress.Acked != 1 || progress.EventAcked != 0 || progress.Reconciled != 1 || progress.Delivered != 2 ||
		count(t, db, "SELECT COUNT(*) FROM outbox_event WHERE event_id=? AND event_delivered AND NOT event_acked", deliveredEvent[:]) != 1 {
		t.Fatalf("legacy progress conflated ordinary delivery and snapshots: %+v (%v)", progress, err)
	}
	worker := delivery.Worker{DB: db}
	for range 2 {
		if err := worker.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if count(t, db, "SELECT COUNT(*) FROM app_event WHERE event_id=? AND seq=1 AND event_type='watermark' AND JSON_LENGTH(public_payload)=1", event[:]) != 1 ||
		count(t, db, "SELECT instant_cutoff FROM app_subject WHERE account_id=?", person[:]) != 1 ||
		count(t, db, `SELECT COUNT(*) FROM app_event WHERE event_id=? AND seq=2 AND event_type='access_revoked'
			AND public_payload->>'$.instant_cutoff'='2' AND public_payload->>'$.revocation_mode'='instant'`, admittedEvent[:]) != 1 {
		t.Fatal("migration did not preserve a proven revocation and filter the later admission")
	}
	if count(t, db, `SELECT COUNT(*) FROM operation_receipt WHERE operation_id=? AND safe_result->>'$.state'='closed' AND result_ref=?`,
		closeOp[:], closedReg.String()) != 1 {
		t.Fatal("legacy terminal audit did not produce a verifiable receipt")
	}
	sqlExec(t, db, `UPDATE outbox_event SET committed_at=TIMESTAMPADD(DAY,-16,UTC_TIMESTAMP(6)),materialized_at=TIMESTAMPADD(DAY,-15,UTC_TIMESTAMP(6))
		WHERE event_id=?`, terminalEvent[:])
	if err := worker.Maintain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if count(t, db, "SELECT COUNT(*) FROM outbox_event WHERE event_id=? AND NOT event_acked", terminalEvent[:]) != 1 {
		t.Fatal("terminal event summary was lost to delivery retention")
	}
	t.Logf("baseline 3 to 5 registration=%s epoch=%s: seq=1 kept a private watermark, seq=2 retained the instant cutoff; legacy closure operation=%s", reg, epoch, closeOp)
}
