package webui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestFrontendReadsCurrentBuild(t *testing.T) {
	dir := t.TempDir()
	write := func(asset string) {
		t.Helper()
		doc := `<!doctype html><head></head><body><script type="module" src="/assets/` + asset + `"></script></body>`
		if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(doc), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("before.js")
	f, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	f.Register(mux)
	noncePattern := regexp.MustCompile(`name="csp-nonce" content="([^"]+)"`)
	last := ""
	for _, asset := range []string{"before.js", "after.js"} {
		write(asset)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/account", nil))
		content := w.Body.String()
		match := noncePattern.FindStringSubmatch(content)
		if w.Code != 200 || !strings.Contains(content, asset) || len(match) != 2 || match[1] == last ||
			!strings.Contains(w.Header().Get("Content-Security-Policy"), "'nonce-"+match[1]+"'") {
			t.Fatal("page did not use the current build and unique CSP nonce")
		}
		last = match[1]
	}
	for path, want := range map[string]int{
		"/onboarding": http.StatusOK, "/onboarding/guide": http.StatusOK, "/onboarding/protocol": http.StatusOK,
		"/onboarding/missing": http.StatusNotFound,
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want {
			t.Errorf("GET %s status = %d, want %d", path, w.Code, want)
		}
	}
}
