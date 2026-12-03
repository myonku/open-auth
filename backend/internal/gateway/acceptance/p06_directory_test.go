package acceptance_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"open-auth/appdirectory"
	"open-auth/appinbox"
	"open-auth/internal/authenticator/application"
	"open-auth/internal/authenticator/delivery"
	"open-auth/internal/authenticator/directory"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/directorypilot"
)

type directoryPilot struct {
	app    operation.Result
	cfg    directorypilot.Config
	db     *sql.DB
	node   *directorypilot.Service
	origin string
}

func p06Configure(t *testing.T, f m3Fixture, browser *http.Client, reg uuid.UUID, version, preset, permission, local string, duties bool, roots []uuid.UUID, code int) {
	t.Helper()
	requestJSON(t, browser, f.s.origin, "POST", "/v1/management/registrations/"+reg.String()+"/directory", "", map[string]any{
		"preset": preset, "permission": permission, "local_accounts": local, "include_duties": duties, "root_ids": roots, "expected_version": version, "reason": "P06 exact scope approval",
	}, nil, code)
}

func pilotDatabase(t *testing.T) *sql.DB {
	t.Helper()
	db := databaseAtBaseline(t, "001_organization.sql")
	root := filepath.Join("..", "..", "..")
	for _, file := range []string{"appinbox/schema.sql", "appdirectory/schema.sql", "internal/directorypilot/schema.sql"} {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			t.Fatal(err)
		}
		for _, statement := range strings.Split(string(data), ";") {
			if strings.TrimSpace(statement) != "" {
				sqlExec(t, db, statement)
			}
		}
	}
	return db
}

func p06Pilot(t *testing.T, f m3Fixture, key, preset, permission, local string, roots []uuid.UUID, duties bool, client *http.Client) directoryPilot {
	t.Helper()
	listener := httptest.NewUnstartedServer(nil)
	origin := "http://" + listener.Listener.Addr().String()
	var app operation.Result
	requestJSON(t, f.admin, f.s.origin, "POST", "/v1/management/registrations", "", map[string]any{
		"base_id": f.owner.Base, "app_key": key, "name": preset, "client_id": key, "audience": "p06-" + key, "redirect_uri": origin + "/callback",
		"launch_uri":  origin + "/login",
		"ttl_seconds": 86400, "directory_preset": preset, "reason": "P06 independent business database",
	}, &app, 200)
	p06Configure(t, f, f.user, app.ID, "1", preset, permission, local, duties, roots, 403)
	p06Configure(t, f, f.admin, app.ID, "1", preset, permission, local, duties, roots, 200)
	cfg := directorypilot.Config{Origin: origin, Issuer: f.s.origin, Preset: preset, Instance: key + "-first", Registration: app.ID,
		ClientID: key, ClientSecret: app.OIDCSecret, Credential: app.AppCredential, Maintainer: "pilot-maintainer", MaintainerPassword: testSecret(18)}
	db := pilotDatabase(t)
	p, err := directorypilot.New(t.Context(), db, client, cfg)
	if err != nil {
		t.Fatal(err)
	}
	listener.Config.Handler = p.Handler()
	listener.Start()
	t.Cleanup(listener.Close)
	if err := p.SyncSafety(t.Context()); err != nil {
		t.Fatal(err)
	}
	return directoryPilot{app: app, cfg: cfg, db: db, node: p, origin: origin}
}

func (p directoryPilot) status(t *testing.T, s *testServer) appdirectory.DirectoryStatus {
	t.Helper()
	var status appdirectory.DirectoryStatus
	appCall(t, s, p.app.AppCredential, "GET", "/directory/status", nil, &status, 200)
	return status
}

func (p directoryPilot) maintainer(t *testing.T) *http.Client {
	t.Helper()
	browser := newBrowser(t)
	requestJSON(t, browser, p.origin, "POST", "/local/login", "", map[string]string{"login": p.cfg.Maintainer, "password": p.cfg.MaintainerPassword}, nil, 200)
	return browser
}

func p06PilotLogin(t *testing.T, s *testServer, p directoryPilot, login, password string) *http.Client {
	t.Helper()
	browser := newBrowser(t)
	auth := pilotRedirect(t, browser, p.origin+"/login")
	response, err := browser.Get(auth.String())
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, response, 200)
	interaction := browserCookie(browser, s.origin, "open_auth_interaction")
	response, err = browser.PostForm(s.origin+"/oidc/login", url.Values{"username": {login}, "password": {password}, "interaction": {interaction}})
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, response, 303)
	callback, err := response.Location()
	if err != nil {
		t.Fatal(err)
	}
	if next := pilotRedirect(t, browser, callback.String()); next.Path != "/protected" {
		t.Fatal("OIDC callback did not create a business session")
	}
	return browser
}

