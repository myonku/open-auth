package acceptance_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
	"open-auth/internal/authenticator/access"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/platform"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

func TestOIDCAndApplicationAdmission(t *testing.T) {
	server := newTestServer(t, "first")
	db, origin := server.db, server.origin
	ctx := t.Context()
	adminPassword := testSecret(24)
	if err := server.platform.Sessions.Initialize(ctx, 1, "system-admin", "", adminPassword); err != nil {
		t.Fatal(err)
	}
	admin := newBrowser(t)
	loginBrowser(t, admin, origin, "system-admin", adminPassword, nil)

	var candidate, activation, invite operation.Result
	password := testSecret(24)
	requestJSON(t, admin, origin, "POST", "/v1/management/accounts", "", map[string]string{
		"display_name": "Protocol account", "reason": "Create a protocol test account",
	}, &candidate, 200)
	requestJSON(t, admin, origin, "POST", "/v1/management/accounts/"+candidate.ID.String()+"/credential-actions", "", map[string]any{
		"purpose": "activate", "channel": "in_person", "identity_verified": true, "current_password": adminPassword, "reason": "Activate the candidate",
	}, &activation, 200)
	candidateBrowser := newBrowser(t)
	requestJSON(t, candidateBrowser, origin, "POST", "/v1/credentials/actions/redeem", "", map[string]string{
		"action_code": activation.Action, "new_password": password,
	}, nil, 200)
	loginBrowser(t, candidateBrowser, origin, candidate.Login, password, nil)
	requestJSON(t, admin, origin, "POST", "/v1/management/organizations", "", map[string]any{
		"name": "Protocol base", "kind": "base", "candidate_id": candidate.ID, "initial_membership": true, "reason": "Create the test base",
	}, &invite, 200)
	path := "/v1/management/requests/" + invite.ID.String() + "/decisions"
	requestJSON(t, candidateBrowser, origin, "POST", path, "", map[string]string{
		"decision": "accept", "expected_version": "1", "reason": "Accept the invitation",
	}, nil, 200)
	requestJSON(t, admin, origin, "POST", path, "", map[string]string{
		"side": "system", "decision": "approve", "expected_version": "2", "reason": "Approve the invitation",
	}, nil, 200)
	var owner platform.Me
	requestJSON(t, candidateBrowser, origin, "GET", "/v1/management/me", "", nil, &owner, 200)
	registerApp := func(name string) operation.Result {
		t.Helper()
		var result operation.Result
		requestJSON(t, admin, origin, "POST", "/v1/management/registrations", "", map[string]any{
			"base_id": owner.Base, "app_key": name, "name": "Protocol app " + name, "client_id": "client-" + name, "audience": "audience-" + name,
			"redirect_uri": origin + "/callback/" + name, "ttl_seconds": 86400, "directory_preset": "production", "reason": "Register protocol test application",
		}, &result, 200)
		return result
	}
	appA, appB := registerApp("a"), registerApp("b")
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
	a := makeClient("client-a", appA.OIDCSecret, "a")
	b := makeClient("client-b", appB.OIDCSecret, "b")
	platformClient := makeClient(server.settings.OIDC.PlatformClientID, server.clientSecret, "platform")
	platformClient.RedirectURL = server.settings.OIDC.PlatformRedirect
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
			r, err = browser.PostForm(origin+"/oidc/login", url.Values{"username": {candidate.Login},
				"password": {password}, "interaction": {interaction}})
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
	admit := func(credential, token string) (int, access.Admission) {
		t.Helper()
		data, _ := json.Marshal(map[string]string{"access_token": token})
		req, _ := http.NewRequestWithContext(ctx, "POST", origin+"/v2/application/admissions", strings.NewReader(string(data)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+credential)
		req.Header.Set("Idempotency-Key", uuid.NewString())
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var admission access.Admission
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
	server.rebuild(t) // Recreate the server-side engine between authorization and exchange.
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
	_, pid := login(platformClient, false)
	if aid.Subject != bid.Subject || aid.Subject != pid.Subject {
		t.Fatal("SSO subject differed by client")
	}
	status, first := admit(appA.AppCredential, at.AccessToken)
	if status != 200 || first.Subject != aid.Subject || first.Reference == "" || first.Sequence != 40 {
		t.Fatalf("app A admit failed, status %d", status)
	}
	if status, _ := admit(appB.AppCredential, bt.AccessToken); status != 200 {
		t.Fatalf("app B admit failed, status %d", status)
	}
	for _, input := range []struct {
		credential, access string
		status             int
	}{
		{appB.AppCredential, at.AccessToken, 403}, {appA.AppCredential, at.Extra("id_token").(string), 401}, {appA.AppCredential, "", 401},
	} {
		if status, _ := admit(input.credential, input.access); status != input.status {
			t.Fatalf("wrong audience, ID token, or credential-only request returned %d", status)
		}
	}
	if status, _ := admit(appA.OIDCSecret, at.AccessToken); status != 401 {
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
		(*server.routes.Load()).ServeHTTP(lost, req)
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
		_, err := db.Exec(`CREATE TRIGGER reject_issuance_audit BEFORE INSERT ON audit_entry FOR EACH ROW
			BEGIN IF NEW.action='finalize' THEN SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='test finalization failure'; END IF; END`)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Exec("DROP TRIGGER reject_issuance_audit")
		req := httptest.NewRequest("POST", a.Endpoint.TokenURL, strings.NewReader(formCode(a, code, verifier).Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.SetBasicAuth(url.QueryEscape(a.ClientID), url.QueryEscape(a.ClientSecret))
		recorder := httptest.NewRecorder()
		(*server.routes.Load()).ServeHTTP(recorder, req)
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
		prepared, err := server.engine.PrepareExchange(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		issued, err := server.engine.Exchange(ctx, request, prepared)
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
		go func() { finalized <- server.gate.FinalizeIssuance(ctx, issued) }()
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
		if status, _ := admit(appA.AppCredential, at.AccessToken); status != 403 {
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
		status, admitted := admit(appA.AppCredential, newToken.AccessToken)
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
		t.Setenv(signingRef, second.ring)
		server.rebuild(t)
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

func count(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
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
