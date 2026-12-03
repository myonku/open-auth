package acceptance_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestP02RateLimitsUseTrustedClientAddress(t *testing.T) {
	s := newTestServer(t, "proxy-acceptance")
	if err := s.platform.Sessions.Initialize(t.Context(), 1, "proxy-admin", "", testSecret(24)); err != nil {
		t.Fatal(err)
	}
	s.settings.HTTP.TrustedProxies = []string{"127.0.0.0/24"}
	s.rebuild(t)
	b := newBrowser(t)
	res, err := b.Get(s.origin + "/platform/login")
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, res, 303)
	res, err = b.Get(s.origin + res.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, res, 200)
	interaction := browserCookie(b, s.origin, "open_auth_interaction")
	send := func(path, forwarded, media, data string) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), "POST", s.origin+path, strings.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", s.origin)
		req.Header.Set("Content-Type", media)
		req.Header.Set("Idempotency-Key", uuid.NewString())
		req.Header.Set("X-Forwarded-For", forwarded)
		req.Header.Set("X-Real-IP", "192.0.2.100")
		response, err := b.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	login := func(name, forwarded string) *http.Response {
		form := url.Values{"interaction": {interaction}, "username": {name}, "password": {"synthetic password fixture"}}
		return send("/oidc/login", forwarded, "application/x-www-form-urlencoded", form.Encode())
	}
	public := func(path, forwarded string) *http.Response {
		return send(path, forwarded, "application/json", `{"email":"malformed"}`)
	}
	bucketAttempts := func(purpose, key string) int {
		t.Helper()
		fp := s.keys.Make(purpose, key)
		return count(t, s.db, "SELECT attempts FROM rate_limit_bucket WHERE purpose=? AND fingerprint_version=? AND bucket_digest=?",
			purpose, fp.Version, fp.Digest[:])
	}
	exhaust := func(purpose, key string, limit int, duration time.Duration) {
		t.Helper()
		fp := s.keys.Make(purpose, key)
		start := time.Now().UTC().Truncate(duration)
		sqlExec(t, s.db, `UPDATE rate_limit_bucket SET attempts=?,window_start=?,expires_at=?
			WHERE purpose=? AND fingerprint_version=? AND bucket_digest=?`, limit, start, start.Add(duration), purpose, fp.Version, fp.Digest[:])
	}
	const (
		ipA          = "198.51.100.11"
		ipB          = "2001:db8::21"
		registration = "/v1/registration/email-verifications"
		recovery     = "/v1/credentials/recovery"
	)
	chainA := "203.0.113.90, " + ipA + ", 127.0.0.2"
	assertStatus(t, login("login-proxy-a", chainA), 401)
	assertStatus(t, login("login-proxy-b", ipB), 401)
	if bucketAttempts("login-ip", ipA) != 1 || bucketAttempts("login-ip", ipB) != 1 {
		t.Fatal("trusted proxy requests did not reach distinct IP buckets")
	}
	exhaust("login-ip", ipA, 60, time.Minute)
	assertStatus(t, login("login-proxy-a", ipA), 429)
	s.rebuild(t)
	assertStatus(t, login("login-proxy-a", chainA), 429)
	assertStatus(t, login("login-proxy-b", ipB), 401)
	var adminID uuid.UUID
	if err := s.db.QueryRow(`SELECT account_id FROM system_admin WHERE singleton=1`).Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, login("proxy-admin", ipB), 401)
	exhaust("login-account", adminID.String(), 5, 15*time.Minute)
	assertStatus(t, login("proxy-admin", "198.51.100.12"), 401)
	if bucketAttempts("login-account", adminID.String()) != 6 {
		t.Fatal("the account quota did not follow the login across source addresses")
	}
	for _, path := range []string{registration, recovery} {
		assertStatus(t, public(path, chainA), 400)
		assertStatus(t, public(path, ipB), 400)
		if bucketAttempts("anonymous-http", ipA+"\x00"+path) != 1 || bucketAttempts("anonymous-http", ipB+"\x00"+path) != 1 {
			t.Fatalf("%s did not use the resolved client address", path)
		}
		exhaust("anonymous-http", ipA+"\x00"+path, 30, time.Minute)
		assertBusinessError(t, public(path, chainA), 429, "RATE_LIMITED")
		s.rebuild(t)
		assertBusinessError(t, public(path, ipA), 429, "RATE_LIMITED")
		assertStatus(t, public(path, ipB), 400)
	}
	s.settings.HTTP.TrustedProxies = []string{"127.0.0.2/32"}
	s.rebuild(t)
	assertStatus(t, login("direct-proxy-a", ipA), 401)
	exhaust("login-ip", "127.0.0.1", 60, time.Minute)
	assertStatus(t, login("direct-proxy-b", ipB), 429)
	for _, path := range []string{registration, recovery} {
		assertStatus(t, public(path, ipA), 400)
		exhaust("anonymous-http", "127.0.0.1\x00"+path, 30, time.Minute)
		assertBusinessError(t, public(path, ipB), 429, "RATE_LIMITED")
	}
	t.Log("trusted IPv4 and IPv6 sources used separate IP buckets; known accounts shared their quota across IPs with the ordinary anonymous denial")
}
