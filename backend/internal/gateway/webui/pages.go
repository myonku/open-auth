package webui

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"html"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"strings"
)

type Pages struct{ dir fs.FS }

func Open(dir string) (*Pages, error) {
	root := os.DirFS(dir)
	info, err := fs.Stat(root, "index.html")
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fs.ErrInvalid
	}
	return &Pages{dir: root}, nil
}

func (f *Pages) Register(mux *http.ServeMux) {
	mux.Handle("GET /assets/", http.FileServerFS(f.dir))
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	for _, path := range []string{
		"/{$}", "/onboarding", "/onboarding/guide", "/onboarding/protocol",
		"/register",
		"/credentials/action", "/credentials/recovery", "/credentials/password", "/credentials/email", "/credentials/email-confirm",
	} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) { f.render(w, nil, http.StatusOK) })
	}
	for _, route := range consolePages {
		mux.HandleFunc("GET "+route.pattern, func(w http.ResponseWriter, r *http.Request) {
			if !matchPage(route.pattern, strings.Split(r.URL.Path, "/")) {
				http.NotFound(w, r)
				return
			}
			f.render(w, nil, http.StatusOK)
		})
	}
}

func (f *Pages) Login(w http.ResponseWriter, action, interaction, logo string, failed bool, status int) {
	data := map[string]string{"login-action": action, "login-interaction": interaction, "login-logo": logo, "login-failed": strconv.FormatBool(failed)}
	f.render(w, data, status)
}

func (f *Pages) render(w http.ResponseWriter, data map[string]string, status int) {
	w.Header().Set("Cache-Control", "no-store")
	index, err := fs.ReadFile(f.dir, "index.html")
	if err != nil {
		http.Error(w, "页面暂时无法加载", http.StatusServiceUnavailable)
		return
	}
	var bits [18]byte
	rand.Read(bits[:])
	nonce := base64.RawStdEncoding.EncodeToString(bits[:])
	var meta strings.Builder
	meta.WriteString("<meta name=\"csp-nonce\" content=\"")
	meta.WriteString(nonce)
	meta.WriteString("\">")
	for key, value := range data {
		meta.WriteString("<meta name=\"")
		meta.WriteString(key)
		meta.WriteString("\" content=\"")
		meta.WriteString(html.EscapeString(value))
		meta.WriteString("\">")
	}
	page := bytes.Replace(index, []byte("</head>"), []byte(meta.String()+"</head>"), 1)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'nonce-"+nonce+"'; font-src 'self'; img-src 'self' data:; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	w.Write(page)
}

func (f *Pages) Logout(w http.ResponseWriter, action, confirmation string) {
	f.render(w, map[string]string{"logout-action": action, "logout-confirmation": confirmation}, http.StatusOK)
}
