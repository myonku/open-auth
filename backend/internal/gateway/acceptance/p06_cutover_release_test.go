package acceptance_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"open-auth/appinbox"
	"open-auth/internal/authenticator/access"
	"open-auth/internal/authenticator/application"
	"open-auth/internal/authenticator/delivery"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/directorypilot"
)

const p06ReleaseAdmin = "p06-release-admin"

type p06CutoverRecord struct {
	ID                uuid.UUID  `json:"registration_id"`
	State             string     `json:"state"`
	Preset            string     `json:"preset"`
	RecordedInstances uint64     `json:"recorded_instances"`
	LastHeartbeat     *time.Time `json:"last_heartbeat"`
	BlocksCutover     bool       `json:"blocks_cutover"`
}

func p06Release(t *testing.T, key string) string {
	t.Helper()
	release := os.Getenv(key)
	if release == "" {
		t.Skipf("set %s to the paired release directory", key)
	}
	return release
}

func p06Preflight(t *testing.T, release string, db *sql.DB, blocked int) map[uuid.UUID]p06CutoverRecord {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), p06Binary(release, "open-auth"), "check-application-cutover", "-config", p06ConfigPath(t))
	cmd.Env = append(os.Environ(), "OPEN_AUTH_MYSQL_DSN="+p06DSN(t, db))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if blocked == 0 && err != nil {
		t.Fatalf("preflight refused a classified database: %v %s", err, stderr.String())
	}
	if blocked != 0 {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(stderr.String(), fmt.Sprintf("blocked by %d unclassified registrations", blocked)) {
			t.Fatalf("preflight did not refuse the unclassified database: %v %s", err, stderr.String())
		}
	}
	var rows []p06CutoverRecord
	if err := json.Unmarshal(out, &rows); err != nil {
		t.Fatal("preflight did not return an inventory", err)
	}
	byID := make(map[uuid.UUID]p06CutoverRecord, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
		if row.BlocksCutover {
			blocked--
		}
	}
	if blocked != 0 || len(byID) != len(rows) {
		t.Fatal("preflight inventory did not match the process result")
	}
	return byID
}

func p06ReleaseFixture(t *testing.T, db *sql.DB) m3Fixture {
	t.Helper()
	s := startTestServer(t, "p06-release", db)
	s.settings.OIDC.PlatformClientID, s.settings.OIDC.PlatformAudience = "open-auth-platform", "open-auth-platform-api"
	s.rebuild(t)
	password := testSecret(24)
	if err := s.platform.Sessions.Initialize(t.Context(), 1, p06ReleaseAdmin, "", password); err != nil {
		t.Fatal(err)
	}
	admin := newBrowser(t)
	loginBrowser(t, admin, s.origin, p06ReleaseAdmin, password, nil)
	return createTestBase(t, s, admin, password, "P06 release base")
}

func p06SwitchGateway(t *testing.T, s *testServer, upstream string) func() {
	t.Helper()
	target, err := url.Parse(upstream)
	if err != nil {
		t.Fatal(err)
	}
	// Use the original issuer for browsers and the separately running pilot.
	var handler http.Handler = httputil.NewSingleHostReverseProxy(target)
	previous := s.routes.Swap(&handler)
	restore := func() { s.routes.Store(previous) }
	t.Cleanup(restore)
	return restore
}

