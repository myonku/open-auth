package acceptance_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
	"open-auth/appinbox"
	"open-auth/internal/authenticator/access"
	"open-auth/internal/authenticator/application"
	"open-auth/internal/authenticator/delivery"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/config/secret"
	"open-auth/internal/dbx"
)

const p06AliasMigration = "019_login_identifiers.sql"
const p06DirectoryMigration = "020_application_directory.sql"

func TestP06UpgradeFromBaseline8(t *testing.T) {
	db := databaseAtBaseline(t, p06AliasMigration)
	s := startTestServer(t, "baseline-eight", db)
	s.settings.OIDC.PlatformClientID, s.settings.OIDC.PlatformAudience = "open-auth-platform", "open-auth-platform-api"
	s.rebuild(t)
	adminPassword := testSecret(24)
	if err := s.platform.Sessions.Initialize(t.Context(), 1, "baseline-eight-admin", "", adminPassword); err != nil {
		t.Fatal(err)
	}
	admin, user := newBrowser(t), newBrowser(t)
	loginBrowser(t, admin, s.origin, "baseline-eight-admin", adminPassword, nil)
	before, err := s.platform.Sessions.Authenticate(t.Context(), browserCookie(admin, s.origin, "open_auth_management"), "", false)
	if err != nil {
		t.Fatal(err)
	}
	reg, base, person, epoch, membership := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	const key = "baseline-eight"
	app := operation.Result{ID: reg, AppCredential: secret.Opaque(), OIDCSecret: secret.Opaque()}
	fingerprint := s.keys.Make("application-credential", app.AppCredential)
	sqlExec(t, db, "INSERT INTO organization (id,kind,name,state) VALUES (?,'base','Baseline Eight','active')", base[:])
	sqlExec(t, db, `INSERT INTO account (id,home_base_id,login_name,display_name,state,created_at)
		VALUES (?,?,'baseline-eight-user','Baseline Eight User','active',UTC_TIMESTAMP(6))`, person[:], base[:])
	sqlExec(t, db, "INSERT INTO membership (id,account_id,org_id,started_at) VALUES (?,?,?,UTC_TIMESTAMP(6))", membership[:], person[:], base[:])
	p06NewEmail(t, s, person, "baseline-eight@example.test")
	sqlExec(t, db, `INSERT INTO app_registration (id,app_key,name,base_id,state,ttl_seconds,version,credential_version,
		credential_digest,fingerprint_version,credential_expires_at) VALUES (?,?,'Baseline Eight App',?,'active',86400,7,1,?,?,TIMESTAMPADD(DAY,1,UTC_TIMESTAMP(6)))`,
		reg[:], key, base[:], fingerprint.Digest[:], fingerprint.Version)
	sqlExec(t, db, "INSERT INTO delivery_progress (registration_id,stream_epoch) VALUES (?,?)", reg[:], epoch[:])
	userPassword := testSecret(24)
	password, err := s.engine.PreparePassword(t.Context(), userPassword)
	if err != nil {
		t.Fatal(err)
	}
	provisionBaselineEight(t, s, reg, person, key, app.OIDCSecret, func(tx *sql.Tx) error {
		return s.engine.SetPassword(t.Context(), tx, person, password)
	})
	loginBrowser(t, user, s.origin, "baseline-eight-user", userPassword, nil)
	f := m3Fixture{s: s, user: user}
	client := f.oauth(t, key, app.OIDCSecret)
	verifier := oauth2.GenerateVerifier()
	callback := authorizeApplication(t, user, s.origin, client.AuthCodeURL(testSecret(16), oidc.Nonce(testSecret(16)),
		oauth2.S256ChallengeOption(verifier)), "", "")
	token, err := client.Exchange(t.Context(), callback.Query().Get("code"), oauth2.VerifierOption(verifier))
	if err != nil {
		t.Fatal(err)
	}
	var oldAdmission access.Admission
	appCall(t, s, app.AppCredential, "POST", "/admissions", map[string]string{"access_token": token.AccessToken}, &oldAdmission, 200)
	if oldAdmission.Subject != person.String() {
		t.Fatal("baseline 8 did not bind the stable subject")
	}
	var reference uuid.UUID
	if err := db.QueryRow("SELECT id FROM admission WHERE registration_id=?", reg[:]).Scan(&reference); err != nil {
		t.Fatal(err)
	}
	// Confirm the first v1 event, leaving a second one in the source outbox.
	business := pilotDatabase(t)
	inbox, err := appinbox.New(business, nil, s.origin, reg.String(), app.AppCredential)
	if err != nil {
		t.Fatal(err)
	}
	if err := inbox.Sync(t.Context(), "original-consumer"); err != nil {
		t.Fatal(err)
	}
	publishBaselineEightEvent(t, db, reg, person)
	drainP06(t, delivery.Worker{DB: db})
	if err := inbox.Sync(t.Context(), "original-consumer"); err != nil {
		t.Fatal(err)
	}
	publishBaselineEightEvent(t, db, reg, person)
	if count(t, db, "SELECT ack_seq FROM delivery_progress WHERE registration_id=?", reg[:]) != 1 {
		t.Fatal("fixture lacks the original confirmed v1 position")
	}

	// The optional drill uses the actual baseline 8 gateway and its original
	// static build against a separate database restored from a logical backup.
	t.Run("isolated backup and original build rollback", func(t *testing.T) {
		release := os.Getenv("P06_BASELINE8_RELEASE")
		if release == "" {
			t.Skip("set P06_BASELINE8_RELEASE to the paired baseline 8 binary and dist")
		}
		restore := databaseAtBaseline(t, "001_organization.sql")
		copyP06Database(t, db, restore)
		if count(t, restore, "SELECT baseline_version FROM schema_baseline WHERE singleton=1") != 8 {
			t.Fatal("logical restore did not produce baseline 8")
		}
		rollbackBaselineEight(t, s, restore, business, release, adminPassword, userPassword, reg, person, epoch, app, oldAdmission)
	})

	applyMigration(t, db, p06AliasMigration)
	applyMigration(t, db, p06DirectoryMigration)
	s.rebuild(t)
	if err := s.platform.Sessions.Initialize(t.Context(), 1, "baseline-eight-admin", "", adminPassword); err != nil {
		t.Fatal(err)
	}
	after := p06Me(t, s, admin)
	current, err := s.platform.Sessions.Authenticate(t.Context(), browserCookie(admin, s.origin, "open_auth_management"), "", false)
	if err != nil || after.ID != before.ID || current.Session != before.Session || after.Alias != "" {
		t.Fatal("upgrade changed the administrator, session or initial alias")
	}
	if count(t, db, "SELECT baseline_version FROM schema_baseline WHERE singleton=1") != 10 ||
		count(t, db, "SELECT COUNT(*) FROM login_identifier WHERE binding='login'") != 2 ||
		count(t, db, "SELECT COUNT(*) FROM app_subject WHERE registration_id=? AND account_id=?", reg[:], person[:]) != 1 ||
		count(t, db, "SELECT COUNT(*) FROM admission WHERE id=? AND registration_id=?", reference[:], reg[:]) != 1 {
		t.Fatal("forward migration changed existing subjects, identifiers or admissions")
	}
	var status application.ConnectionStatus
	appCall(t, s, app.AppCredential, "GET", "/status", nil, &status, 200)
	if status.Acked != 1 || status.Committed != 2 || status.Epoch != epoch || status.Version != 1 {
		t.Fatal("application delivery state changed during the upgrade")
	}
	if count(t, db, "SELECT COUNT(*) FROM app_directory WHERE registration_id=? AND preset='legacy' AND permission='none' AND NOT ready", reg[:]) != 1 {
		t.Fatal("upgrade enabled an existing application directory without approval")
	}
	t.Run("A16 migrated registration is checked before enabling v2", func(t *testing.T) {
		release := p06Release(t, "P06_V2_RELEASE")
		inventory := p06Preflight(t, release, db, 1)
		if len(inventory) != 1 || inventory[reg].Preset != "legacy" || !inventory[reg].BlocksCutover {
			t.Fatalf("baseline 8 migration did not report the imported legacy registration: %+v", inventory)
		}
		p06Configure(t, m3Fixture{s: s}, admin, reg, "7", "production", "none", "disabled", false, nil, 200)
		if updated := p06Preflight(t, release, db, 0)[reg]; updated.Preset != "production" || updated.BlocksCutover {
			t.Fatalf("classifying the imported application did not pass preflight: %+v", updated)
		}
		var after application.ConnectionStatus
		appCall(t, s, app.AppCredential, "GET", "/status", nil, &after, 200)
		if after.Progress != status.Progress {
			t.Fatal("classifying the imported application changed its security event progress")
		}
	})
	if who := p06Me(t, s, user); who.ID != person || who.Email != "baseline-eight@example.test" || who.Alias != "" {
		t.Fatal("existing account and verified address were not preserved")
	}
	t.Logf("A11 baseline 8 to 10 retained subject and original application stream %s with ACK 1 and queued seq 2", epoch)
}

