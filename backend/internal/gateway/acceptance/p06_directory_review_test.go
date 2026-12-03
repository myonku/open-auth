package acceptance_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"open-auth/appdirectory"
	"open-auth/internal/authenticator"
	"open-auth/internal/directorypilot"
)

func TestP06DirectoryLivePreset(t *testing.T) {
	f := newM3Fixture(t)
	var check atomic.Int32
	atCommit := make(chan struct{})
	release := make(chan struct{})
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/v2/application/directory/status" && check.Load() > 0 && check.Add(-1) == 0 {
			close(atCommit)
			select {
			case <-release:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
		}
		return http.DefaultTransport.RoundTrip(req)
	})
	prod := p06Pilot(t, f, "p06-live-preset", directorypilot.Production, "lookup", "unmapped", nil, false,
		&http.Client{Transport: transport, Timeout: 5 * time.Second})
	ops := prod.maintainer(t)
	var site, worker struct{ ID string }
	requestJSON(t, ops, prod.origin, "POST", "/organizations", "", map[string]string{"name": "P06 working site"}, &site, 201)
	requestJSON(t, ops, prod.origin, "POST", "/personnel", "", map[string]string{"display_name": "P06 current worker"}, &worker, 201)

	// Let a valid batch reach its final policy check, then change the preset
	// while the original process and its business transaction remain open.
	check.Store(2)
	result := make(chan error, 1)
	go func() {
		body := strings.NewReader(`{"people":[{"display_name":"P06 inflight one"},{"display_name":"P06 inflight two"}]}`)
		req, err := http.NewRequestWithContext(t.Context(), "POST", prod.origin+"/personnel/import", body)
		if err != nil {
			result <- err
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", prod.origin)
		res, err := ops.Do(req)
		if err == nil {
			res.Body.Close()
			if res.StatusCode != 403 {
				err = fmt.Errorf("in-flight import returned HTTP %d", res.StatusCode)
			}
		}
		result <- err
	}()
	select {
	case <-atCommit:
	case err := <-result:
		t.Fatalf("import did not reach the final policy check: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the import policy check")
	}
	func() {
		defer close(release)
		p06Configure(t, f, f.admin, prod.app.ID, "2", "administrative", "mirror", "maintenance", false, nil, 200)
	}()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	for _, attempt := range []struct {
		path string
		body any
	}{
		{"/organizations", map[string]string{"name": "P06 forbidden site"}},
		{"/personnel", map[string]string{"display_name": "P06 forbidden worker"}},
		{"/personnel/import", map[string]any{"people": []map[string]string{{"display_name": "P06 forbidden batch"}}}},
		{"/relations", map[string]string{"organization_id": site.ID, "person_id": worker.ID, "position": "Operator"}},
		{"/personnel/" + worker.ID + "/map", map[string]any{"identity": appdirectory.Identity{Issuer: f.s.origin, Subject: f.owner.ID.String()}, "confirm": true}},
		{"/personnel/" + worker.ID + "/disable", nil},
	} {
		requestJSON(t, ops, prod.origin, "POST", attempt.path, "", attempt.body, nil, 403)
	}
	if err := prod.node.SyncDirectory(t.Context()); err != nil {
		t.Fatal(err)
	}
	if count(t, prod.db, "SELECT COUNT(*) FROM pilot_org") != 1 ||
		count(t, prod.db, "SELECT COUNT(*) FROM pilot_person WHERE kind<>'maintenance'") != 1 ||
		count(t, prod.db, "SELECT COUNT(*) FROM pilot_person WHERE id=? AND enabled AND kind='unmapped'", worker.ID) != 1 ||
		count(t, prod.db, "SELECT COUNT(*) FROM pilot_relation") != 0 ||
		count(t, f.s.db, "SELECT COUNT(*) FROM app_directory_snapshot WHERE registration_id=?", prod.app.ID[:]) != 0 {
		t.Fatal("the running production pilot changed its personnel system or consumed the new mirror")
	}
	t.Log("R01 live preset switch rejected six production write routes with 403 and rolled back a two-person import at commit")
}

