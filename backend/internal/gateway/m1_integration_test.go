package gateway

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
	"open-auth/internal/authenticator"
	"open-auth/internal/config"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

// The integration DSN must belong to a local MySQL account allowed to create
// an isolated test schema. This test only writes inside that new schema.
func TestM1MySQL(t *testing.T) {
	db := testDatabase(t)
	ctx := t.Context()
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	var settings config.Settings
	settings.Environment = "test"
	settings.OIDC.Issuer, settings.OIDC.PlatformRedirect = origin, origin+"/callback/platform"
	settings.OIDC.PlatformClientID, settings.OIDC.PlatformAudience = "m1-platform", "m1-platform-api"
	settings.OIDC.SigningKeyringRef = "env:OPEN_AUTH_M1_TEST_SIGNING"
	firstKey := testSigningKey(t, "first")
	t.Setenv("OPEN_AUTH_M1_TEST_SIGNING", firstKey.ring)
	t.Setenv("OPEN_AUTH_M1_TEST_FINGERPRINT", `{"v":1,"active_version":1,"keys":{"1":"`+testSecret(32)+`"}}`)
	keys, err := config.ReadFingerprints("env:OPEN_AUTH_M1_TEST_FINGERPRINT")
	if err != nil {
		t.Fatal(err)
	}
	authority := authenticator.Authority{DB: db}
	var routes atomic.Pointer[http.ServeMux]
	newRoutes := func() (*engine.Service, *authenticator.Gate) {
		e, err := engine.NewService(db, authority, settings, keys)
		if err != nil {
			t.Fatal(err)
		}
		gate := authenticator.NewGate(authority, e, keys)
		mux := http.NewServeMux()
		RegisterOIDC(mux, origin, e, gate, 3*time.Second)
		routes.Store(mux)
		return e, gate
	}
	e, gate := newRoutes()
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { routes.Load().ServeHTTP(w, r) })
	server.Start()
	t.Cleanup(server.Close)
	secrets := authenticator.FixtureSecrets{Password: testSecret(32), PlatformSecret: testSecret(32), ASecret: testSecret(32),
		BSecret: testSecret(32), ACredential: testSecret(32), BCredential: testSecret(32)}
	if err := gate.SeedFixture(ctx, settings, origin, secrets); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE delivery_progress SET committed_seq=40`); err != nil {
		t.Fatal(err)
	}
	provider, err := oidc.NewProvider(ctx, origin)
	if err != nil {
		t.Fatal(err)
	}
	makeClient := func(id, secret, suffix string) oauth2.Config {
		return oauth2.Config{ClientID: id, ClientSecret: secret, RedirectURL: origin + "/callback/" + suffix,
			Scopes: []string{"openid"}, Endpoint: provider.Endpoint()}
	}
	a := makeClient("m1-a-client", secrets.ASecret, "a")
	b := makeClient("m1-b-client", secrets.BSecret, "b")
	platform := makeClient(settings.OIDC.PlatformClientID, secrets.PlatformSecret, "platform")
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	start := func(client oauth2.Config, login bool) (code, verifier, nonce string) {
		t.Helper()
		verifier, nonce = oauth2.GenerateVerifier(), testSecret(16)
		state := testSecret(16)
		r, err := browser.Get(client.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oidc.Nonce(nonce)))
		if err != nil {
			t.Fatal(err)
		}
		if login {
			assertStatus(t, r, 200)
			var interaction string
			for _, cookie := range r.Cookies() {
				if cookie.Name == "open_auth_interaction" {
					interaction = cookie.Value
				}
			}
			r, err = browser.PostForm(origin+"/oidc/login", url.Values{"username": {authenticator.FixtureLogin},
				"password": {secrets.Password}, "interaction": {interaction}})
			if err != nil {
				t.Fatal(err)
			}
		}
		assertStatus(t, r, 303)
		location, err := r.Location()
		if err != nil || location.Query().Get("state") != state || location.Query().Get("code") == "" {
			t.Fatal("authorize did not return code and matching state")
		}
		return location.Query().Get("code"), verifier, nonce
	}
	verifyID := func(client oauth2.Config, token *oauth2.Token, nonce string) *oidc.IDToken {
		t.Helper()
		raw, _ := token.Extra("id_token").(string)
		id, err := provider.Verifier(&oidc.Config{ClientID: client.ClientID}).Verify(ctx, raw)
		if err != nil || id.Nonce != nonce || id.VerifyAccessToken(token.AccessToken) != nil || token.RefreshToken == "" {
			t.Fatal("independent OIDC verification, nonce, access hash or refresh failed", err)
		}
		return id
	}
	login := func(client oauth2.Config, needsPassword bool) (*oauth2.Token, *oidc.IDToken) {
		t.Helper()
		code, verifier, nonce := start(client, needsPassword)
		token, err := client.Exchange(ctx, code, oauth2.VerifierOption(verifier))
		if err != nil {
			t.Fatal("independent OAuth code exchange failed", err)
		}
		return token, verifyID(client, token, nonce)
	}
	admit := func(credential, access string) (int, authenticator.Admission) {
		t.Helper()
		data, _ := json.Marshal(map[string]string{"access_token": access})
		req, _ := http.NewRequestWithContext(ctx, "POST", origin+"/v1/application/admissions", strings.NewReader(string(data)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+credential)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var admission authenticator.Admission
		if r.StatusCode == 200 && json.NewDecoder(r.Body).Decode(&admission) != nil {
			t.Fatal("unable to decode admission")
		}
		return r.StatusCode, admission
	}
	userinfo := func(raw string) int {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, "GET", origin+"/oidc/userinfo", nil)
		req.Header.Set("Authorization", "Bearer "+raw)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r.StatusCode
	}
	firstCode, firstVerifier, firstNonce := start(a, true)
	otherCode, otherVerifier, otherNonce := start(a, false)
	newRoutes() // Recreate the server-side engine between authorization and exchange.
	type initialResult struct {
		token *oauth2.Token
		nonce string
		err   error
	}
	initial := make(chan initialResult, 2)
	barrier := make(chan struct{})
	for _, auth := range []struct{ code, verifier, nonce string }{{firstCode, firstVerifier, firstNonce}, {otherCode, otherVerifier, otherNonce}} {
		go func() {
			<-barrier
			token, err := a.Exchange(ctx, auth.code, oauth2.VerifierOption(auth.verifier))
			initial <- initialResult{token, auth.nonce, err}
		}()
	}
	close(barrier)
	firstToken, otherToken := <-initial, <-initial
	if firstToken.err != nil || otherToken.err != nil {
		t.Fatal("parallel first bindings after restart failed", firstToken.err, otherToken.err)
	}
	at, aid := firstToken.token, verifyID(a, firstToken.token, firstToken.nonce)
	verifyID(a, otherToken.token, otherToken.nonce)
	if count(t, db, "SELECT COUNT(*) FROM app_subject") != 1 {
		t.Fatal("concurrent first bindings created multiple subject mappings")
	}
	bt, bid := login(b, false)
	_, pid := login(platform, false)
	if aid.Subject != bid.Subject || aid.Subject != pid.Subject {
		t.Fatal("SSO subject differed by client")
	}
	status, first := admit(secrets.ACredential, at.AccessToken)
	if status != 200 || first.Subject != aid.Subject || first.Reference == "" || first.Sequence != 40 {
		t.Fatalf("app A admit failed, status %d", status)
	}
	if status, _ := admit(secrets.BCredential, bt.AccessToken); status != 200 {
		t.Fatalf("app B admit failed, status %d", status)
	}
	for _, input := range []struct{ credential, access string }{
		{secrets.BCredential, at.AccessToken}, {secrets.ACredential, at.Extra("id_token").(string)}, {secrets.ACredential, ""},
	} {
		if status, _ := admit(input.credential, input.access); status != 403 {
			t.Fatalf("wrong audience, ID token, or credential-only request returned %d", status)
		}
	}
	if status, _ := admit(secrets.ASecret, at.AccessToken); status != 401 {
		t.Fatalf("client secret used as application credential returned %d", status)
	}
	if userinfo(at.AccessToken) != 200 || userinfo(at.Extra("id_token").(string)) != 401 {
		t.Fatal("userinfo accepted incorrect token kind")
	}
	if _, err := provider.Verifier(&oidc.Config{ClientID: b.ClientID}).Verify(ctx, at.Extra("id_token").(string)); err == nil {
		t.Fatal("independent verifier accepted wrong ID audience")
	}
	verifyStrictRedirect(t, browser, a)

	t.Run("single code consumption", func(t *testing.T) {
		code, verifier, _ := start(a, false)
		if _, err := a.Exchange(ctx, code, oauth2.VerifierOption(oauth2.GenerateVerifier())); err == nil {
			t.Fatal("wrong PKCE verifier accepted")
		}
		results := parallelExchanges(a, ctx, code, verifier)
		if (results[0] == nil) == (results[1] == nil) {
			t.Fatal("concurrent code consumption did not produce exactly one success")
		}
	})

	t.Run("refresh replay and concurrent rotation", func(t *testing.T) {
		current, _ := login(a, false)
		wrong := a
		wrong.ClientSecret = b.ClientSecret
		if _, err := refreshToken(ctx, wrong, current.RefreshToken); err == nil {
			t.Fatal("unauthenticated refresh accepted")
		}
		rotated, err := refreshToken(ctx, a, current.RefreshToken)
		if err != nil {
			t.Fatal("valid refresh failed after incorrect client authentication", err)
		}
		if _, err := refreshToken(ctx, a, current.RefreshToken); err == nil {
			t.Fatal("consumed refresh token accepted")
		}
		if _, err := refreshToken(ctx, a, rotated.RefreshToken); err == nil || userinfo(rotated.AccessToken) != 401 {
			t.Fatal("replay did not durably end the family")
		}
		current, _ = login(a, false)
		type outcome struct {
			token *oauth2.Token
			err   error
		}
		ch := make(chan outcome, 2)
		startRace := make(chan struct{})
		for range 2 {
			go func() {
				<-startRace
				token, err := refreshToken(ctx, a, current.RefreshToken)
				ch <- outcome{token, err}
			}()
		}
		close(startRace)
		one, two := <-ch, <-ch
		if one.err == nil && two.err == nil {
			t.Fatal("concurrent refresh issued two responses")
		}
		for _, result := range []outcome{one, two} {
			if result.err == nil && userinfo(result.token.AccessToken) != 401 {
				t.Fatal("successful racing refresh remained usable after replay")
			}
		}
		var deaths int
		if err := db.QueryRow(`SELECT COUNT(*) FROM refresh_family WHERE end_reason='replay'`).Scan(&deaths); err != nil || deaths != 2 {
			t.Fatalf("expected two committed replay invalidations, got %d (%v)", deaths, err)
		}
	})

	t.Run("response lost after binding", func(t *testing.T) {
		code, verifier, _ := start(a, false)
		before := count(t, db, "SELECT COUNT(*) FROM issued_binding")
		req := httptest.NewRequest("POST", a.Endpoint.TokenURL, strings.NewReader(formCode(a, code, verifier).Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.SetBasicAuth(url.QueryEscape(a.ClientID), url.QueryEscape(a.ClientSecret))
		lost := &lostResponse{header: make(http.Header)}
		routes.Load().ServeHTTP(lost, req)
		if lost.status != 200 || count(t, db, "SELECT COUNT(*) FROM issued_binding") != before+1 {
			t.Fatal("response loss did not preserve the binding commit")
		}
		if _, err := a.Exchange(ctx, code, oauth2.VerifierOption(verifier)); err == nil {
			t.Fatal("retry recovered already committed tokens")
		}
	})

	t.Run("binding audit failure withholds response", func(t *testing.T) {
		code, verifier, _ := start(a, false)
		beforeBindings := count(t, db, "SELECT COUNT(*) FROM issued_binding")
		beforeIssuances := count(t, db, "SELECT COUNT(*) FROM token_issuance")
		_, err := db.Exec(`CREATE TRIGGER reject_fixture_audit BEFORE INSERT ON audit_entry FOR EACH ROW
			BEGIN IF NEW.action='finalize' THEN SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='test finalization failure'; END IF; END`)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Exec("DROP TRIGGER reject_fixture_audit")
		req := httptest.NewRequest("POST", a.Endpoint.TokenURL, strings.NewReader(formCode(a, code, verifier).Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.SetBasicAuth(url.QueryEscape(a.ClientID), url.QueryEscape(a.ClientSecret))
		recorder := httptest.NewRecorder()
		routes.Load().ServeHTTP(recorder, req)
		if recorder.Code != 503 || strings.Contains(recorder.Body.String(), "access_token") ||
			count(t, db, "SELECT COUNT(*) FROM issued_binding") != beforeBindings ||
			count(t, db, "SELECT COUNT(*) FROM token_issuance") != beforeIssuances+1 {
			t.Fatal("finalization failure exposed a response or left a binding")
		}
	})

	t.Run("freeze before finalize and recovery", func(t *testing.T) {
		code, verifier, _ := start(a, false)
		untouched, untouchedVerifier, _ := start(a, false)
		request := engine.ExchangeRequest{Kind: engine.AuthorizationCode, ClientID: a.ClientID, ClientSecret: a.ClientSecret,
			Code: code, CodeVerifier: verifier, RedirectURI: a.RedirectURL}
		prepared, err := e.PrepareExchange(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		issued, err := e.Exchange(ctx, request, prepared)
		if err != nil {
			t.Fatal(err)
		}
		if userinfo(issued.Tokens.AccessToken) != 401 {
			t.Fatal("committed engine issuance bypassed platform binding")
		}
		account := uuid.MustParse(aid.Subject)
		freezeTx, err := dbx.Begin(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		defer freezeTx.Rollback()
		applyFreeze(t, freezeTx, account, true)
		finalized := make(chan error, 1)
		go func() { finalized <- gate.FinalizeIssuance(ctx, issued) }()
		select {
		case err := <-finalized:
			t.Fatal("finalize returned while the account lock was held", err)
		case <-time.After(75 * time.Millisecond):
		}
		if err := freezeTx.Commit(); err != nil {
			t.Fatal(err)
		}
		if err := <-finalized; !errors.Is(err, engine.ErrGrant) {
			t.Fatal("freeze did not prevent finalization", err)
		}
		if status, _ := admit(secrets.ACredential, at.AccessToken); status != 403 {
			t.Fatal("freeze did not revoke prior bound token")
		}
		freeze(t, db, account, false)
		if _, err := a.Exchange(ctx, untouched, oauth2.VerifierOption(untouchedVerifier)); err == nil {
			t.Fatal("pre-freeze code revived after unfreeze")
		}
		if _, err := refreshToken(ctx, b, bt.RefreshToken); err == nil {
			t.Fatal("pre-freeze refresh revived after unfreeze")
		}
		uri := a.AuthCodeURL(testSecret(16), oauth2.S256ChallengeOption(oauth2.GenerateVerifier()), oidc.Nonce(testSecret(16)), oauth2.SetAuthURLParam("prompt", "none"))
		r, err := browser.Get(uri)
		if err != nil {
			t.Fatal(err)
		}
		assertStatus(t, r, 303)
		location, _ := r.Location()
		if location.Query().Get("error") != "login_required" {
			t.Fatal("pre-freeze browser session was reused")
		}
		newToken, _ := login(a, true)
		status, admitted := admit(secrets.ACredential, newToken.AccessToken)
		if status != 200 || admitted.Sequence != 42 || admitted.StreamEpoch != first.StreamEpoch {
			t.Fatal("new login did not receive a post-freeze admission watermark")
		}
		if cutoff := count(t, db, `SELECT MAX(instant_cutoff) FROM app_subject`); cutoff != 41 || first.Sequence >= uint64(cutoff) || admitted.Sequence < uint64(cutoff) {
			t.Fatal("freeze cutoff did not preserve the new admission and reject the old admission")
		}
		if n := count(t, db, `SELECT COUNT(*) FROM app_subject`); n != 2 {
			t.Fatalf("expected one mapping per registration, got %d", n)
		}
	})

	t.Run("fixed routes and JWKS rotation", func(t *testing.T) {
		for _, path := range []string{"/internal/engine/exchange", "/oauth2/token", "/internal/keys", "/internal/control"} {
			r, err := http.Post(origin+path, "application/x-www-form-urlencoded", strings.NewReader(""))
			if err != nil {
				t.Fatal(err)
			}
			assertStatus(t, r, 404)
		}
		badSigner, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.HS256, Key: []byte(testSecret(32))},
			(&jose.SignerOptions{}).WithHeader("kid", "first"))
		if err != nil {
			t.Fatal(err)
		}
		wrongAlgorithm, err := jwt.Signed(badSigner).Claims(jwt.Claims{Issuer: origin, Subject: "test-only"}).Serialize()
		if err != nil || userinfo(wrongAlgorithm) != 401 {
			t.Fatal("unsupported JWT algorithm was accepted", err)
		}
		old, _ := login(a, false)
		second := testSigningKey(t, "second")
		if _, err := db.Exec(`INSERT INTO signing_key (kid,public_jwk,state,published_at) VALUES ('second',?,'published',TIMESTAMPADD(MINUTE,-11,UTC_TIMESTAMP(6)))`, second.public); err != nil {
			t.Fatal(err)
		}
		r, err := http.Get(origin + "/oidc/jwks")
		if err != nil {
			t.Fatal(err)
		}
		var jwks jose.JSONWebKeySet
		decodeErr := json.NewDecoder(r.Body).Decode(&jwks)
		r.Body.Close()
		if decodeErr != nil || len(jwks.Keys) != 2 || !jwks.Keys[0].IsPublic() || !jwks.Keys[1].IsPublic() {
			t.Fatal("JWKS did not publish both public keys before activation")
		}
		rotation, err := dbx.Begin(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		defer rotation.Rollback()
		_, err = rotation.Exec(`UPDATE signing_key SET state='retiring',retire_after=TIMESTAMPADD(MINUTE,11,UTC_TIMESTAMP(6)) WHERE kid='first'`)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rotation.Exec(`UPDATE signing_key SET state='active' WHERE kid='second'`); err != nil {
			t.Fatal(err)
		}
		if err := rotation.Commit(); err != nil {
			t.Fatal(err)
		}
		t.Setenv("OPEN_AUTH_M1_TEST_SIGNING", second.ring)
		newRoutes()
		fresh, _ := login(a, false)
		if userinfo(old.AccessToken) != 200 || userinfo(fresh.AccessToken) != 200 {
			t.Fatal("old and new tokens did not both verify in the overlap")
		}
		if _, err := db.Exec(`UPDATE signing_key SET state='revoked' WHERE kid='first'`); err != nil {
			t.Fatal(err)
		}
		if userinfo(old.AccessToken) != 401 || userinfo(fresh.AccessToken) != 200 {
			t.Fatal("revoked key handling was incorrect")
		}
	})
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
	dsn := os.Getenv("OPEN_AUTH_M1_TEST_DSN")
	if dsn == "" {
		t.Skip("set OPEN_AUTH_M1_TEST_DSN to run the isolated MySQL acceptance suite")
	}
	settings, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid test DSN")
	}
	settings.ParseTime, settings.Loc, settings.DBName = true, time.UTC, ""
	admin, err := sql.Open("mysql", settings.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	schema := "m1_test_" + strings.ReplaceAll(uuid.New().String(), "-", "")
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
	schemaDir := filepath.Join("..", "..", "..", "schemas", "mysql")
	manifest, err := os.ReadFile(filepath.Join(schemaDir, "baseline.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range strings.Fields(string(manifest)) {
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

func verifyStrictRedirect(t *testing.T, browser *http.Client, client oauth2.Config) {
	t.Helper()
	client.RedirectURL += "?mismatch=1"
	r, err := browser.Get(client.AuthCodeURL(testSecret(16), oauth2.S256ChallengeOption(oauth2.GenerateVerifier()), oidc.Nonce(testSecret(16))))
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, r, 400)
	if r.Header.Get("Location") != "" {
		t.Fatal("invalid redirect was used")
	}
}

func parallelExchanges(a oauth2.Config, ctx context.Context, code, verifier string) [2]error {
	results, start := make(chan error, 2), make(chan struct{})
	for range 2 {
		go func() { <-start; _, err := a.Exchange(ctx, code, oauth2.VerifierOption(verifier)); results <- err }()
	}
	close(start)
	return [2]error{<-results, <-results}
}

func refreshToken(ctx context.Context, client oauth2.Config, refresh string) (*oauth2.Token, error) {
	return client.TokenSource(ctx, &oauth2.Token{RefreshToken: refresh}).Token()
}

func formCode(client oauth2.Config, code, verifier string) url.Values {
	return url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {client.RedirectURL}, "code_verifier": {verifier}}
}

type lostResponse struct {
	header http.Header
	status int
}

func (w *lostResponse) Header() http.Header     { return w.header }
func (w *lostResponse) WriteHeader(status int)  { w.status = status }
func (*lostResponse) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func count(t *testing.T, db *sql.DB, query string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func freeze(t *testing.T, db *sql.DB, account uuid.UUID, frozen bool) {
	t.Helper()
	ctx := t.Context()
	tx, err := dbx.Begin(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	applyFreeze(t, tx, account, frozen)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func applyFreeze(t *testing.T, tx *sql.Tx, account uuid.UUID, frozen bool) {
	t.Helper()
	ctx := t.Context()
	if _, err := tx.ExecContext(ctx, `UPDATE account SET frozen=?,auth_epoch=auth_epoch+1 WHERE id=?`, frozen, account[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `SELECT id FROM app_registration ORDER BY id FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE delivery_progress SET committed_seq=committed_seq+1`); err != nil {
		t.Fatal(err)
	}
	if frozen {
		_, err := tx.ExecContext(ctx, `UPDATE app_subject a JOIN delivery_progress d ON d.registration_id=a.registration_id
			SET a.instant_cutoff=d.committed_seq WHERE a.account_id=?`, account[:])
		if err != nil {
			t.Fatal(err)
		}
	}
}
