package acceptance_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"open-auth/internal/authenticator/access"
	"open-auth/internal/authenticator/account"
	"open-auth/internal/authenticator/platform"
	"open-auth/internal/authenticator/profile"
	"open-auth/internal/config"
	"open-auth/internal/config/secret"
	"open-auth/internal/engine"
	"open-auth/internal/gateway"
	"open-auth/internal/gateway/webui"
)

const signingRef = "OPEN_AUTH_TEST_SIGNING_KEYRING"
const fingerprintRef = "OPEN_AUTH_TEST_FINGERPRINT_KEYRING"

type testServer struct {
	db           *sql.DB
	origin       string
	settings     config.Settings
	clientSecret string
	keys         secret.Fingerprints
	cipher       secret.PayloadCipher
	pages        *webui.Pages
	routes       atomic.Pointer[http.Handler]
	engine       *engine.Service
	gate         *access.Gate
	platform     *platform.Service
	avatars      *profile.Avatars
}

func newTestServer(t *testing.T, kid string) *testServer {
	t.Helper()
	return startTestServer(t, kid, testDatabase(t))
}

func startTestServer(t *testing.T, kid string, db *sql.DB) *testServer {
	t.Helper()
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	var settings config.Settings
	settings.Environment = "test"
	settings.SMTP.ActionOrigin = origin
	settings.OIDC.Issuer, settings.OIDC.PlatformRedirect = origin, origin+"/oidc/callback"
	settings.OIDC.PlatformClientID, settings.OIDC.PlatformAudience = "platform-client", "platform-audience"
	settings.OIDC.SigningKeyringRef = "env:" + signingRef
	t.Setenv(signingRef, testSigningKey(t, kid).ring)
	t.Setenv(fingerprintRef, `{"v":1,"active_version":1,"keys":{"1":"`+testSecret(32)+`"}}`)
	keys, err := secret.ReadFingerprints("env:" + fingerprintRef)
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := secret.NewPayloadCipher(bytes.Repeat([]byte{31}, 32))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><head></head><body></body>"), 0600); err != nil {
		t.Fatal(err)
	}
	pages, err := webui.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := &testServer{db: db, origin: origin, settings: settings, clientSecret: testSecret(32), keys: keys, cipher: cipher, pages: pages}
	s.rebuild(t)
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { (*s.routes.Load()).ServeHTTP(w, r) })
	server.Start()
	t.Cleanup(server.Close)
	return s
}

func (s *testServer) rebuild(t *testing.T) {
	t.Helper()
	authority := account.Authority{DB: s.db}
	var loginAuthority engine.AccountAuthority = authority
	if count(t, s.db, "SELECT baseline_version FROM schema_baseline WHERE singleton=1") < 9 {
		loginAuthority = legacyLoginAuthority{authority}
	}
	e, err := engine.NewService(s.db, loginAuthority, s.settings, s.keys)
	if err != nil {
		t.Fatal(err)
	}
	gate := access.NewGate(authority, e, s.keys)
	p := platform.New(s.db, e, s.keys, s.cipher, s.settings, s.clientSecret, s.avatars)
	s.engine, s.gate, s.platform = e, gate, p
	handler := gateway.Handler(s.settings, e, gate, p, s.pages, 5*time.Second, func(ctx context.Context) bool {
		return e.CheckSigningReadiness(ctx) == nil && p.Sessions.CheckReady(ctx) == nil
	})
	s.routes.Store(&handler)
}

// Older migration fixtures were written before the shared identifier table.
type legacyLoginAuthority struct{ account.Authority }

func (a legacyLoginAuthority) FindLogin(ctx context.Context, name string) (uuid.UUID, error) {
	var id uuid.UUID
	err := a.DB.QueryRowContext(ctx, `SELECT id FROM account WHERE login_name=?`, name).Scan(&id)
	return id, err
}