func p06PilotQuickLogin(t *testing.T, s *testServer, p directoryPilot, browser *http.Client, personID string) {
	t.Helper()
	var launch struct {
		URL string `json:"launch_url"`
	}
	requestJSON(t, browser, s.origin, "POST", "/v1/management/me/applications/"+p.app.ID.String()+"/launch", "", map[string]string{}, &launch, 200)
	authorize := pilotRedirect(t, browser, launch.URL)
	if authorize.Query().Get("prompt") != "none" || authorize.Query().Get("open_auth_launch") == "" {
		t.Fatal("the pilot did not request silent authorization with the launch reference")
	}
	callback := pilotRedirect(t, browser, authorize.String())
	if callback.Query().Get("code") == "" || pilotRedirect(t, browser, callback.String()).Path != "/protected" {
		t.Fatal("the silent callback did not create a business session")
	}
	// The launch reference is consumed by the authorization code transaction.
	if reused := pilotRedirect(t, browser, authorize.String()); reused.Query().Get("error") != "login_required" || reused.Query().Has("code") {
		t.Fatal("a used launch reference returned a second code")
	}
	var person struct{ ID string }
	requestJSON(t, browser, p.origin, "GET", "/protected", "", nil, &person, 200)
	if person.ID != personID {
		t.Fatal("quick login did not select the existing business person")
	}
	requestJSON(t, browser, p.origin, "POST", "/session/renew", "", nil, nil, 200)
}

