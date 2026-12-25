package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"

	"footfall/internal/config"
)

// Every key is derived from FOOTFALL_SECRET, so there is one thing to keep
// safe, and nothing about keys to store:
//
//	site secret   for a site's own server: signs user ids, calls /api/v1
//	read token    for scripts and MCP: reads what the dashboard shows
//	cookie        the dashboard's sign-in; also depends on the password
func derive(secret, what string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(what))
	return hex.EncodeToString(m.Sum(nil))
}

func SiteSecret(secret, site string) string { return "ffs_" + derive(secret, "site:"+site) }
func ReadToken(secret string) string        { return "ffr_" + derive(secret, "read") }

// Sign is what a site's server hands its page so the page may say who is
// signed in: HMAC-SHA256 of the user id, keyed with the site secret, in hex.
func Sign(siteSecret, user string) string { return derive(siteSecret, user) }

func same(a, b string) bool { return hmac.Equal([]byte(a), []byte(b)) }

func bearer(r *http.Request) string {
	t, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return strings.TrimSpace(t)
}

const (
	cookieName = "footfall"
	cookieDays = 30
)

func (s *Server) cookieValue(expires int64) string {
	e := strconv.FormatInt(expires, 10)
	return e + "." + derive(s.opt.Secret, "cookie:"+s.opt.Password+":"+e)
}

func (s *Server) signedIn(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	e, _, _ := strings.Cut(c.Value, ".")
	expires, err := strconv.ParseInt(e, 10, 64)
	return err == nil && time.Now().Unix() < expires && same(c.Value, s.cookieValue(expires))
}

// POST /api/login {"password"}
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !s.limitLogin.Allow(s.clientIP(r)) {
		writeErr(w, http.StatusTooManyRequests, "Too many tries. Wait a minute.")
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !same(derive(s.opt.Secret, req.Password), derive(s.opt.Secret, s.opt.Password)) {
		writeErr(w, http.StatusUnauthorized, "That isn't the password.")
		return
	}
	expires := time.Now().AddDate(0, 0, cookieDays)
	s.setCookie(w, r, s.cookieValue(expires.Unix()), cookieDays*86400)
	w.WriteHeader(http.StatusNoContent)
}

// POST /api/logout
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	s.setCookie(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setCookie(w http.ResponseWriter, r *http.Request, v string, maxAge int) {
	secure := r.TLS != nil || (s.opt.TrustProxy && r.Header.Get("X-Forwarded-Proto") == "https")
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: v, Path: "/", MaxAge: maxAge, HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode})
}

// reader lets in the dashboard's cookie or the read token.
func (s *Server) reader(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.signedIn(r) && !same(bearer(r), ReadToken(s.opt.Secret)) {
			writeErr(w, http.StatusUnauthorized, "Sign in, or send the read token.")
			return
		}
		h(w, r)
	}
}

// siteServer lets in a site's own server and says which site it is.
func (s *Server) siteServer(h func(http.ResponseWriter, *http.Request, *config.Site)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t := bearer(r)
		for _, k := range s.cfg.SiteKeys() {
			if same(t, SiteSecret(s.opt.Secret, k)) {
				h(w, r, s.cfg.Sites[k])
				return
			}
		}
		writeErr(w, http.StatusUnauthorized, "Send the site's secret: Authorization: Bearer ffs_…")
	}
}