func (legacyLoginAuthority) CheckLogin(ctx context.Context, tx *sql.Tx, name string, id uuid.UUID) error {
	var current string
	if err := tx.QueryRowContext(ctx, `SELECT login_name FROM account WHERE id=?`, id[:]).Scan(&current); err != nil {
		return err
	}
	if current != name {
		return engine.ErrGrant
	}
	return nil
}

func testSecret(size int) string {
	raw := make([]byte, size)
	rand.Read(raw)
	return base64.StdEncoding.EncodeToString(raw)
}

type signingFixture struct {
	ring   string
	public []byte
}

func testSigningKey(t *testing.T, id string) signingFixture {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		t.Fatal(err)
	}
	data, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	ring, err := json.Marshal(map[string]any{"v": 1, "active_kid": id, "keys": map[string]any{id: map[string]any{
		"pkcs8": data, "expires_at": time.Now().UTC().Add(time.Hour)}}})
	if err != nil {
		t.Fatal(err)
	}
	public, err := json.Marshal(&jose.JSONWebKey{Key: &key.PublicKey, KeyID: id, Algorithm: "RS256", Use: "sig"})
	if err != nil {
		t.Fatal(err)
	}
	return signingFixture{string(ring), public}
}

func testDatabase(t *testing.T) *sql.DB {
	t.Helper()
	return databaseAtBaseline(t, "")
}

const m3Migration = "014_application_delivery.sql"
const p02Migration = "015_acceptance_recovery.sql"
const p03Migration = "016_cross_base_accounts.sql"

func applyMigration(t *testing.T, db *sql.DB, name string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "schemas", "mysql", name))
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range strings.Split(string(data), ";") {
		if strings.TrimSpace(query) != "" {
			sqlExec(t, db, query)
		}
	}
}

