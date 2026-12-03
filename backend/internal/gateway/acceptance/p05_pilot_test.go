package acceptance_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
	"open-auth/internal/authenticator/access"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/platform"
	"open-auth/internal/config"
	"open-auth/internal/config/secret"
)

type pilotFlow struct {
	state, nonce, verifier string
	deadline               time.Time
}

type p05Pilot struct {
	origin string
	op     string
	app    operation.Result
	oauth  oauth2.Config
	verify *oidc.IDTokenVerifier
	mu     sync.Mutex
	flows  map[string]pilotFlow
	logins map[string]access.Admission
}

// The pilot is a separate relying party with its own origin and session.
func startP05Pilot(t *testing.T, f m3Fixture, key, name string, quick bool) *p05Pilot {
	t.Helper()
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + strings.Replace(server.Listener.Addr().String(), "127.0.0.1", "localhost", 1)
	p := &p05Pilot{origin: origin, op: f.s.origin, flows: map[string]pilotFlow{}, logins: map[string]access.Admission{}}
	in := map[string]any{"base_id": f.owner.Base, "app_key": key, "name": name, "client_id": key, "audience": "api-" + key,
		"redirect_uri": origin + "/callback", "ttl_seconds": 86400, "directory_preset": "production", "reason": "P05 independent relying party"}
	if quick {
		in["launch_uri"] = origin + "/launch?pilot=1"
	}
	requestJSON(t, f.admin, f.s.origin, http.MethodPost, "/v1/management/registrations", "", in, &p.app, 200)
	provider, err := oidc.NewProvider(t.Context(), f.s.origin)
	if err != nil {
		t.Fatal(err)
	}
	p.oauth = oauth2.Config{ClientID: key, ClientSecret: p.app.OIDCSecret, RedirectURL: origin + "/callback",
		Endpoint: provider.Endpoint(), Scopes: []string{"openid"}}
	p.verify = provider.Verifier(&oidc.Config{ClientID: key})
	router := http.NewServeMux()
	router.HandleFunc("GET /launch", p.start(true))
	router.HandleFunc("GET /login", p.start(false))
	router.HandleFunc("GET /callback", p.callback)
	router.HandleFunc("GET /protected", p.protected)
	router.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := p.current(r); !ok {
			p.fail(w, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><meta charset="utf-8"><h1>P05 试点业务页</h1><a href="/protected">当前业务身份</a>`)
	})
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		router.ServeHTTP(w, r)
	})
	server.Start()
	t.Cleanup(server.Close)
	return p
}

func pilotCookie(w http.ResponseWriter, name, id string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: id, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: maxAge})
}

func (p *p05Pilot) start(quick bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if old, err := r.Cookie("p05_session"); err == nil {
			p.mu.Lock()
			delete(p.logins, old.Value)
			p.mu.Unlock()
			pilotCookie(w, "p05_session", "", -1)
		}
		flow := pilotFlow{state: secret.Opaque(), nonce: secret.Opaque(), verifier: oauth2.GenerateVerifier(),
			deadline: time.Now().Add(2 * time.Minute)}
		var options []oauth2.AuthCodeOption
		if quick {
			refs := r.URL.Query()[config.LaunchParameter]
			if len(refs) != 1 || len(refs[0]) != 43 {
				p.fail(w, http.StatusBadRequest)
				return
			}
			hash := sha256.Sum256([]byte(refs[0]))
			flow.nonce = "oa_launch." + base64.RawURLEncoding.EncodeToString(hash[:]) + "." + flow.nonce
			options = append(options, oauth2.SetAuthURLParam("prompt", "none"), oauth2.SetAuthURLParam(config.LaunchParameter, refs[0]))
		}
		id := secret.Opaque()
		p.mu.Lock()
		p.flows[id] = flow
		p.mu.Unlock()
		pilotCookie(w, "p05_flow", id, 120)
		options = append(options, oidc.Nonce(flow.nonce), oauth2.S256ChallengeOption(flow.verifier))
		http.Redirect(w, r, p.oauth.AuthCodeURL(flow.state, options...), http.StatusSeeOther)
	}
}

func (p *p05Pilot) callback(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie("p05_flow")
	if err != nil {
		p.fail(w, http.StatusUnauthorized)
		return
	}
	p.mu.Lock()
	flow, ok := p.flows[cookie.Value]
	delete(p.flows, cookie.Value)
	p.mu.Unlock()
	pilotCookie(w, "p05_flow", "", -1)
	q := r.URL.Query()
	if !ok || !flow.deadline.After(time.Now()) || q.Get("state") != flow.state || q.Get("error") != "" || q.Get("code") == "" {
		p.fail(w, http.StatusUnauthorized)
		return
	}
	token, err := p.oauth.Exchange(r.Context(), q.Get("code"), oauth2.VerifierOption(flow.verifier))
	if err != nil {
		p.fail(w, http.StatusForbidden)
		return
	}
	raw, _ := token.Extra("id_token").(string)
	identity, err := p.verify.Verify(r.Context(), raw)
	if err != nil || identity.Nonce != flow.nonce {
		p.fail(w, http.StatusUnauthorized)
		return
	}
	admission, ok := p.admit(r.Context(), token.AccessToken)
	if !ok || admission.Issuer != identity.Issuer || admission.Subject != identity.Subject || admission.RegistrationID != p.app.ID.String() {
		p.fail(w, http.StatusForbidden)
		return
	}
	id := secret.Opaque()
	p.mu.Lock()
	p.logins[id] = admission
	p.mu.Unlock()
	pilotCookie(w, "p05_session", id, 3600)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (p *p05Pilot) admit(ctx context.Context, token string) (access.Admission, bool) {
	var admission access.Admission
	data, _ := json.Marshal(map[string]any{"access_token": token, "ttl_seconds": 3600})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.op+"/v2/application/admissions", bytes.NewReader(data))
	if err != nil {
		return admission, false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.app.AppCredential)
	req.Header.Set("Idempotency-Key", uuid.NewString())
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return admission, false
	}
	defer res.Body.Close()
	ok := res.StatusCode == 200 && json.NewDecoder(res.Body).Decode(&admission) == nil
	return admission, ok
}

func (p *p05Pilot) current(r *http.Request) (access.Admission, bool) {
	cookie, err := r.Cookie("p05_session")
	if err != nil {
		return access.Admission{}, false
	}
	p.mu.Lock()
	admission, ok := p.logins[cookie.Value]
	p.mu.Unlock()
	return admission, ok && admission.ExpiresAt.After(time.Now())
}

func (p *p05Pilot) protected(w http.ResponseWriter, r *http.Request) {
	admission, ok := p.current(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"issuer": admission.Issuer, "sub": admission.Subject,
		"registration_id": admission.RegistrationID, "admitted_seq": admission.Sequence,
	})
}

func (p *p05Pilot) fail(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><h1>无法建立业务会话</h1><a href="%s/platform/login?return=%%2Faccount%%2Fapplications">返回平台登录</a>`, html.EscapeString(p.op))
}

func pilotLaunch(t *testing.T, f m3Fixture, browser *http.Client, id uuid.UUID) string {
	t.Helper()
	var out struct {
		URL string `json:"launch_url"`
	}
	requestJSON(t, browser, f.s.origin, http.MethodPost, "/v1/management/me/applications/"+id.String()+"/launch", "", map[string]any{}, &out, 200)
	return out.URL
}

func pilotRedirect(t *testing.T, browser *http.Client, target string) *url.URL {
	t.Helper()
	response, err := browser.Get(target)
	if err != nil {
		t.Fatal("pilot request failed")
	}
	assertStatus(t, response, http.StatusSeeOther)
	location, err := response.Location()
	if err != nil {
		t.Fatal("pilot response missing validated redirect")
	}
	return location
}

func TestP05QuickLogin(t *testing.T) {
	f := newM3Fixture(t)
	s := f.s
	first := startP05Pilot(t, f, "p05-quick", "P05 Pilot", true)
	ordinary := startP05Pilot(t, f, "p05-ordinary", "P05 Ordinary", false)
	second := consolePerson(t, f, f.owner.Base, "P05 Second Eligible Account")
	original := newBrowser(t)
	loginBrowser(t, original, s.origin, f.login, f.password, nil)
	expected := func(account uuid.UUID) string {
		t.Helper()
		var sub string
		if err := s.db.QueryRow("SELECT subject FROM engine_subject WHERE account_id=?", account[:]).Scan(&sub); err != nil {
			t.Fatal(err)
		}
		return sub
	}
	replaceCookie := func(dest, from *http.Client, name string) {
		u, _ := url.Parse(s.origin)
		value := browserCookie(from, s.origin, name)
		age := 0
		if value == "" {
			age = -1
		}
		dest.Jar.SetCookies(u, []*http.Cookie{{Name: name, Value: value, Path: "/", MaxAge: age}})
	}
	usePlatformSession := func(from *http.Client) {
		for _, name := range []string{"open_auth_management", "open_auth_csrf", "open_auth_sso"} {
			replaceCookie(f.user, from, name)
		}
	}
	checkProtected := func(browser *http.Client, p *p05Pilot, account uuid.UUID) {
		t.Helper()
		var data struct {
			Issuer, Sub    string
			RegistrationID string `json:"registration_id"`
		}
		requestJSON(t, browser, p.origin, http.MethodGet, "/protected", "", nil, &data, 200)
		if data.Issuer != s.origin || data.Sub != expected(account) || data.RegistrationID != p.app.ID.String() ||
			count(t, s.db, "SELECT COUNT(*) FROM admission WHERE registration_id=? AND account_id=?", p.app.ID[:], account[:]) == 0 {
			t.Fatal("pilot session or committed admission does not belong to the expected initiator")
		}
	}
	launchPath := func(id uuid.UUID) string { return "/v1/management/me/applications/" + id.String() + "/launch" }
	authorize := func(browser *http.Client, launch string) *url.URL { return pilotRedirect(t, browser, launch) }
	finish := func(browser *http.Client, p *p05Pilot, start string) {
		t.Helper()
		authorization := authorize(browser, start)
		callback := pilotRedirect(t, browser, authorization.String())
		if callback.Query().Get("code") == "" {
			t.Fatal("silent authorization did not return a code")
		}
		next := pilotRedirect(t, browser, callback.String())
		if next.Path != "/" || next.Host != strings.TrimPrefix(p.origin, "http://") {
			t.Fatal("pilot did not navigate to its business page")
		}
	}
	loginRequired := func(browser *http.Client, launch string) {
		t.Helper()
		callback := pilotRedirect(t, browser, authorize(browser, launch).String())
		if callback.Query().Get("error") != "login_required" || callback.Query().Has("code") {
			t.Fatal("unverified quick login returned an authorization code")
		}
		res, err := browser.Get(callback.String())
		if err != nil {
			t.Fatal("callback could not display its failure")
		}
		assertStatus(t, res, http.StatusUnauthorized)
		requestJSON(t, browser, first.origin, http.MethodGet, "/protected", "", nil, nil, 401)
	}

	t.Run("A09 independent callback, admission and ordinary fallback", func(t *testing.T) {
		launch := pilotLaunch(t, f, f.user, first.app.ID)
		target, _ := url.Parse(launch)
		if target.Path != "/launch" || target.Query().Get("pilot") != "1" || len(target.Query()) != 2 {
			t.Fatal("launch did not use the saved address and opaque reference")
		}
		finish(f.user, first, launch)
		checkProtected(f.user, first, f.owner.ID)
		t.Logf("first pilot registration=%s verified an independent admission for fixture account=%s", first.app.ID, f.owner.ID)
		loginRequired(f.user, launch)
		requestJSON(t, f.user, s.origin, http.MethodPost, launchPath(ordinary.app.ID), "", map[string]any{}, nil, 403)
		finish(f.user, ordinary, ordinary.origin+"/login")
		checkProtected(f.user, ordinary, f.owner.ID)
	})

	t.Run("A10 wrong identity, stale context and changed client", func(t *testing.T) {
		finish(f.user, first, pilotLaunch(t, f, f.user, first.app.ID))
		// Leave the first identity's business session in place while changing the platform identity.
		usePlatformSession(second.browser)
		finish(f.user, first, pilotLaunch(t, f, f.user, first.app.ID))
		checkProtected(f.user, first, second.id)
		launch := pilotLaunch(t, f, f.user, first.app.ID)
		replaceCookie(f.user, newBrowser(t), "open_auth_sso")
		loginRequired(f.user, launch)
		replaceCookie(f.user, second.browser, "open_auth_sso")
		launch = pilotLaunch(t, f, f.user, first.app.ID)
		usePlatformSession(original)
		// Copy only the other account's central cookie into the active platform session.
		replaceCookie(f.user, second.browser, "open_auth_sso")
		loginRequired(f.user, launch)
		usePlatformSession(original)
		launch = pilotLaunch(t, f, f.user, first.app.ID)
		replaceCookie(f.user, second.browser, "open_auth_sso")
		loginRequired(f.user, launch)
		usePlatformSession(original)

		expiring := newBrowser(t)
		loginBrowser(t, expiring, s.origin, f.login, f.password, nil)
		launch = pilotLaunch(t, f, expiring, first.app.ID)
		fingerprint := s.keys.Make("engine-sso", browserCookie(expiring, s.origin, "open_auth_sso"))
		sqlExec(t, s.db, `UPDATE sso_session SET expires_at=TIMESTAMPADD(MICROSECOND,1,authenticated_at)
			WHERE fingerprint_version=? AND cookie_digest=?`, fingerprint.Version, fingerprint.Digest[:])
		loginRequired(expiring, launch)

		launch = pilotLaunch(t, f, f.user, first.app.ID)
		sqlExec(t, s.db, `UPDATE oidc_launch_context SET created_at=TIMESTAMPADD(MINUTE,-3,UTC_TIMESTAMP(6)),
			expires_at=TIMESTAMPADD(MINUTE,-2,UTC_TIMESTAMP(6)) WHERE consumed_at IS NULL`)
		loginRequired(f.user, launch)

		launch = pilotLaunch(t, f, f.user, first.app.ID)
		authorization := authorize(f.user, launch)
		q := authorization.Query()
		q.Set("client_id", ordinary.oauth.ClientID)
		q.Set("redirect_uri", ordinary.oauth.RedirectURL)
		authorization.RawQuery = q.Encode()
		callback := pilotRedirect(t, f.user, authorization.String())
		if callback.Query().Get("error") != "login_required" || callback.Query().Has("code") {
			t.Fatal("a different client accepted the launch context")
		}
		q.Del(config.LaunchParameter)
		authorization.RawQuery = q.Encode()
		res, err := f.user.Get(authorization.String())
		if err != nil {
			t.Fatal("authorization request failed")
		}
		assertStatus(t, res, 400)
	})

	t.Run("A10 launch validation and current eligibility", func(t *testing.T) {
		requestJSON(t, f.admin, s.origin, http.MethodPost, launchPath(first.app.ID), "", map[string]any{}, nil, 403)
		requestJSON(t, f.user, s.origin, http.MethodPost, launchPath(uuid.New()), "", map[string]any{}, nil, 403)
		requestJSON(t, f.user, s.origin, http.MethodPost, launchPath(first.app.ID), "", map[string]any{"launch_uri": "https://other.invalid/"}, nil, 400)
		for _, raw := range []string{"http://outside.invalid/start", "https://person@example.invalid/", "https://example.invalid/#part",
			"https://example.invalid/?open_auth_launch=replaced", "//example.invalid/start"} {
			if config.LaunchURL(raw, false) != nil {
				t.Fatal("invalid production start address was accepted")
			}
			f.lifecycle(t, first.app.ID, "", "configure", "1", map[string]any{"launch_uri": raw}, 400)
		}
		if config.LaunchURL(first.origin+"/launch", false) != nil {
			t.Fatal("production accepts loopback HTTP")
		}
		f.lifecycle(t, first.app.ID, "", "configure", "1", map[string]any{"launch_uri": nil}, 200)
		requestJSON(t, f.user, s.origin, http.MethodPost, launchPath(first.app.ID), "", map[string]any{}, nil, 403)
		f.lifecycle(t, first.app.ID, "", "configure", "1", map[string]any{"launch_uri": first.origin + "/launch"}, 409)
		f.lifecycle(t, first.app.ID, "", "configure", "2", map[string]any{"launch_uri": first.origin + "/launch"}, 200)
		f.lifecycle(t, first.app.ID, "", "pause", "3", nil, 200)
		requestJSON(t, f.user, s.origin, http.MethodPost, launchPath(first.app.ID), "", map[string]any{}, nil, 403)
		f.lifecycle(t, first.app.ID, "", "resume", "4", nil, 200)
		expiring := pilotLaunch(t, f, f.user, first.app.ID)
		sqlExec(t, s.db, "UPDATE app_registration SET credential_expires_at=UTC_TIMESTAMP(6) WHERE id=?", first.app.ID[:])
		requestJSON(t, f.user, s.origin, http.MethodPost, launchPath(first.app.ID), "", map[string]any{}, nil, 403)
		expiredCallback := pilotRedirect(t, f.user, authorize(f.user, expiring).String())
		res, err := f.user.Get(expiredCallback.String())
		if err != nil {
			t.Fatal("expired credential callback failed")
		}
		assertStatus(t, res, http.StatusForbidden)
		requestJSON(t, f.user, first.origin, http.MethodGet, "/protected", "", nil, nil, 401)
		first.app.AppCredential = f.lifecycle(t, first.app.ID, "", "reissue_application", "5", nil, 200).AppCredential

		launch := pilotLaunch(t, f, second.browser, first.app.ID)
		authorization := authorize(second.browser, launch)
		callback := pilotRedirect(t, second.browser, authorization.String())
		if callback.Query().Get("code") == "" {
			t.Fatal("fixture did not obtain a code before revocation")
		}
		firstFlow := browserCookie(second.browser, first.origin, "p05_flow")
		admissionLaunch := pilotLaunch(t, f, second.browser, first.app.ID)
		admissionURL := pilotRedirect(t, second.browser, authorize(second.browser, admissionLaunch).String())
		flowID := browserCookie(second.browser, first.origin, "p05_flow")
		first.mu.Lock()
		flow := first.flows[flowID]
		first.mu.Unlock()
		token, err := first.oauth.Exchange(t.Context(), admissionURL.Query().Get("code"), oauth2.VerifierOption(flow.verifier))
		if err != nil {
			t.Fatal("fixture did not obtain a bound access token before revocation")
		}
		var owner platform.Me
		requestJSON(t, second.browser, s.origin, http.MethodGet, "/v1/management/me", "", nil, &owner, 200)
		requestJSON(t, f.admin, s.origin, http.MethodPost, "/v1/management/memberships", "", map[string]any{
			"acting_org_id": f.owner.Base, "account_id": second.id, "membership_id": owner.Memberships[0].ID, "reason": "Withdraw eligibility after authorization",
		}, nil, 200)
		requestAdmission(t, s.origin, "/v2/application/admissions", first.app.AppCredential,
			map[string]string{"access_token": token.AccessToken}, nil, 403)
		// Restore the original RP transaction cookie to drive its still unexchanged callback.
		pilotURL, _ := url.Parse(first.origin)
		second.browser.Jar.SetCookies(pilotURL, []*http.Cookie{{Name: "p05_flow", Value: firstFlow, Path: "/"}})
		res, err = second.browser.Get(callback.String())
		if err != nil {
			t.Fatal("pilot callback request failed")
		}
		assertStatus(t, res, http.StatusForbidden)
		requestJSON(t, second.browser, first.origin, http.MethodGet, "/protected", "", nil, nil, 401)
		requestJSON(t, second.browser, s.origin, http.MethodPost, launchPath(first.app.ID), "", map[string]any{}, nil, 403)
	})
}