func TestP06DirectoryPilots(t *testing.T) {
	f := newM3Fixture(t)
	s := f.s
	peer := createTestBase(t, s, f.admin, f.adminPassword, "P06 approved second base")
	staff := consolePerson(t, f, f.owner.Base, "P06 Shared Display")
	p06Alias(t, s, staff.browser, "worker-p06", staff.Password, "", p06Me(t, s, staff.browser).Version, 200)
	a := p06Organization(t, f, f.owner.Base, f.owner.ID, "department", "P06 Source")
	b := p06Organization(t, f, f.owner.Base, f.owner.ID, "department", "P06 Target")
	archive := p06Organization(t, f, b, f.owner.ID, "group", "P06 Archive Candidate")
	from := p06Member(t, f, a, staff.id)
	ownerMembership := p06Member(t, f, a, f.owner.ID)
	var pending operation.Result
	requestJSON(t, f.admin, s.origin, "POST", "/v1/management/accounts", "", map[string]any{
		"acting_org_id": a, "display_name": "P06 Pending Personnel", "reason": "Directory includes pending personnel",
	}, &pending, 200)
	for i := range 205 {
		id := uuid.New()
		sqlExec(t, s.db, "INSERT INTO organization (id,parent_id,kind,name,state) VALUES (?,?,'group',?,'active')", id[:], b[:], fmt.Sprintf("P06 snapshot row %03d", i))
	}
	var dropAck atomic.Bool
	var dropPage atomic.Int32
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/v2/application/directory/snapshots/page" && dropPage.Load() > 0 && dropPage.Add(-1) == 0 {
			return nil, errors.New("directory snapshot page interrupted")
		}
		if r.URL.Path == "/v2/application/directory/events/ack" && dropAck.CompareAndSwap(true, false) {
			return nil, errors.New("directory ACK connection interrupted")
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	admin := p06Pilot(t, f, "p06-attendance", directorypilot.Administrative, "mirror", "maintenance", []uuid.UUID{f.owner.Base, peer.owner.Base}, true, &http.Client{Transport: transport, Timeout: 5 * time.Second})
	prod := p06Pilot(t, f, "p06-production", directorypilot.Production, "lookup", "unmapped", []uuid.UUID{a}, false, nil)
	withoutDirectory := f.register(t, "p06-without-directory")
	onlineAdmission := f.admit(t, withoutDirectory, "p06-without-directory")
	appCall(t, s, withoutDirectory.AppCredential, "POST", "/directory/lookup", appdirectory.Identity{Issuer: s.origin, Subject: staff.id.String()}, nil, 403)
	appCall(t, s, "invalid", "GET", "/directory/status", nil, nil, 401)
	p06Configure(t, f, f.admin, admin.app.ID, "1", "administrative", "mirror", "maintenance", false, nil, 409)
	var configured application.DirectoryAdminView
	requestJSON(t, f.admin, s.origin, "GET", "/v1/management/registrations/"+admin.app.ID.String()+"/directory", "", nil, &configured, 200)
	if configured.ScopeVersion != 2 || len(configured.Roots) != 2 || !configured.Duties ||
		count(t, s.db, "SELECT COUNT(*) FROM audit_entry WHERE registration_id=? AND action='registration_directory_configure' AND JSON_UNQUOTE(JSON_EXTRACT(safe_details,'$.scope_version'))='2'", admin.app.ID[:]) != 1 {
		t.Fatal("registration scope, version or durable audit does not match the approved roots")
	}

	start := admin.status(t, s)
	var snap appdirectory.DirectoryManifest
	appCall(t, s, admin.app.AppCredential, "POST", "/directory/snapshots", appdirectory.DirectoryEpoch{Epoch: start.Epoch}, &snap, 200)
	if snap.Pages < 3 || snap.Watermark != 0 || snap.Epoch == start.Epoch {
		t.Fatal("snapshot should have an independent epoch and at least three pages")
	}
	otherMirror := f.register(t, "p06-other-mirror")
	p06Configure(t, f, f.admin, otherMirror.ID, "1", "administrative", "mirror", "maintenance", false, []uuid.UUID{peer.owner.Base}, 200)
	reissued := f.lifecycle(t, otherMirror.ID, "", "reissue_application", "2", nil, 200)
	appCall(t, s, otherMirror.AppCredential, "GET", "/directory/status", nil, nil, 401)
	appCall(t, s, reissued.AppCredential, "POST", "/directory/snapshots/ack", snap.DirectoryEpoch, nil, 409)
	badPage := uint32(1)
	appCall(t, s, admin.app.AppCredential, "POST", "/directory/snapshots/page", appdirectory.DirectoryPageRequest{DirectoryEpoch: snap.DirectoryEpoch, Page: &badPage}, nil, 409)
	appCall(t, s, admin.app.AppCredential, "POST", "/directory/snapshots/ack", snap.DirectoryEpoch, nil, 409)
	appCall(t, s, prod.app.AppCredential, "POST", "/directory/snapshots/page", appdirectory.DirectoryPageRequest{DirectoryEpoch: snap.DirectoryEpoch, Page: &badPage}, nil, 403)

	rename := func(name, version, key string, status int) {
		t.Helper()
		requestJSON(t, f.admin, s.origin, "POST", "/v1/management/organizations/"+a.String(), key, map[string]any{
			"name": name, "expected_version": version, "reason": "P06 directory rename",
		}, nil, status)
	}
	rename("P06 Renamed Source", "1", "", 200)
	// Read every original page after the live rename. They still share its original waterline.
	var sawSource bool
	for i := uint32(0); i < snap.Pages; i++ {
		var page appdirectory.DirectoryPage
		appCall(t, s, admin.app.AppCredential, "POST", "/directory/snapshots/page", appdirectory.DirectoryPageRequest{DirectoryEpoch: snap.DirectoryEpoch, Page: &i}, &page, 200)
		for _, item := range page.Items {
			if item.Organization != nil && item.Organization.ID == a {
				sawSource = true
				if item.Organization.Name != "P06 Source" {
					t.Fatal("source write changed an in-flight snapshot")
				}
			}
		}
	}
	if !sawSource {
		t.Fatal("snapshot did not include the selected source")
	}
	dropPage.Store(2)
	if err := admin.node.SyncDirectory(t.Context()); err == nil || dropPage.Load() != 0 ||
		count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_org") != 0 {
		t.Fatalf("interrupted snapshot left a partial active installation: %v", err)
	}
	dropAck.Store(true)
	if err := admin.node.SyncDirectory(t.Context()); err == nil || dropAck.Load() {
		t.Fatalf("directory ACK fault did not reach the consumer: %v", err)
	}
	if admin.status(t, s).Acked != 0 || count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_inbox") != 1 {
		t.Fatal("directory progress was acknowledged before durable business apply")
	}
	replicaCfg := admin.cfg
	replicaCfg.Instance = "p06-attendance-reconnected"
	replica, err := directorypilot.New(t.Context(), admin.db, nil, replicaCfg)
	if err != nil {
		t.Fatal(err)
	}
	replicaHTTP := httptest.NewServer(replica.Handler())
	t.Cleanup(replicaHTTP.Close)
	if err := replica.SyncDirectory(t.Context()); err != nil {
		t.Fatal(err)
	}
	if admin.status(t, s).Acked != 1 || count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_inbox") != 1 ||
		count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_org WHERE id=? AND name='P06 Renamed Source'", a.String()) != 1 {
		t.Fatal("durably applied event was not replayed and confirmed exactly once")
	}
	t.Logf("A06/A09 mirror granted two roots, snapshot epoch=%s pages=%d, replay left one durable event at ack=1", snap.Epoch, snap.Pages)

	adminOps, prodOps := admin.maintainer(t), prod.maintainer(t)
	var mirror struct {
		People        []struct{ ID, Sub, State string }
		Relationships int `json:"relation_count"`
	}
	requestJSON(t, adminOps, admin.origin, "GET", "/ops/projection", "", nil, &mirror, 200)
	var preconfigured string
	var pendingSeen, crossSeen bool
	for _, item := range mirror.People {
		switch item.Sub {
		case staff.id.String():
			preconfigured = item.ID
		case pending.ID.String():
			pendingSeen = item.State == "pending"
		case peer.owner.ID.String():
			crossSeen = true
		}
	}
	if preconfigured == "" || !pendingSeen || !crossSeen || mirror.Relationships < 6 {
		t.Fatal("mirror omitted pre-login, multi-relation, pending or cross-base facts")
	}
	_ = setManagedPassword(t, f, newBrowser(t), pending.ID, "activate")
	if err := replica.SyncDirectory(t.Context()); err != nil {
		t.Fatal(err)
	}
	if count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_person WHERE subject=? AND state='active'", pending.ID.String()) != 1 {
		t.Fatal("pending account activation was not delivered")
	}
	if count(t, s.db, "SELECT COUNT(*) FROM admission WHERE registration_id=? AND account_id=?", admin.app.ID[:], staff.id[:]) != 0 {
		t.Fatal("preprovisioned personnel already had an admission")
	}
	attendee := p06PilotLogin(t, s, admin, "worker-p06", staff.Password)
	var actual struct{ ID string }
	requestJSON(t, attendee, admin.origin, "GET", "/protected", "", nil, &actual, 200)
	if actual.ID != preconfigured {
		t.Fatal("administrative login failed to reuse the preprovisioned row")
	}
	requestJSON(t, attendee, admin.origin, "POST", "/activities", "", map[string]any{"organization_id": a, "detail": "P06 historical attendance"}, nil, 201)
	p06PilotQuickLogin(t, s, admin, staff.browser, preconfigured)
	for _, path := range []string{"/personnel", "/personnel/import", "/relations", "/organizations"} {
		requestJSON(t, adminOps, admin.origin, "POST", path, "", map[string]any{}, nil, 403)
	}
	requestJSON(t, adminOps, admin.origin, "POST", "/activities", "", map[string]any{"organization_id": a, "detail": "Maintenance cannot record attendance"}, nil, 403)

	who := appdirectory.Identity{Issuer: s.origin, Subject: staff.id.String()}
	var status appdirectory.PersonStatus
	appCall(t, s, prod.app.AppCredential, "POST", "/directory/lookup", who, &status, 200)
	if status.Identity != who || status.State != "active" {
		t.Fatal("exact production lookup differs from the authoritative subject")
	}
	appCall(t, s, prod.app.AppCredential, "POST", "/directory/lookup", appdirectory.Identity{Issuer: s.origin, Subject: peer.owner.ID.String()}, nil, 404)
	appCall(t, s, prod.app.AppCredential, "POST", "/directory/lookup", appdirectory.Identity{Issuer: "https://different.example.test", Subject: who.Subject}, nil, 404)
	var site, mapped, local struct{ ID string }
	requestJSON(t, prodOps, prod.origin, "POST", "/organizations", "", map[string]any{"name": "P06 Site"}, &site, 201)
	requestJSON(t, prodOps, prod.origin, "POST", "/personnel", "", map[string]any{"display_name": "P06 Shared Display", "identity": who}, &mapped, 201)
	localPassword := testSecret(18)
	requestJSON(t, prodOps, prod.origin, "POST", "/personnel", "", map[string]any{
		"display_name": "P06 Shared Display", "login": "local-p06", "password": localPassword,
	}, &local, 201)
	for _, id := range []string{mapped.ID, local.ID} {
		requestJSON(t, prodOps, prod.origin, "POST", "/relations", "", map[string]any{
			"organization_id": site.ID, "person_id": id, "position": "Operator",
		}, nil, 201)
	}
	prodUser := p06PilotLogin(t, s, prod, "worker-p06", staff.Password)
	localUser := newBrowser(t)
	requestJSON(t, localUser, prod.origin, "POST", "/local/login", "", map[string]string{"login": "local-p06", "password": localPassword}, &actual, 200)
	if actual.ID != local.ID {
		t.Fatal("local login selected the wrong person")
	}
	for _, browser := range []*http.Client{prodUser, localUser} {
		requestJSON(t, browser, prod.origin, "POST", "/activities", "", map[string]any{"organization_id": site.ID, "detail": "P06 site activity"}, nil, 201)
	}
	requestJSON(t, prodUser, prod.origin, "GET", "/protected", "", nil, &actual, 200)
	if actual.ID != mapped.ID || count(t, prod.db, "SELECT COUNT(DISTINCT person_id) FROM pilot_activity") != 2 {
		t.Fatal("same display names merged distinct production records")
	}
	requestJSON(t, prodUser, prod.origin, "POST", "/session/renew", "", nil, nil, 200)
	p06PilotQuickLogin(t, s, prod, staff.browser, mapped.ID)
	requestJSON(t, prodOps, prod.origin, "POST", "/personnel/"+local.ID+"/map", "", map[string]any{"identity": who}, nil, 400)
	requestJSON(t, prodOps, prod.origin, "POST", "/personnel/"+local.ID+"/map", "", map[string]any{"identity": who, "confirm": true}, nil, 409)
	var candidate struct{ ID string }
	requestJSON(t, prodOps, prod.origin, "POST", "/personnel", "", map[string]any{
		"display_name": "P06 preassignment", "login": "to-map-p06", "password": localPassword,
	}, &candidate, 201)
	candidateSession := newBrowser(t)
	requestJSON(t, candidateSession, prod.origin, "POST", "/local/login", "", map[string]string{"login": "to-map-p06", "password": localPassword}, nil, 200)
	requestJSON(t, prodOps, prod.origin, "POST", "/personnel/"+candidate.ID+"/map", "", map[string]any{
		"identity": appdirectory.Identity{Issuer: s.origin, Subject: f.owner.ID.String()}, "confirm": true,
	}, nil, 200)
	requestJSON(t, candidateSession, prod.origin, "GET", "/protected", "", nil, nil, 401)
	requestJSON(t, candidateSession, prod.origin, "POST", "/local/login", "", map[string]string{"login": "to-map-p06", "password": localPassword}, nil, 401)
	if count(t, prod.db, "SELECT COUNT(*) FROM pilot_audit WHERE actor_id IS NOT NULL AND action='person_mapped' AND person_id=?", candidate.ID) != 1 {
		t.Fatal("an explicit local mapping did not persist its audit")
	}
	t.Logf("A07/A08 OIDC and Admit reused preprovisioned rows in two databases; same-name production staff have two durable activity owners")

	var transfer operation.Result
	requestJSON(t, staff.browser, s.origin, "POST", "/v1/management/membership-requests", "", map[string]any{
		"kind": "transfer", "target_org_id": b, "old_membership_id": from, "reason": "P06 atomic transfer",
	}, &transfer, 200)
	decision := func(org uuid.UUID, side, version string) operation.Result {
		t.Helper()
		var result operation.Result
		requestJSON(t, f.user, s.origin, "POST", "/v1/management/requests/"+transfer.ID.String()+"/decisions", "", map[string]any{
			"acting_org_id": org, "side": side, "decision": "approve", "expected_version": version, "reason": "P06 both transfer sides",
		}, &result, 200)
		return result
	}
	first := decision(a, "source", "1")
	if first.State != "pending" || count(t, s.db, "SELECT COUNT(*) FROM directory_outbox WHERE operation_id=?", first.Operation[:]) != 0 {
		t.Fatal("the first transfer side changed a live directory relationship")
	}
	finished := decision(b, "target", "2")
	if finished.State != "approved" || count(t, s.db, "SELECT COUNT(*) FROM directory_outbox WHERE operation_id=?", finished.Operation[:]) != 1 {
		t.Fatal("final transfer did not publish exactly one atomic group")
	}
	if err := replica.SyncDirectory(t.Context()); err != nil {
		t.Fatal(err)
	}
	if count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_relation WHERE subject=? AND kind='membership' AND organization_id=?", staff.id.String(), a.String()) != 0 ||
		count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_relation WHERE subject=? AND kind='membership' AND organization_id=?", staff.id.String(), b.String()) != 1 {
		t.Fatal("directory projection did not atomically replace both sides")
	}
	appCall(t, s, prod.app.AppCredential, "POST", "/directory/lookup", who, nil, 404)
	requestJSON(t, f.admin, s.origin, "POST", "/v1/management/organizations/"+archive.String(), "", map[string]any{
		"archive": true, "expected_version": "1", "reason": "P06 archive removes the duty relationship",
	}, nil, 200)
	if err := admin.node.SyncDirectory(t.Context()); err != nil {
		t.Fatal(err)
	}
	if count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_org WHERE id=? AND state='archived'", archive.String()) != 1 ||
		count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_relation WHERE organization_id=?", archive.String()) != 0 {
		t.Fatal("archival left active directory relationships")
	}

	sqlExec(t, s.db, "CREATE TRIGGER p06_outbox_failure BEFORE INSERT ON directory_outbox FOR EACH ROW SET NEW.payload=NULL")
	key := uuid.NewString()
	rename("P06 Recovery Name", "2", key, 503)
	if count(t, s.db, "SELECT COUNT(*) FROM organization WHERE id=? AND name='P06 Renamed Source'", a[:]) != 1 {
		t.Fatal("a failed outbox transaction changed the organization")
	}
	sqlExec(t, s.db, "DROP TRIGGER p06_outbox_failure")
	rename("P06 Recovery Name", "2", key, 200)
	sqlExec(t, s.db, "UPDATE directory_outbox SET committed_at=TIMESTAMPADD(DAY,-8,UTC_TIMESTAMP(6))")
	if err := directory.Prune(t.Context(), s.db); err != nil {
		t.Fatal(err)
	}
	if err := replica.SyncDirectory(t.Context()); err != nil {
		t.Fatal(err)
	}
	recovered := admin.status(t, s)
	if !recovered.Ready || recovered.Epoch == snap.Epoch || count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_org WHERE id=? AND name='P06 Recovery Name'", a.String()) != 1 {
		t.Fatal("over-window replay did not rebuild from authoritative state")
	}

	waterline := admin.status(t, s)
	p06Configure(t, f, f.admin, admin.app.ID, "2", "administrative", "mirror", "maintenance", false, []uuid.UUID{a}, 200)
	appCall(t, s, admin.app.AppCredential, "POST", "/directory/events/pull", appdirectory.DirectoryEpoch{Epoch: waterline.Epoch}, nil, 409)
	appCall(t, s, admin.app.AppCredential, "POST", "/directory/snapshots/ack", appdirectory.DirectoryEpoch{Epoch: waterline.Epoch}, nil, 409)
	requestJSON(t, adminOps, admin.origin, "GET", "/ops/projection", "", nil, nil, 409)
	if err := admin.node.SyncDirectory(t.Context()); err != nil {
		t.Fatal(err)
	}
	if count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_org WHERE parent_id IS NULL AND id=?", a.String()) != 1 ||
		count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_person WHERE subject IN (?,?)", staff.id.String(), peer.owner.ID.String()) != 0 ||
		count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_relation WHERE kind='duty'") != 0 {
		t.Fatal("narrowing left data from the old authorization")
	}
	requestJSON(t, f.admin, s.origin, "POST", "/v1/management/memberships", "", map[string]any{
		"acting_org_id": a, "account_id": f.owner.ID, "membership_id": ownerMembership, "reason": "Last visible membership removed",
	}, nil, 200)
	if err := replica.SyncDirectory(t.Context()); err != nil {
		t.Fatal(err)
	}
	if count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_person WHERE subject=?", f.owner.ID.String()) != 0 {
		t.Fatal("incremental removal did not remove a person who left the authorization")
	}
	p06Configure(t, f, f.admin, admin.app.ID, "3", "administrative", "none", "maintenance", false, nil, 200)
	if err := replica.SyncDirectory(t.Context()); err != nil {
		t.Fatal(err)
	}
	if count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_org") != 0 || count(t, admin.db, "SELECT COUNT(*) FROM pilot_activity WHERE person_id=?", preconfigured) != 1 {
		t.Fatal("revoking the directory did not clear the current projection or keep business history")
	}

	// Leave the directory stream behind while the safety consumers reconnect.
	p06Configure(t, f, f.admin, admin.app.ID, "4", "administrative", "mirror", "maintenance", true, []uuid.UUID{b}, 200)
	if err := replica.SyncDirectory(t.Context()); err != nil {
		t.Fatal(err)
	}
	requestJSON(t, f.admin, s.origin, "POST", "/v1/management/organizations/"+b.String(), "", map[string]any{
		"name": "P06 queued directory update", "expected_version": "1", "reason": "Hold a directory backlog through reconnect",
	}, nil, 200)
	requestJSON(t, attendee, replicaHTTP.URL, "GET", "/protected", "", nil, nil, 200)
	version := p06Me(t, s, staff.browser).Version
	revokeStart := time.Now()
	requestJSON(t, f.admin, s.origin, "POST", "/v1/management/accounts/"+staff.id.String()+"/status", "", map[string]any{
		"state": "active", "frozen": true, "immediate": true, "expected_version": fmt.Sprint(version), "reason": "Revoke mapped pilot sessions",
	}, nil, 200)
	worker := delivery.Worker{DB: s.db}
	drainP06(t, worker)
	synced := make(chan error, 3)
	for _, node := range []*directorypilot.Service{admin.node, replica, prod.node} {
		go func() { synced <- node.SyncSafety(t.Context()) }()
	}
	for range 3 {
		if err := <-synced; err != nil {
			t.Fatal(err)
		}
	}
	for _, origin := range []string{admin.origin, replicaHTTP.URL} {
		requestJSON(t, attendee, origin, "GET", "/protected", "", nil, nil, 403)
	}
	requestJSON(t, prodUser, prod.origin, "GET", "/protected", "", nil, nil, 403)
	requestJSON(t, prodUser, prod.origin, "POST", "/session/renew", "", nil, nil, 403)
	requestJSON(t, localUser, prod.origin, "GET", "/activities", "", nil, nil, 200)
	requestJSON(t, newBrowser(t), prod.origin, "POST", "/local/login", "", map[string]string{"login": "worker-p06", "password": staff.Password}, nil, 401)
	revokeElapsed := time.Since(revokeStart)
	if revokeElapsed > 5*time.Second {
		t.Fatalf("loopback revocation exceeded five seconds: %s", revokeElapsed)
	}
	requestJSON(t, f.admin, s.origin, "GET", "/v1/management/registrations/"+admin.app.ID.String()+"/directory", "", nil, &configured, 200)
	if !configured.Ready || configured.Pending < 2 || configured.Acked != 0 || configured.Snapshot == nil {
		t.Fatal("verification did not retain an independent active directory backlog")
	}
	if err := replica.SyncDirectory(t.Context()); err != nil {
		t.Fatal(err)
	}
	if count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_person WHERE subject=? AND frozen", staff.id.String()) != 1 {
		t.Fatal("the frozen person was not retained with the current state")
	}
	requestJSON(t, f.admin, s.origin, "POST", "/v1/management/accounts/"+staff.id.String()+"/status", "", map[string]any{
		"state": "disabled", "frozen": false, "expected_version": fmt.Sprint(count(t, s.db, "SELECT version FROM account WHERE id=?", staff.id[:])),
		"reason": "Disabled accounts remain in the administrative projection",
	}, nil, 200)
	if err := replica.SyncDirectory(t.Context()); err != nil {
		t.Fatal(err)
	}
	if count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_person WHERE subject=? AND state='disabled' AND NOT frozen", staff.id.String()) != 1 {
		t.Fatal("the disabled person was not retained with the current state")
	}
	requestJSON(t, prodOps, prod.origin, "POST", "/personnel/"+local.ID+"/disable", "", nil, nil, 200)
	requestJSON(t, localUser, prod.origin, "GET", "/activities", "", nil, nil, 401)
	if count(t, prod.db, "SELECT COUNT(*) FROM pilot_audit WHERE actor_id IS NOT NULL AND action='person_disabled' AND person_id=?", local.ID) != 1 {
		t.Fatal("local deactivation did not persist its audit")
	}
	independent, err := appinbox.New(pilotDatabase(t), nil, s.origin, withoutDirectory.ID.String(), withoutDirectory.AppCredential)
	if err != nil {
		t.Fatal(err)
	}
	if err := independent.Sync(t.Context(), "p06-without-directory-reconnected"); err != nil {
		t.Fatal(err)
	}
	if ok, err := independent.Allows(t.Context(), onlineAdmission); err != nil || !ok {
		t.Fatalf("admission without directory permission failed after directory activity: %v", err)
	}
	t.Logf("A09/A10 rebuild epoch=%s, history retained; two mirror instances and production blocked in %s with %d source groups awaiting directory sync",
		recovered.Epoch, revokeElapsed, configured.Pending)
}