func databaseAtBaseline(t *testing.T, stopBefore string) *sql.DB {
	t.Helper()
	dsn := os.Getenv("OPEN_AUTH_INTEGRATION_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set OPEN_AUTH_INTEGRATION_MYSQL_DSN to run the isolated MySQL acceptance suite")
	}
	settings, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid test DSN")
	}
	host, _, addressErr := net.SplitHostPort(settings.Addr)
	if settings.Net != "tcp" || addressErr != nil || (host != "localhost" && !net.ParseIP(host).IsLoopback()) {
		t.Fatal("integration DSN must point to a loopback MySQL server")
	}
	settings.ParseTime, settings.Loc, settings.DBName = true, time.UTC, ""
	if settings.Params == nil {
		settings.Params = make(map[string]string)
	}
	settings.Params["time_zone"] = "'+00:00'"
	admin, err := sql.Open("mysql", settings.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	schema := "open_auth_it_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	if _, err := admin.Exec("CREATE DATABASE " + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP DATABASE " + schema); err != nil {
			t.Error(err)
		}
	})
	settings.DBName, settings.MultiStatements = schema, true
	setup, err := sql.Open("mysql", settings.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer setup.Close()
	schemaDir := filepath.Join("..", "..", "..", "..", "schemas", "mysql")
	manifest, err := os.ReadFile(filepath.Join(schemaDir, "baseline.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range strings.Fields(string(manifest)) {
		if file == stopBefore {
			break
		}
		ddl, err := os.ReadFile(filepath.Join(schemaDir, file))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := setup.Exec(string(ddl)); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
	}
	settings.MultiStatements = false
	db, err := sql.Open("mysql", settings.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func assertStatus(t *testing.T, r *http.Response, expected int) {
	t.Helper()
	defer r.Body.Close()
	if r.StatusCode != expected {
		t.Fatalf("%s %s returned %d, expected %d", r.Request.Method, r.Request.URL.Path, r.StatusCode, expected)
	}
}

func newBrowser(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func loginBrowser(t *testing.T, b *http.Client, origin, login, password string, restart func()) {
	t.Helper()
	loginBrowserTo(t, b, origin, login, password, "", restart)
}

func loginBrowserTo(t *testing.T, b *http.Client, origin, login, password, returnTo string, restart func()) {
	t.Helper()
	path := "/platform/login"
	if returnTo != "" {
		path += "?return=" + url.QueryEscape(returnTo)
	}
	res, err := b.Get(origin + path)
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, res, 303)
	res, err = b.Get(origin + res.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode == 200 {
		var interaction string
		for _, c := range res.Cookies() {
			if c.Name == "open_auth_interaction" {
				interaction = c.Value
			}
		}
		res.Body.Close()
		res, err = b.PostForm(origin+"/oidc/login", url.Values{"username": {login}, "password": {password}, "interaction": {interaction}})
		if err != nil {
			t.Fatal(err)
		}
	}
	assertStatus(t, res, 303)
	location, err := res.Location()
	if err != nil {
		t.Fatal(err)
	}
	if restart != nil {
		restart()
	}
	res, err = b.Get(location.String())
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 303 {
		data, _ := io.ReadAll(res.Body)
		t.Logf("callback error code: %s", testErrorCode.Find(data))
	}
	assertStatus(t, res, 303)
	if returnTo != "" && res.Header.Get("Location") != returnTo {
		t.Fatalf("platform callback returned %q, want %q", res.Header.Get("Location"), returnTo)
	}
	res, err = b.Get(location.String())
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, res, 400)
}

func browserCookie(b *http.Client, origin, name string) string {
	u, _ := url.Parse(origin)
	for _, c := range b.Jar.Cookies(u) {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

func requestJSON(t *testing.T, b *http.Client, origin, method, path, key string, in, out any, status int) {
	t.Helper()
	var data []byte
	if in != nil {
		data, _ = json.Marshal(in)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, origin+path, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(origin)
	for _, cookie := range b.Jar.Cookies(u) {
		if cookie.Name == "open_auth_csrf" {
			req.Header.Set("X-CSRF-Token", cookie.Value)
		}
	}
	req.Header.Set("Origin", origin)
	if key == "" {
		key = uuid.NewString()
	}
	req.Header.Set("Idempotency-Key", key)
	req.Header.Set("Content-Type", "application/json")
	res, err := b.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	readJSONResponse(t, res, out, status)
}

func requestAdmission(t *testing.T, origin, path, credential string, in, out any, status int) {
	t.Helper()
	data, _ := json.Marshal(in)
	req, err := http.NewRequestWithContext(context.Background(), "POST", origin+path, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+credential)
	if strings.HasSuffix(path, "/admissions") {
		req.Header.Set("Idempotency-Key", uuid.NewString())
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	readJSONResponse(t, res, out, status)
}

var testErrorCode = regexp.MustCompile(`"code":"[A-Z_]+"`)

func assertBusinessError(t *testing.T, r *http.Response, status int, code string) uuid.UUID {
	t.Helper()
	defer r.Body.Close()
	var body struct {
		Request uuid.UUID `json:"request_id"`
		Error   struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	err := json.NewDecoder(r.Body).Decode(&body)
	if err != nil || r.StatusCode != status || body.Error.Code != code || body.Request == uuid.Nil ||
		r.Header.Get("X-Request-ID") != body.Request.String() {
		t.Fatalf("%s returned %d/%s, want %d/%s with matching request ID (%v)", r.Request.Method, r.StatusCode, body.Error.Code, status, code, err)
	}
	return body.Request
}

func readJSONResponse(t *testing.T, r *http.Response, out any, status int) {
	t.Helper()
	defer r.Body.Close()
	data, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	if r.StatusCode != status {
		t.Fatalf("%s %s returned %d, expected %d (%s)", r.Request.Method, r.Request.URL.Path, r.StatusCode, status, testErrorCode.Find(data))
	}
	if out != nil && r.StatusCode < 300 {
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatal(err)
		}
	}
}
