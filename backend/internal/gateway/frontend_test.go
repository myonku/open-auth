package gateway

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
	f, err := OpenFrontend(dir)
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
}
