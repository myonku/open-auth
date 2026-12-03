package webui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConsoleRouteInventory(t *testing.T) {
	const id = "bbbbbbbb-1111-4444-8000-0123456789ab"
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html><head></head><body></body></html>"), 0600); err != nil {
		t.Fatal(err)
	}
	pages, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	pages.Register(mux)
	for _, route := range consolePages {
		parts := strings.Split(route.pattern, "/")
		for i, part := range parts {
			if part == "{side}" {
				parts[i] = "source"
			} else if strings.HasPrefix(part, "{") {
				parts[i] = id
			}
		}
		path := strings.Join(parts, "/")
		t.Run(path, func(t *testing.T) {
			if !ValidReturnPath(path) {
				t.Fatal("page missing from login return allowlist")
			}
			for _, method := range []string{"GET", "HEAD"} {
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, httptest.NewRequest(method, path, nil))
				if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") ||
					w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "'nonce-") {
					t.Fatalf("unexpected %s page response %d", method, w.Code)
				}
			}
		})
	}
	for _, path := range []string{
		"/account/requests?action=create", "/account/messages/" + id,
		"/system/organizations?node=" + id, "/system/registrations?action=create",
		"/system/registrations/" + id + "?view=directory", "/system/accounts/" + id + "?action=alias",
		"/orgs/" + id + "/members?action=add", "/orgs/" + id + "/grants/" + id + "?action=grant",
		"/account/requests/" + id + "?decision=withdraw",
		"/orgs/" + id + "/approvals/" + id + "/target?decision=approve",
		"/system/audit?operation=" + id + "&task=" + id,
		"/applications?app=" + id + "&view=sources&source=" + id + "&action=revoke",
		"/approvals?request=" + id + "&side=",
	} {
		if !ValidReturnPath(path) {
			t.Errorf("rejected valid console target %q", path)
		}
	}
	for _, path := range []string{
		"/account/messages/" + id + "?token=redacted", "/system/organizations?node=foreign",
		"/orgs/" + id + "/members?action=duty", "/account/applications?launch_url=https://other.invalid",
		"/account/", "/system/accounts/missing", "/orgs/" + id + "/missing",
		"/account/requests/" + id + "?code=redacted", "/account?return=%2Fsystem",
		"/organizations?org=" + id + "&org=" + id, "/system/audit?task=%2f", "/system/audit#fragment",
		"/orgs/" + id + "/approvals/" + id + "/other", "/system/registrations/" + id + "?view=other",
		"/system%2faudit", "/assets/app.js", "/v1/management/me", "/credentials/password",
		"//example.invalid/account", "https://example.invalid/account", "/account\\other",
	} {
		if ValidReturnPath(path) {
			t.Errorf("accepted invalid console target %q", path)
		}
	}
	for _, path := range []string{"/orgs/" + id + "/missing", "/orgs/not-an-id", "/v1/management/example", "/assets/missing.js"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("%s received %d, want 404", path, w.Code)
		}
	}
}