func TestP06DirectoryCredentialRotation(t *testing.T) {
	f := newM3Fixture(t)
	root := p06Organization(t, f, f.owner.Base, f.owner.ID, "department", "P06 rotating directory")
	older := p06Pilot(t, f, "p06-rotating-directory", directorypilot.Administrative, "mirror", "maintenance", nil, false, nil)
	if err := older.node.SyncDirectory(t.Context()); err != nil {
		t.Fatal(err)
	}
	ops := older.maintainer(t)
	epoch := older.status(t, f.s).Epoch
	rotated := f.lifecycle(t, older.app.ID, "", "reissue_application", "2", nil, 200)
	cfg := older.cfg
	cfg.Instance, cfg.Credential = "p06-rotating-directory-current", rotated.AppCredential
	current, err := directorypilot.New(t.Context(), older.db, nil, cfg)
	if err != nil {
		t.Fatal(err)
	}
	currentHTTP := httptest.NewServer(current.Handler())
	t.Cleanup(currentHTTP.Close)
	if err := current.SyncSafety(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := current.SyncDirectory(t.Context()); err != nil {
		t.Fatal(err)
	}
	var fresh time.Time
	if err := older.db.QueryRow("SELECT fresh_at FROM open_auth_directory_state WHERE registration_id=?", older.app.ID.String()).Scan(&fresh); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		assertP06DirectoryError(t, older.node.SyncDirectory(t.Context()), 401, "APP_CREDENTIAL_INVALID")
	}
	requestJSON(t, ops, older.origin, "GET", "/ops/projection", "", nil, nil, 403)
	requestJSON(t, ops, currentHTTP.URL, "GET", "/ops/projection", "", nil, nil, 200)
	if count(t, older.db, "SELECT COUNT(*) FROM open_auth_directory_state WHERE active AND installed AND epoch=? AND fresh_at=?", epoch.String(), fresh) != 1 ||
		count(t, older.db, "SELECT COUNT(*) FROM open_auth_directory_org WHERE id=?", root.String()) != 1 {
		t.Fatal("credential rejection changed the active shared mirror or freshness")
	}
	requestJSON(t, f.admin, f.s.origin, "POST", "/v1/management/organizations/"+root.String(), "", map[string]string{
		"name": "P06 renamed after rotation", "expected_version": "1", "reason": "Verify the current credential keeps consuming",
	}, nil, 200)
	if err := current.SyncDirectory(t.Context()); err != nil {
		t.Fatal(err)
	}
	var status appdirectory.DirectoryStatus
	appCall(t, f.s, cfg.Credential, "GET", "/directory/status", nil, &status, 200)
	if status.Epoch != epoch || status.Acked != 1 ||
		count(t, older.db, "SELECT COUNT(*) FROM open_auth_directory_org WHERE id=? AND name='P06 renamed after rotation'", root.String()) != 1 {
		t.Fatal("the current credential did not advance the same shared mirror")
	}
	p06Configure(t, f, f.admin, older.app.ID, "3", "administrative", "none", "maintenance", false, nil, 200)
	if err := current.SyncDirectory(t.Context()); err != nil {
		t.Fatal(err)
	}
	if count(t, older.db, "SELECT COUNT(*) FROM open_auth_directory_state WHERE active OR installed") != 0 ||
		count(t, older.db, "SELECT COUNT(*) FROM open_auth_directory_org") != 0 ||
		count(t, older.db, "SELECT COUNT(*) FROM open_auth_directory_inbox") != 0 {
		t.Fatal("an authenticated revocation did not clear the directory")
	}
	t.Log("R02 the older credential stopped at 401, the current instance kept serving and acknowledged sequence 1 in the same epoch, and authorized revocation cleared the mirror")
}

func assertP06DirectoryError(t *testing.T, err error, status int, code string) {
	t.Helper()
	var response *appdirectory.HTTPError
	if !errors.As(err, &response) || response.Status != status || response.Code != code {
		t.Fatalf("expected directory HTTP %d %s, got %v", status, code, err)
	}
}