func drainP06(t *testing.T, worker delivery.Worker) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if err := worker.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
		if count(t, worker.DB, "SELECT COUNT(*) FROM outbox_event WHERE materialized_at IS NULL") == 0 {
			return
		}
	}
	t.Fatal("v1 outbox did not catch up")
}

func TestP06DirectoryCapacity(t *testing.T) {
	f := newM3Fixture(t)
	const people = 6200
	root := p06Organization(t, f, f.owner.Base, f.owner.ID, "department", "P06 capacity source")
	tx, err := f.s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	// Seed more than one directory budget of pages without hashing passwords.
	if _, err := tx.ExecContext(t.Context(), `CREATE TEMPORARY TABLE p06_people (id BINARY(16) PRIMARY KEY, slot INT NOT NULL) AS
		WITH RECURSIVE digits(n) AS (SELECT 0 UNION ALL SELECT n+1 FROM digits WHERE n<19)
		SELECT UUID_TO_BIN(UUID()) AS id,a.n*400+b.n*20+c.n AS slot
		FROM digits a CROSS JOIN digits b CROSS JOIN digits c WHERE a.n*400+b.n*20+c.n<?`, people); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []struct {
		query string
		arg   any
	}{
		{`INSERT INTO account(id,home_base_id,login_name,display_name,state,created_at)
			SELECT id,?,CONCAT('capacity-person-',slot),CONCAT('Capacity Person ',slot),'active',UTC_TIMESTAMP(6) FROM p06_people`, f.owner.Base[:]},
		{`INSERT INTO engine_subject(account_id,issuer,subject) SELECT id,?,BIN_TO_UUID(id) FROM p06_people`, f.s.origin},
		{`INSERT INTO membership(id,account_id,org_id,started_at)
			SELECT UUID_TO_BIN(UUID()),id,?,UTC_TIMESTAMP(6) FROM p06_people`, f.owner.Base[:]},
	} {
		if _, err := tx.ExecContext(t.Context(), stmt.query, stmt.arg); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.ExecContext(t.Context(), "DROP TEMPORARY TABLE p06_people"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	const limitAt, disconnectAt = 12, 24
	var registration uuid.UUID
	var firstPage int
	var limitReset time.Time
	disconnect := true
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/v2/application/directory/snapshots/page" {
			return http.DefaultTransport.RoundTrip(req)
		}
		body, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		defer body.Close()
		var in appdirectory.DirectoryPageRequest
		if err := json.NewDecoder(body).Decode(&in); err != nil {
			return nil, err
		}
		number := int(*in.Page)
		if firstPage < 0 {
			firstPage = number
		}
		if number == limitAt && limitReset.IsZero() {
			// Simulate the registration having used the rest of its shared
			// request budget. The actual gateway must return the 429.
			window := time.Now().UTC().Truncate(10 * time.Second)
			if time.Until(window.Add(10*time.Second)) < time.Second {
				window = window.Add(10 * time.Second)
			}
			limitReset = window.Add(10 * time.Second)
			bucket := f.s.keys.Make("directory-http", registration.String())
			if _, err := f.s.db.ExecContext(req.Context(), `UPDATE rate_limit_bucket SET attempts=120,window_start=?,expires_at=?
				WHERE purpose='directory-http' AND bucket_digest=?`, window, limitReset, bucket.Digest[:]); err != nil {
				return nil, err
			}
		}
		if number == disconnectAt && disconnect {
			disconnect = false
			return nil, errors.New("P06 snapshot connection interrupted")
		}
		return http.DefaultTransport.RoundTrip(req)
	})
	httpClient := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	admin := p06Pilot(t, f, "p06-capacity", "administrative", "mirror", "maintenance", nil, false, httpClient)
	registration = admin.app.ID
	status := admin.status(t, f.s)
	start := time.Now()
	var manifest appdirectory.DirectoryManifest
	appCall(t, f.s, admin.app.AppCredential, "POST", "/directory/snapshots", appdirectory.DirectoryEpoch{Epoch: status.Epoch}, &manifest, 200)
	builtIn := time.Since(start)
	if manifest.Pages != 125 {
		t.Fatalf("expected 125 snapshot pages, got %d", manifest.Pages)
	}
	firstPage = -1
	assertP06DirectoryError(t, admin.node.SyncDirectory(t.Context()), 429, "RATE_LIMITED")
	staged := func() int {
		return count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_snapshot_stage WHERE epoch=?", manifest.Epoch.String())
	}
	assertIncomplete := func(next int) {
		t.Helper()
		if staged() != next || count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_org") != 0 ||
			count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_state WHERE installed OR active") != 0 {
			t.Fatalf("expected %d staged pages and no installed projection", next)
		}
	}
	assertIncomplete(limitAt)
	for version, name := range []string{"P06 capacity interim name", "P06 capacity final name"} {
		requestJSON(t, f.admin, f.s.origin, "POST", "/v1/management/organizations/"+root.String(), "", map[string]any{
			"name": name, "expected_version": fmt.Sprint(version + 1), "reason": "Record an increment while the snapshot is staged",
		}, nil, 200)
	}
	waitForDirectoryWindow(t, limitReset)
	firstPage = -1
	if err := admin.node.SyncDirectory(t.Context()); err == nil || disconnect || firstPage != limitAt {
		t.Fatalf("rate-limited installation did not resume at page %d before the disconnect: %v (started at %d)", limitAt, err, firstPage)
	}
	assertIncomplete(disconnectAt)

	restartedCfg := admin.cfg
	restartedCfg.Instance = "p06-capacity-restarted"
	restarted, err := directorypilot.New(t.Context(), admin.db, httpClient, restartedCfg)
	if err != nil {
		t.Fatal(err)
	}
	installedAt := time.Now()
	for range 4 {
		next := staged()
		firstPage = -1
		err = restarted.SyncDirectory(t.Context())
		if firstPage >= 0 && firstPage != next {
			t.Fatalf("restarted consumer requested page %d, expected durable page %d", firstPage, next)
		}
		if err == nil {
			break
		}
		assertP06DirectoryError(t, err, 429, "RATE_LIMITED")
		waitForDirectoryWindow(t, time.Now().UTC().Truncate(10*time.Second).Add(10*time.Second))
	}
	if err != nil {
		t.Fatal(err)
	}
	final := admin.status(t, f.s)
	if !final.Ready || final.Epoch != manifest.Epoch || final.Acked != 2 ||
		count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_snapshot_stage") != 0 ||
		count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_state WHERE active AND fresh_at IS NOT NULL AND seq=2") != 1 ||
		count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_person") != people+1 ||
		count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_relation") != people+1 ||
		count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_inbox WHERE seq IN (1,2)") != 2 ||
		count(t, admin.db, "SELECT COUNT(*) FROM open_auth_directory_org WHERE id=? AND name='P06 capacity final name'", root.String()) != 1 {
		t.Fatal("resumed snapshot did not install a complete projection and acknowledge both ordered deltas")
	}
	t.Logf("R04 capacity: %d people and %d relations, %d pages created in %s; 429 at page %d, disconnected at %d, then restarted and installed in %s with delta ACK 2",
		people+1, people+1, manifest.Pages, builtIn, limitAt, disconnectAt, time.Since(installedAt))
}

func waitForDirectoryWindow(t *testing.T, reset time.Time) {
	t.Helper()
	timer := time.NewTimer(time.Until(reset) + 50*time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-t.Context().Done():
		t.Fatal(context.Cause(t.Context()))
	}
}
