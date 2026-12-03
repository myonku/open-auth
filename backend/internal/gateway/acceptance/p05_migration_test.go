package acceptance_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"open-auth/internal/authenticator/application"
	"open-auth/internal/authenticator/platform"
	"open-auth/internal/dbx"
)

func TestP05UpgradeBaseline6(t *testing.T) {
	const messages = "017_platform_messages.sql"
	db := databaseAtBaseline(t, messages)
	s := startTestServer(t, "upgrade-p05", db)
	password := testSecret(24)
	if err := s.platform.Sessions.Initialize(t.Context(), 1, "baseline-six-admin", "", password); err != nil {
		t.Fatal(err)
	}
	admin := newBrowser(t)
	loginBrowser(t, admin, s.origin, "baseline-six-admin", password, nil)
	before, err := s.platform.Sessions.Authenticate(t.Context(), browserCookie(admin, s.origin, "open_auth_management"), "", false)
	if err != nil {
		t.Fatal(err)
	}
	base, person, reg, stream, request := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	sqlExec(t, db, "INSERT INTO organization (id,kind,name,state) VALUES (?,'base','Existing Base','active')", base[:])
	sqlExec(t, db, `INSERT INTO account (id,kind,login_name,display_name,state,version,created_at)
		VALUES (?,'cross_base','baseline-six-cross','Existing Cross Base Account','pending',3,UTC_TIMESTAMP(6))`, person[:])
	sqlExec(t, db, `INSERT INTO app_registration (id,app_key,name,base_id,state,ttl_seconds,version)
		VALUES (?,'baseline-six-app','Existing Registration',?,'active',86400,9)`, reg[:], base[:])
	sqlExec(t, db, "INSERT INTO delivery_progress (registration_id,stream_epoch) VALUES (?,?)", reg[:], stream[:])
	tx, err := dbx.Begin(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := s.engine.ProvisionClient(t.Context(), tx, "baseline-six-client", "baseline-six-api", s.origin+"/callback/existing",
		testSecret(24), reg); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	sqlExec(t, db, `INSERT INTO approval_request (id,kind,declared_base_id,requested_display_name,target_org_id,state,created_at,expires_at)
		VALUES (?,'register',?,'Existing Applicant',?,'pending',UTC_TIMESTAMP(6),TIMESTAMPADD(DAY,7,UTC_TIMESTAMP(6)))`,
		request[:], base[:], base[:])
	sqlExec(t, db, "INSERT INTO approval_step (request_id,side,org_id) VALUES (?,'target',?)", request[:], base[:])

	if count(t, db, "SELECT baseline_version FROM schema_baseline WHERE singleton=1") != 6 {
		t.Fatal("migration fixture did not start at baseline 6")
	}
	for _, migration := range []string{messages, "018_application_launch.sql"} {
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
	if count(t, db, "SELECT baseline_version FROM schema_baseline WHERE singleton=1") != 8 ||
		count(t, db, "SELECT COUNT(*) FROM app_registration WHERE id=? AND version=9 AND launch_uri IS NULL", reg[:]) != 1 ||
		count(t, db, "SELECT COUNT(*) FROM account WHERE id=? AND kind='cross_base' AND version=3", person[:]) != 1 ||
		count(t, db, "SELECT COUNT(*) FROM delivery_progress WHERE registration_id=? AND stream_epoch=?", reg[:], stream[:]) != 1 ||
		count(t, db, "SELECT COUNT(*) FROM platform_notification_event") != 0 {
		t.Fatal("P05 migration changed baseline facts or fabricated historical messages")
	}
	applyMigration(t, db, "019_login_identifiers.sql")
	s.rebuild(t)
	var after platform.Me
	requestJSON(t, admin, s.origin, http.MethodGet, "/v1/management/me", "", nil, &after, 200)
	current, err := s.platform.Sessions.Authenticate(t.Context(), browserCookie(admin, s.origin, "open_auth_management"), "", false)
	if err != nil || after.ID != before.ID || current.Session != before.Session {
		t.Fatal("existing management session did not survive the forward migration")
	}
	var approvals platform.Page[platform.RequestView]
	requestJSON(t, admin, s.origin, http.MethodGet, "/v1/management/requests/page?actionable=true", "", nil, &approvals, 200)
	if len(approvals.Data) != 1 || approvals.Data[0].ID != request {
		t.Fatal("existing approval stopped appearing in the live queue")
	}
	var registrations []application.ApplicationView
	requestJSON(t, admin, s.origin, http.MethodGet, "/v1/management/registrations?registration_id="+reg.String(), "", nil, &registrations, 200)
	if len(registrations) != 1 || registrations[0].Redirect != s.origin+"/callback/existing" || registrations[0].LaunchURI != "" {
		t.Fatal("existing registration did not preserve its callback and unset launch address")
	}
	t.Logf("baseline 6 to 8 preserved admin=%s registration=%s approval=%s", before.ID, reg, request)
}