func TestP06DirectoryPauseResume(t *testing.T) {
	f := newM3Fixture(t)
	s := f.s
	app := f.register(t, "p06-pause-directory")
	p06Configure(t, f, f.admin, app.ID, "1", "administrative", "mirror", "maintenance", false, nil, 200)
	client, err := appdirectory.New(s.db, nil, s.origin, app.ID, app.AppCredential)
	if err != nil {
		t.Fatal(err)
	}
	initial, err := client.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var snap appdirectory.DirectoryManifest
	appCall(t, s, app.AppCredential, "POST", "/directory/snapshots", appdirectory.DirectoryEpoch{Epoch: initial.Epoch}, &snap, 200)
	block, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer block.Rollback()
	var page uint32
	if err := block.QueryRow("SELECT delivered_pages FROM app_directory_snapshot WHERE registration_id=? FOR UPDATE", app.ID[:]).Scan(&page); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	inFlight := make(chan error, 1)
	go func() {
		_, err := s.platform.Applications.DirectorySnapshotPage(ctx, app.AppCredential, appdirectory.DirectoryPageRequest{DirectoryEpoch: snap.DirectoryEpoch, Page: &page})
		inFlight <- err
	}()
	waitForDirectoryRowLock(t, s.db, app.ID)
	f.lifecycle(t, app.ID, "", "pause", "2", nil, 200)
	if err := block.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := <-inFlight; !errors.Is(err, authenticator.ErrForbidden) {
		t.Fatalf("page in flight during pause returned %v", err)
	}
	if count(t, s.db, "SELECT delivered_pages FROM app_directory_snapshot WHERE registration_id=?", app.ID[:]) != 0 {
		t.Fatal("the paused directory committed an in-flight page")
	}
	if paused, err := client.Status(t.Context()); err != nil || paused.State != "paused" || paused.Ready {
		t.Fatalf("the current credential could not read the paused registration: %+v, %v", paused, err)
	}
	_, err = client.Lookup(t.Context(), appdirectory.Identity{Issuer: s.origin, Subject: f.owner.ID.String()})
	assertP06DirectoryError(t, err, 403, "ACCESS_DENIED")

	read := make(chan error, 8)
	for range cap(read) {
		go func() {
			status, err := client.Status(t.Context())
			if err == nil && status.State != "paused" && status.State != "active" {
				err = fmt.Errorf("unexpected lifecycle status %q", status.State)
			}
			read <- err
		}()
	}
	f.lifecycle(t, app.ID, "", "resume", "3", nil, 200)
	for range cap(read) {
		if err := <-read; err != nil {
			t.Fatalf("a valid status read failed during resume: %v", err)
		}
	}
	if resumed, err := client.Status(t.Context()); err != nil || resumed.State != "active" || resumed.Epoch != snap.Epoch {
		t.Fatalf("resume did not restore access to the same snapshot: %+v, %v", resumed, err)
	}
	appCall(t, s, app.AppCredential, "POST", "/directory/snapshots/page", appdirectory.DirectoryPageRequest{DirectoryEpoch: snap.DirectoryEpoch, Page: &page}, nil, 200)
	sqlExec(t, s.db, "UPDATE app_registration SET credential_expires_at=TIMESTAMPADD(SECOND,-1,UTC_TIMESTAMP(6)) WHERE id=?", app.ID[:])
	_, err = client.Status(t.Context())
	assertP06DirectoryError(t, err, 401, "APP_CREDENTIAL_INVALID")
	rotated := f.lifecycle(t, app.ID, "", "reissue_application", "4", nil, 200)
	appCall(t, s, app.AppCredential, "GET", "/directory/status", nil, nil, 401)
	current, err := appdirectory.New(s.db, nil, s.origin, app.ID, rotated.AppCredential)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := current.Status(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.lifecycle(t, app.ID, "", "close", "5", nil, 200)
	_, err = current.Status(t.Context())
	assertP06DirectoryError(t, err, 401, "APP_CREDENTIAL_INVALID")
	t.Log("R03 pause rejected an in-flight page with ACCESS_DENIED and kept page progress at 0; resume accepted the same credential and snapshot; expiry, reissue and closure rejected credentials")
}

func waitForDirectoryRowLock(t *testing.T, db *sql.DB, registration uuid.UUID) {
	t.Helper()
	deadline, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	for deadline.Err() == nil {
		tx, err := db.BeginTx(deadline, nil)
		if err != nil {
			t.Fatal(err)
		}
		var version uint64
		err = tx.QueryRowContext(deadline, "SELECT scope_version FROM app_directory WHERE registration_id=? FOR UPDATE NOWAIT", registration[:]).Scan(&version)
		_ = tx.Rollback()
		var dbErr *mysql.MySQLError
		if errors.As(err, &dbErr) && dbErr.Number == 3572 {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("directory request did not acquire its row lock")
}