func provisionBaselineEight(t *testing.T, s *testServer, reg, person uuid.UUID, key, clientSecret string, savePassword func(*sql.Tx) error) {
	t.Helper()
	tx, err := dbx.Begin(t.Context(), s.db)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := s.engine.ProvisionSubject(t.Context(), tx, person); err != nil {
		t.Fatal(err)
	}
	if err := savePassword(tx); err != nil {
		t.Fatal(err)
	}
	if err := s.engine.ProvisionClient(t.Context(), tx, "m3-"+key, "api-"+key, s.origin+"/callback/"+key, clientSecret, reg); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func publishBaselineEightEvent(t *testing.T, db *sql.DB, reg, person uuid.UUID) {
	t.Helper()
	tx, err := dbx.Begin(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var marker int
	if err := tx.QueryRow("SELECT 1 FROM app_registration WHERE id=? FOR UPDATE", reg[:]).Scan(&marker); err != nil {
		t.Fatal(err)
	}
	eligible := true
	if _, err := delivery.Publish(t.Context(), tx, uuid.New(), reg, "eligibility_changed",
		delivery.Payload{Scope: "subject", Subject: person.String(), Mode: "normal", Eligibility: &eligible}, false); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func schemaName(t *testing.T, db *sql.DB) string {
	t.Helper()
	var name string
	if err := db.QueryRow("SELECT DATABASE()").Scan(&name); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(name, "open_auth_it_") || len(name) != len("open_auth_it_")+32 {
		t.Fatal("rollback fixture requires an isolated acceptance database")
	}
	return name
}

func copyP06Database(t *testing.T, source, target *sql.DB) {
	t.Helper()
	container, err := exec.CommandContext(t.Context(), "docker", "ps", "-q", "--filter", "label=com.docker.compose.project=open-auth-dev",
		"--filter", "label=com.docker.compose.service=mysql").Output()
	if err != nil || len(strings.Fields(string(container))) != 1 {
		t.Fatal("rollback fixture requires the development Compose MySQL container")
	}
	id := strings.TrimSpace(string(container))
	dump, err := exec.CommandContext(t.Context(), "docker", "exec", "-i", id, "sh", "-c",
		`export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysqldump -uroot --single-transaction --skip-lock-tables --hex-blob --no-tablespaces "$@"`,
		"mysqldump", schemaName(t, source)).Output()
	if err != nil || len(dump) == 0 {
		t.Fatal("could not back up the isolated fixture")
	}
	restore := exec.CommandContext(t.Context(), "docker", "exec", "-i", id, "sh", "-c",
		`export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot --binary-mode --default-character-set=utf8mb4 "$@"`,
		"mysql", schemaName(t, target))
	restore.Stdin = bytes.NewReader(dump)
	if output, err := restore.CombinedOutput(); err != nil {
		t.Fatalf("could not import the backup into the isolated rollback database: %v %s", err, output)
	}
}

func rollbackBaselineEight(t *testing.T, s *testServer, restore, business *sql.DB, release, adminPassword, userPassword string,
	reg, person, epoch uuid.UUID, app operation.Result, original access.Admission) {
	t.Helper()
	origin, stop := startP06Gateway(t, s, restore, release, "baseline-eight-admin", adminPassword)
	defer stop()
	// Follow the original issuer URL while reaching the restored deployment.
	connect := func(r *http.Request) (*http.Response, error) {
		req := r.Clone(r.Context())
		req.URL.Host = strings.TrimPrefix(origin, "http://")
		return http.DefaultTransport.RoundTrip(req)
	}
	admin, user := newBrowser(t), newBrowser(t)
	admin.Transport, user.Transport = roundTripFunc(connect), roundTripFunc(connect)
	loginBrowser(t, admin, s.origin, "baseline-eight-admin", adminPassword, nil)
	loginBrowser(t, user, s.origin, "baseline-eight-user", userPassword, nil)
	if p06Me(t, s, user).ID != person {
		t.Fatal("restored gateway changed the original stable account")
	}
	var status application.ConnectionStatus
	appCallAt(t, origin, "/v1/application", app.AppCredential, "GET", "/status", nil, &status, 200)
	if status.Epoch != epoch || status.Acked != 1 || status.Committed != 2 {
		t.Fatal("restored gateway did not resume the original v1 stream")
	}
	inbox, err := appinbox.New(business, p06OriginalInboxClient(), origin, reg.String(), app.AppCredential)
	if err != nil {
		t.Fatal(err)
	}
	if err := inbox.Sync(t.Context(), "baseline8-rollback"); err != nil {
		t.Fatal(err)
	}
	session := appinbox.Admission{Registration: original.RegistrationID, Epoch: original.StreamEpoch, Subject: original.Subject,
		Sequence: original.Sequence, ExpiresAt: original.ExpiresAt}
	if allowed, err := inbox.Allows(t.Context(), session); err != nil || !allowed {
		t.Fatal("original application session was not loadable after restore")
	}
	if count(t, restore, "SELECT ack_seq FROM delivery_progress WHERE registration_id=?", reg[:]) != 2 {
		t.Fatal("the original consumer did not acknowledge the queued v1 event")
	}
	requestJSON(t, admin, s.origin, "POST", "/v1/management/accounts/"+person.String()+"/status", "", map[string]any{
		"state": "active", "frozen": true, "immediate": true, "expected_version": "1", "reason": "Verify v1 cutoff after baseline 8 restore",
	}, nil, 200)
	appCallAt(t, origin, "/v1/application", app.AppCredential, "POST", "/admissions/renew", map[string]string{"admission_ref": original.Reference}, nil, 403)
	drainP06(t, delivery.Worker{DB: restore})
	if err := inbox.Sync(t.Context(), "baseline8-rollback"); err != nil {
		t.Fatal(err)
	}
	if allowed, err := inbox.Allows(t.Context(), session); err != nil || allowed ||
		count(t, restore, "SELECT ack_seq FROM delivery_progress WHERE registration_id=?", reg[:]) != 3 {
		t.Fatal("original application session survived the restored v1 cutoff")
	}
	t.Log("A11 original binary and dist returned ready on the restored baseline 8. Stable account retained and v1 ACK advanced 1 → 2 → 3 through revocation")
}

func p06OriginalInboxClient() *http.Client {
	// Baseline 8 predates directory-pilot. Exercise the original server with
	// the same safety payloads and the old HTTP paths only in this drill.
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		req := r.Clone(r.Context())
		req.URL.Path = strings.Replace(req.URL.Path, "/v2/application", "/v1/application", 1)
		return http.DefaultTransport.RoundTrip(req)
	})}
}