func TestP06CutoverPreflight(t *testing.T) {
	candidate := p06Release(t, "P06_V2_RELEASE")
	original := p06Release(t, "P06_BASELINE10_RELEASE")
	db := testDatabase(t)
	if rows := p06Preflight(t, candidate, db, 0); len(rows) != 0 {
		t.Fatal("empty baseline 10 unexpectedly contains application registrations")
	}
	f := p06ReleaseFixture(t, db)
	oldOrigin, stopOld := startP06Gateway(t, f.s, db, original, p06ReleaseAdmin, f.adminPassword)
	restoreRoutes := p06SwitchGateway(t, f.s, oldOrigin)
	legacyRegistration := func(key string) operation.Result {
		t.Helper()
		var result operation.Result
		requestJSON(t, f.admin, f.s.origin, "POST", "/v1/management/registrations", "", map[string]any{
			"base_id": f.owner.Base, "app_key": key, "name": key, "client_id": "m3-" + key, "audience": "api-" + key,
			"redirect_uri": f.s.origin + "/callback/" + key, "ttl_seconds": 86400, "reason": "Create v1 release fixture",
		}, &result, 200)
		return result
	}
	active, paused, closed := legacyRegistration("old-active"), legacyRegistration("old-paused"), legacyRegistration("old-closed")
	f.lifecycle(t, paused.ID, "", "pause", "1", nil, 200)
	f.lifecycle(t, closed.ID, "", "close", "1", nil, 200)
	var admitted access.Admission
	appCallAt(t, oldOrigin, "/v1/application", active.AppCredential, "POST", "/admissions",
		map[string]string{"access_token": f.applicationToken(t, active, "old-active")}, &admitted, 200)
	if count(t, db, "SELECT COUNT(*) FROM admission WHERE registration_id=? AND idem_key IS NULL AND NOT derived_reference", active.ID[:]) != 1 {
		t.Fatal("original gateway did not create the unkeyed admission fixture")
	}
	inbox, err := appinbox.New(pilotDatabase(t), p06OriginalInboxClient(), oldOrigin, active.ID.String(), active.AppCredential)
	if err != nil {
		t.Fatal(err)
	}
	if err := inbox.Sync(t.Context(), "pre-cutover-instance"); err != nil {
		t.Fatal(err)
	}
	publishBaselineEightEvent(t, db, active.ID, f.owner.ID)
	drainP06(t, delivery.Worker{DB: db})
	if err := inbox.Sync(t.Context(), "pre-cutover-instance"); err != nil {
		t.Fatal(err)
	}
	publishBaselineEightEvent(t, db, active.ID, f.owner.ID)
	var before application.ConnectionStatus
	appCallAt(t, oldOrigin, "/v1/application", active.AppCredential, "GET", "/status", nil, &before, 200)
	rows := p06Preflight(t, candidate, db, 2)
	if len(rows) != 3 || rows[active.ID].State != "active" || rows[active.ID].RecordedInstances != 1 || rows[active.ID].LastHeartbeat == nil ||
		rows[paused.ID].State != "paused" || rows[closed.ID].State != "closed" || rows[closed.ID].BlocksCutover {
		t.Fatalf("preflight did not distinguish the v1 registrations and their connection history: %+v", rows)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	cmd, _ := p06ServeCommand(t, ctx, f.s, db, candidate, p06ReleaseAdmin, f.adminPassword)
	output, err := cmd.CombinedOutput()
	cancel()
	if err == nil || !strings.Contains(string(output), "cutover blocked by 2 unclassified registrations") {
		t.Fatalf("candidate serve failed to enforce the same preflight: %v %s", err, output)
	}
	p06Configure(t, f, f.admin, active.ID, "1", "production", "none", "disabled", false, nil, 200)
	f.lifecycle(t, paused.ID, "", "close", "2", nil, 200)
	rows = p06Preflight(t, candidate, db, 0)
	if rows[active.ID].Preset != "production" || rows[paused.ID].Preset != "legacy" || rows[paused.ID].State != "closed" || rows[closed.ID].Preset != "legacy" ||
		count(t, db, "SELECT COUNT(*) FROM audit_entry WHERE registration_id=? AND action='registration_directory_configure'", active.ID[:]) != 1 ||
		count(t, db, "SELECT COUNT(*) FROM delivery_progress WHERE registration_id IN (?,?) AND instant_cutoff>0", paused.ID[:], closed.ID[:]) != 2 {
		t.Fatal("disposition did not preserve the retained registration and closed history")
	}
	stopOld()
	restoreRoutes()
	newOrigin, stopNew := startP06Gateway(t, f.s, db, candidate, p06ReleaseAdmin, f.adminPassword)
	defer stopNew()
	p06SwitchGateway(t, f.s, newOrigin)
	requestJSON(t, f.admin, f.s.origin, "GET", "/v2/public/integration", "", nil, nil, 200)
	requestJSON(t, f.admin, f.s.origin, "GET", "/v1/management/me", "", nil, nil, 200)
	assertStatus(t, resourceRequest(t, f.admin, f.s.origin, "GET", "/v1/public/integration", "", "", "", "", nil), 404)
	assertStatus(t, resourceRequest(t, f.admin, f.s.origin, "GET", "/v1/application/status", "", "", "", "", nil), 404)
	var after application.ConnectionStatus
	appCall(t, f.s, active.AppCredential, "GET", "/status", nil, &after, 200)
	if before.Epoch != after.Epoch || before.Acked != 1 || after.Acked != before.Acked || before.Committed != 2 || after.Committed != before.Committed ||
		count(t, db, "SELECT COUNT(*) FROM outbox_event WHERE registration_id=? AND seq=2", active.ID[:]) != 1 {
		t.Fatal("v2 cutover lost the original ACK or queued event")
	}
	var renewed access.Admission
	appCall(t, f.s, active.AppCredential, "POST", "/admissions/renew", map[string]string{"admission_ref": admitted.Reference}, &renewed, 200)
	if renewed.Subject != admitted.Subject || renewed.RegistrationID != active.ID.String() || renewed.StreamEpoch != before.Epoch.String() {
		t.Fatal("v2 renewal changed the stable subject or admission stream")
	}
	t.Log("A16 empty baseline accepted, original active/paused legacy registrations blocked, classified/closed dispositions accepted. The v2 gateway renewed the original unkeyed v1 admission at the same subject and stream")
}

func TestP06Baseline10Rollback(t *testing.T) {
	original := p06Release(t, "P06_BASELINE10_RELEASE")
	db := databaseAtBaseline(t, p06AliasMigration)
	// Match the init script's statement boundaries for the login triggers.
	applyMigration(t, db, p06AliasMigration)
	applyMigration(t, db, p06DirectoryMigration)
	f := p06ReleaseFixture(t, db)
	s := f.s
	pilot := p06Pilot(t, f, "p06-rollback", directorypilot.Production, "none", "disabled", nil, false, nil)
	retained, withdrawn := pilot.app, f.register(t, "withdraw-after-backup")
	user := p06PilotLogin(t, s, pilot, f.login, f.password)
	var originalAdmissionRef string
	if err := pilot.db.QueryRow("SELECT admission->>'$.admission_ref' FROM pilot_session WHERE admission IS NOT NULL").Scan(&originalAdmissionRef); err != nil {
		t.Fatal(err)
	}
	publishBaselineEightEvent(t, s.db, retained.ID, f.owner.ID)
	drainP06(t, delivery.Worker{DB: s.db})
	if err := pilot.node.SyncSafety(t.Context()); err != nil {
		t.Fatal(err)
	}
	publishBaselineEightEvent(t, s.db, retained.ID, f.owner.ID)
	var before application.ConnectionStatus
	appCall(t, s, retained.AppCredential, "GET", "/status", nil, &before, 200)
	if before.Acked != 1 || before.Committed != 2 {
		t.Fatal("rollback fixture lacks an acknowledged event and a queued event")
	}
	restore, restoredBusiness := databaseAtBaseline(t, "001_organization.sql"), databaseAtBaseline(t, "001_organization.sql")
	copyP06Database(t, s.db, restore)
	copyP06Database(t, pilot.db, restoredBusiness)

	// Record security writes made after the backup on the v2 deployment.
	f.freeze(t, true, 200)
	laterCredential := f.lifecycle(t, retained.ID, "", "reissue_application", "2", nil, 200)
	f.lifecycle(t, withdrawn.ID, "", "close", "1", nil, 200)
	appCall(t, s, retained.AppCredential, "GET", "/status", nil, nil, 401)
	appCall(t, s, laterCredential.AppCredential, "POST", "/admissions/renew", map[string]string{"admission_ref": originalAdmissionRef}, nil, 403)
	var latest application.ConnectionStatus
	appCall(t, s, laterCredential.AppCredential, "GET", "/status", nil, &latest, 200)

	oldOrigin, stopGateway := startP06Gateway(t, s, restore, original, p06ReleaseAdmin, f.adminPassword)
	defer stopGateway()
	p06SwitchGateway(t, s, oldOrigin)
	var restored application.ConnectionStatus
	appCallAt(t, oldOrigin, "/v1/application", retained.AppCredential, "GET", "/status", nil, &restored, 200)
	if restored.Epoch != before.Epoch || restored.Acked != before.Acked || restored.Committed != before.Committed ||
		count(t, restore, "SELECT COUNT(*) FROM app_subject WHERE registration_id=? AND account_id=? AND external_subject=?", retained.ID[:], f.owner.ID[:], f.owner.ID.String()) != 1 {
		t.Fatal("baseline 10 restore changed stable identity or security progress")
	}
	var index struct{ Version string }
	requestJSON(t, f.admin, s.origin, "GET", "/v1/public/integration", "", nil, &index, 200)
	if index.Version != "v1" {
		t.Fatal("the original gateway did not serve the original v1 contract")
	}
	oldPilot, stopPilot := startP06OriginalPilot(t, original, restoredBusiness, pilot.cfg)
	defer stopPilot()
	waitP06Ack(t, restore, retained.ID, 2)
	requestJSON(t, user, oldPilot, "GET", "/protected", "", nil, nil, 200)

	// The test ledger allocates the next generation externally, then replays
	// the recorded changes through the original gateway while ingress is isolated.
	sqlExec(t, restore, "UPDATE recovery_state SET generation=1,applied_at=UTC_TIMESTAMP(6) WHERE singleton=1")
	requestJSON(t, f.admin, s.origin, "GET", "/v1/management/me", "", nil, nil, 401)
	replay := f
	replay.s = &testServer{origin: s.origin, db: restore}
	replay.admin = newBrowser(t)
	loginBrowser(t, replay.admin, s.origin, p06ReleaseAdmin, f.adminPassword, nil)
	replay.freeze(t, true, 200)
	fresh := replay.lifecycle(t, retained.ID, "", "reissue_application", "2", nil, 200)
	replay.lifecycle(t, withdrawn.ID, "", "close", "1", nil, 200)
	appCallAt(t, oldOrigin, "/v1/application", retained.AppCredential, "GET", "/status", nil, nil, 401)
	appCallAt(t, oldOrigin, "/v1/application", laterCredential.AppCredential, "GET", "/status", nil, nil, 401)
	appCallAt(t, oldOrigin, "/v1/application", withdrawn.AppCredential, "GET", "/status", nil, nil, 401)
	appCallAt(t, oldOrigin, "/v1/application", fresh.AppCredential, "POST", "/admissions/renew", map[string]string{"admission_ref": originalAdmissionRef}, nil, 403)

	newConfig := pilot.cfg
	newConfig.Credential, newConfig.Instance = fresh.AppCredential, "recovered-original-pilot"
	recoveredPilot, stopRecoveredPilot := startP06OriginalPilot(t, original, restoredBusiness, newConfig)
	defer stopRecoveredPilot()
	waitP06Ack(t, restore, retained.ID, latest.Committed)
	requestJSON(t, user, recoveredPilot, "GET", "/protected", "", nil, nil, 403)
	appCallAt(t, oldOrigin, "/v1/application", fresh.AppCredential, "GET", "/status", nil, &restored, 200)
	if restored.Epoch != before.Epoch || restored.Version != latest.Version || restored.Acked != latest.Committed ||
		count(t, restore, "SELECT COUNT(*) FROM account WHERE id=? AND frozen", f.owner.ID[:]) != 1 ||
		count(t, restore, "SELECT COUNT(*) FROM delivery_progress WHERE registration_id=? AND instant_cutoff>0", withdrawn.ID[:]) != 1 {
		t.Fatal("restored deployment did not preserve the ledger's freeze, terminal cutoff and credential rotation")
	}
	t.Logf("A17 original baseline 10 gateway, dist and pilot recovered the stable subject and ACK 1 → 2 → %d. Ledger replay and generation reject pre-restore sessions and superseded credentials", restored.Acked)
}

func startP06OriginalPilot(t *testing.T, release string, db *sql.DB, cfg directorypilot.Config) (string, func()) {
	t.Helper()
	address := p06LoopbackAddress(t)
	origin := "http://" + address
	cmd := exec.CommandContext(t.Context(), p06Binary(release, "directory-pilot"), "-listen", address)
	cmd.Env = append(os.Environ(), "PILOT_MYSQL_DSN="+p06DSN(t, db), "PILOT_ORIGIN="+origin, "PILOT_ISSUER="+cfg.Issuer,
		"PILOT_PRESET="+cfg.Preset, "PILOT_INSTANCE="+cfg.Instance, "PILOT_REGISTRATION_ID="+cfg.Registration.String(),
		"PILOT_CLIENT_ID="+cfg.ClientID, "PILOT_CLIENT_SECRET="+cfg.ClientSecret, "PILOT_APPLICATION_CREDENTIAL="+cfg.Credential,
		"PILOT_MAINTAINER="+cfg.Maintainer, "PILOT_MAINTAINER_PASSWORD="+cfg.MaintainerPassword)
	done, output, stop := startP06Process(t, cmd)
	waitForP06Release(t, origin+"/protected", http.StatusUnauthorized, done, output)
	return origin, stop
}

func waitP06Ack(t *testing.T, db *sql.DB, registration uuid.UUID, want uint64) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		var ack uint64
		if err := db.QueryRowContext(ctx, "SELECT ack_seq FROM delivery_progress WHERE registration_id=?", registration[:]).Scan(&ack); err == nil && ack == want {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("restored pilot ACK = %d, want %d", ack, want)
		case <-ticker.C:
		}
	}
}
