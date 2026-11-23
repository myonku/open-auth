package httpx

import (
	"net/http"
)

type Cookies struct{ Secure bool }

func (g Cookies) Name(part string) string {
	if g.Secure {
		return "__Host-open_auth_" + part
	}
	return "open_auth_" + part
}

func (g Cookies) Get(r *http.Request, part string) string {
	cookie, err := r.Cookie(g.Name(part))
	if err != nil {
		return ""
	}
	return cookie.Value
}

func (g Cookies) Set(w http.ResponseWriter, part, value string, age int, httpOnly bool) {
	http.SetCookie(w, &http.Cookie{Name: g.Name(part), Value: value, Path: "/", Secure: g.Secure,
		HttpOnly: httpOnly, SameSite: http.SameSiteLaxMode, MaxAge: age})
}
