// Package server is Footfall's HTTP side: collecting events, the dashboard and
// its API, the API for the sites' own servers, and MCP.
package server

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"footfall/internal/config"
	"footfall/internal/ingest"
	"footfall/internal/store"
)

type Options struct {
	Secret     string
	Password   string
	TrustProxy bool // behind a reverse proxy that sets X-Forwarded-For
}

type Server struct {
	cfg *config.Config
	st  *store.Store
	rec *ingest.Recorder
	opt Options
	web fs.FS

	limitCollect, limitLogin *limiter
}

// New serves the built pages in web (the dashboard, t.js and footfall.js).
func New(cfg *config.Config, st *store.Store, rec *ingest.Recorder, web fs.FS, opt Options) *Server {
	return &Server{cfg: cfg, st: st, rec: rec, opt: opt, web: web,
		limitCollect: newLimiter(120), limitLogin: newLimiter(10)}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)

	// from browsers
	mux.HandleFunc("POST /e", s.collect)
	mux.HandleFunc("OPTIONS /e", s.preflight)
	mux.HandleFunc("GET /t.js", s.script)
	mux.HandleFunc("GET /footfall.js", s.script)

	// from the sites' own servers
	mux.HandleFunc("POST /api/v1/events", s.siteServer(s.serverEvents))
	mux.HandleFunc("GET /api/v1/people/{id}", s.siteServer(s.getPerson))
	mux.HandleFunc("PUT /api/v1/people/{id}", s.siteServer(s.setPerson))
	mux.HandleFunc("DELETE /api/v1/people/{id}", s.siteServer(s.deletePerson))

	// the dashboard
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)
	for path, q := range map[string]query{
		"sites": s.qSites, "summary": s.qSummary, "funnel": s.qFunnel, "paths": s.qPaths,
		"retention": s.qRetention, "people": s.qPeople, "timeline": s.qTimeline, "landing": s.qLanding,
	} {
		mux.HandleFunc("GET /api/"+path, s.reader(s.serveQuery(q)))
	}
	mux.HandleFunc("POST /mcp", s.mcp)
	mux.Handle("GET /", s.pages())
	return mux
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.st.Ping(r.Context()); err != nil {
		writeErr(w, http.StatusServiceUnavailable, "The database isn't answering.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// script serves the browser client to any site.
func (s *Server) script(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFileFS(w, r, s.web, strings.TrimPrefix(r.URL.Path, "/"))
}

func (s *Server) pages() http.Handler {
	files := http.FileServerFS(s.web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}

// clientIP is used for rate limits only and never stored. The last address in
// X-Forwarded-For is the one our own proxy added; earlier ones can be made up.
func (s *Server) clientIP(r *http.Request) string {
	if s.opt.TrustProxy {
		if all := r.Header.Values("X-Forwarded-For"); len(all) > 0 {
			list := strings.Split(all[len(all)-1], ",")
			return strings.TrimSpace(list[len(list)-1])
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

/* ---------------- rate limits ---------------- */

// limiter allows perMinute requests for each address.
type limiter struct {
	perMinute int
	mu        sync.Mutex
	buckets   map[string]*bucket
	cleaned   time.Time
}

type bucket struct {
	l    *rate.Limiter
	seen time.Time
}

func newLimiter(perMinute int) *limiter {
	return &limiter{perMinute: perMinute, buckets: map[string]*bucket{}, cleaned: time.Now()}
}

func (l *limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if now.Sub(l.cleaned) > time.Minute {
		for k, b := range l.buckets {
			if now.Sub(b.seen) > 2*time.Minute { // full again by now
				delete(l.buckets, k)
			}
		}
		l.cleaned = now
	}
	b := l.buckets[key]
	if b == nil {
		b = &bucket{l: rate.NewLimiter(rate.Every(time.Minute/time.Duration(l.perMinute)), l.perMinute)}
		l.buckets[key] = b
	}
	b.seen = now
	return b.l.Allow()
}

/* ---------------- JSON ---------------- */

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func serverErr(w http.ResponseWriter, err error) {
	slog.Error("request failed", "err", err)
	writeErr(w, http.StatusInternalServerError, "Something went wrong. It has been logged.")
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			writeErr(w, http.StatusRequestEntityTooLarge, "The request is over 1 MB.")
			return false
		}
		writeErr(w, http.StatusBadRequest, "Can't read the request: "+err.Error())
		return false
	}
	return true
}