func p06ConfigPath(t *testing.T) string {
	t.Helper()
	configPath, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	return configPath
}

func p06Binary(release, name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(release, name)
}

func p06DSN(t *testing.T, db *sql.DB) string {
	t.Helper()
	dsn, err := mysql.ParseDSN(os.Getenv("OPEN_AUTH_INTEGRATION_MYSQL_DSN"))
	if err != nil {
		t.Fatal("invalid integration DSN")
	}
	dsn.DBName = schemaName(t, db)
	return dsn.FormatDSN()
}

func p06LoopbackAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}

func p06ServeCommand(t *testing.T, ctx context.Context, s *testServer, db *sql.DB, release, adminLogin, adminPassword string) (*exec.Cmd, string) {
	t.Helper()
	address := p06LoopbackAddress(t)
	avatarStorage := avatarMongo(t, db)
	cmd := exec.CommandContext(ctx, p06Binary(release, "open-auth"), "serve", "-config", p06ConfigPath(t), "-frontend", filepath.Join(release, "dist"))
	cmd.Env = append(os.Environ(),
		"OPEN_AUTH_MYSQL_DSN="+p06DSN(t, db), "OPEN_AUTH_MONGO_DATABASE="+avatarStorage.Name(), "OPEN_AUTH_HTTP_LISTEN="+address,
		"OPEN_AUTH_OIDC_ISSUER="+s.origin, "OPEN_AUTH_OIDC_PLATFORM_REDIRECT_URI="+s.origin+"/oidc/callback", "OPEN_AUTH_SMTP_PUBLIC_ACTION_ORIGIN="+s.origin,
		"OPEN_AUTH_ADMIN_CONFIG_VERSION=1", "OPEN_AUTH_ADMIN_LOGIN="+adminLogin, "OPEN_AUTH_ADMIN_PASSWORD="+adminPassword,
		"OPEN_AUTH_SIGNING_KEYRING="+os.Getenv(signingRef), "OPEN_AUTH_FINGERPRINT_KEYRING="+os.Getenv(fingerprintRef),
		"OPEN_AUTH_PLATFORM_SECRET="+s.clientSecret, "OPEN_AUTH_ENVELOPE_KEY="+base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{31}, 32)))
	return cmd, "http://" + address
}

func startP06Gateway(t *testing.T, s *testServer, db *sql.DB, release, adminLogin, adminPassword string) (string, func()) {
	t.Helper()
	cmd, origin := p06ServeCommand(t, t.Context(), s, db, release, adminLogin, adminPassword)
	done, output, stop := startP06Process(t, cmd)
	waitForP06Release(t, origin+"/health/ready", http.StatusOK, done, output)
	return origin, stop
}

func startP06Process(t *testing.T, cmd *exec.Cmd) (<-chan struct{}, *bytes.Buffer, func()) {
	t.Helper()
	output := new(bytes.Buffer)
	cmd.Stdout, cmd.Stderr = output, output
	if err := cmd.Start(); err != nil {
		t.Fatal("could not start the isolated release executable", err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	stop := func() { _ = cmd.Process.Kill(); <-done }
	t.Cleanup(stop)
	return done, output, stop
}

func waitForP06Release(t *testing.T, endpoint string, status int, done <-chan struct{}, output *bytes.Buffer) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	client := &http.Client{Timeout: time.Second}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			t.Fatalf("isolated release exited before readiness: %s", output.String())
		case <-ctx.Done():
			t.Fatalf("isolated release readiness timed out at %s", endpoint)
		case <-ticker.C:
			resp, err := client.Get(endpoint)
			if err == nil {
				resp.Body.Close()
				if resp.StatusCode == status {
					return
				}
			}
		}
	}
}
