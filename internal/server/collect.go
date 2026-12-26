package server

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"footfall/internal/config"
	"footfall/internal/ingest"
	"footfall/internal/store"
)

const (
	maxBrowserBatch = 50
	maxServerBatch  = 1000
	maxAgo          = 10 * time.Minute // how far back a queued browser event may be dated
)

type note struct {
	Event  string `json:"event,omitempty"`
	Reason string `json:"reason"`
}

func validUser(id string) bool { return id != "" && ingest.Plain(id, 128) }

func (s *Server) preflight(w http.ResponseWriter, r *http.Request) {
	allowOrigin(w, r)
	w.Header().Set("Access-Control-Allow-Methods", "POST")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	w.Header().Set("Access-Control-Max-Age", "86400")
	w.WriteHeader(http.StatusNoContent)
}

// allowOrigin only lets the page read the answer, which holds nothing private.
// Whether its events are kept is decided in collect.
func allowOrigin(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Origin")
	if o := r.Header.Get("Origin"); o != "" {
		w.Header().Set("Access-Control-Allow-Origin", o)
	}
}

// POST /e, sent by the browser client (client/src/footfall.ts):
//
//	{"site":"my-shop","session":"…","user":"42","sig":"…","events":[{"name":"cart_add","path":"/products/red-shoe","props":{},"ago":1200}]}
//
// It answers 204 whatever happens: a page never waits on this and never shows
// an error from it. With "debug":true it says what was kept and why not.
func (s *Server) collect(w http.ResponseWriter, r *http.Request) {
	allowOrigin(w, r)
	var req struct {
		Site    string      `json:"site"`
		Session string      `json:"session"`
		User    string      `json:"user"`
		Sig     string      `json:"sig"`
		Debug   bool        `json:"debug"`
		Events  []ingest.In `json:"events"`
	}
	kept, notes := 0, []note{}
	defer func() {
		if req.Debug {
			writeJSON(w, http.StatusOK, map[string]any{"kept": kept, "notes": notes})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}()
	say := func(event, reason string) { notes = append(notes, note{event, reason}) }

	limited := !s.limitCollect.Allow(s.clientIP(r))
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req)
	site := s.cfg.Sites[req.Site]
	ua := r.UserAgent()
	switch {
	case limited:
		say("", "too many requests from this address")
	case err != nil:
		say("", "not JSON: "+err.Error())
	case site == nil:
		say("", "no site "+req.Site+" in footfall.json")
	case !site.AllowsOrigin(r.Header.Get("Origin")):
		say("", "origin "+r.Header.Get("Origin")+" is not in this site's origins")
	case ingest.IsBot(ua):
		say("", "the browser looks like a bot")
	case !ingest.SessionRE.MatchString(req.Session):
		say("", "bad session")
	default:
		user := req.User
		// Anyone can type a user id into a request, so it only counts when the
		// site's server signed it.
		if user != "" && (!validUser(user) || !same(req.Sig, Sign(SiteSecret(s.opt.Secret, site.Key), user))) {
			say("", "the user's signature is wrong; kept as signed out")
			user = ""
		}
		base := store.Event{Site: site.Key, User: user, Session: req.Session, Device: ingest.Device(ua)}
		now := time.Now().UTC()
		var out []store.Event
		for i, in := range req.Events {
			if i == maxBrowserBatch {
				say("", "more than 50 events at once; the rest were dropped")
				break
			}
			path, props, ok, why := ingest.Clean(site, in)
			if why != "" {
				say(in.Name, why)
			}
			if !ok {
				continue
			}
			e := base
			e.Name, e.Path, e.Props, e.At = in.Name, path, props, now.Add(-ago(in.Ago))
			if in.First {
				e.Source = ingest.Source(in.UTMSource, in.Ref, ua, func(host string) bool { return ownHost(host, site, r) })
				e.Campaign = ingest.Tag(in.UTMCampaign)
			}
			out = append(out, e)
		}
		kept = len(out)
		if user != "" && kept == 0 {
			base.At = now
			out = append(out, base) // no events, but the visit is now known to be theirs
		}
		s.rec.Add(out...)
	}
}

func ago(ms float64) time.Duration {
	if !(ms > 0) { // also NaN
		return 0
	}
	return time.Duration(math.Min(ms, float64(maxAgo.Milliseconds()))) * time.Millisecond
}

func ownHost(host string, site *config.Site, r *http.Request) bool {
	if u, err := url.Parse(r.Header.Get("Origin")); err == nil && u.Hostname() != "" && strings.EqualFold(u.Hostname(), host) {
		return true
	}
	for _, o := range site.Origins {
		if u, err := url.Parse(o); err == nil && u.Hostname() != "" {
			if u.Hostname() == host || (strings.HasPrefix(u.Hostname(), "*.") && strings.HasSuffix(host, u.Hostname()[1:])) {
				return true
			}
		}
	}
	return false
}

// POST /api/v1/events {"events":[{"name":"order_done","user":"42","props":{…},"at":"2026-01-02T15:04:05Z"}]}
//
// For things a browser can't be trusted with or doesn't see. Each needs a user
// or a session. Give the browser's session to place it inside that visit.
func (s *Server) serverEvents(w http.ResponseWriter, r *http.Request, site *config.Site) {
	var req struct {
		Events []ingest.In `json:"events"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if len(req.Events) == 0 || len(req.Events) > maxServerBatch {
		writeErr(w, http.StatusBadRequest, "Send 1 to 1000 events.")
		return
	}
	now, out, notes := time.Now().UTC(), []store.Event{}, []note{}
	for _, in := range req.Events {
		path, props, ok, why := ingest.Clean(site, in)
		at := now
		if in.At != nil {
			at = in.At.UTC()
		}
		switch {
		case !ok:
		case in.User == "" && in.Session == "":
			ok, why = false, "needs a user or a session"
		case in.User != "" && !validUser(in.User):
			ok, why = false, "a user id is up to 128 characters of plain text"
		case in.Session != "" && !ingest.SessionRE.MatchString(in.Session):
			ok, why = false, "bad session"
		case at.After(now.Add(5*time.Minute)) || at.Before(now.AddDate(0, 0, -s.cfg.Period())):
			ok, why = false, "at is in the future, or older than events are kept"
		}
		if why != "" {
			notes = append(notes, note{in.Name, why})
		}
		if ok {
			out = append(out, store.Event{Site: site.Key, At: at, User: in.User, Session: in.Session, Name: in.Name, Path: path, Props: props, Device: "server"})
		}
	}
	s.rec.Add(out...)
	writeJSON(w, http.StatusOK, map[string]any{"kept": len(out), "notes": notes})
}

/* ---------------- people, from the site's own server ---------------- */

// flush writes what's queued, so a change to someone covers all of it.
func (s *Server) flush(w http.ResponseWriter, r *http.Request) bool {
	if err := s.rec.Flush(r.Context()); err != nil {
		serverErr(w, err)
		return false
	}
	return true
}

func personID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if !validUser(id) {
		writeErr(w, http.StatusBadRequest, "A user id is up to 128 characters of plain text.")
		return "", false
	}
	return id, true
}

// GET /api/v1/people/{id}: everything stored about someone, for their data export.
func (s *Server) getPerson(w http.ResponseWriter, r *http.Request, site *config.Site) {
	id, ok := personID(w, r)
	if !ok || !s.flush(w, r) {
		return
	}
	p, err := s.st.Person(r.Context(), site.Key, id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Nobody has this id.")
		return
	}
	if err != nil {
		serverErr(w, err)
		return
	}
	events, err := s.st.EventTimeline(r.Context(), site.Key, id, "", 1_000_000)
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"person": p, "events": events})
}

// PUT /api/v1/people/{id} {"label":"anna","joinedAt":"…","tracking":false}, each optional.
// tracking:false deletes what was stored and keeps nothing from then on.
func (s *Server) setPerson(w http.ResponseWriter, r *http.Request, site *config.Site) {
	id, ok := personID(w, r)
	if !ok {
		return
	}
	var c store.PersonChange
	if !readJSON(w, r, &c) {
		return
	}
	if c.Label != nil && !ingest.Plain(*c.Label, 100) {
		writeErr(w, http.StatusBadRequest, "A label is up to 100 characters of plain text.")
		return
	}
	if !s.flush(w, r) {
		return
	}
	p, err := s.st.SetPerson(r.Context(), site.Key, id, c)
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// DELETE /api/v1/people/{id}: when an account is deleted.
func (s *Server) deletePerson(w http.ResponseWriter, r *http.Request, site *config.Site) {
	id, ok := personID(w, r)
	if !ok || !s.flush(w, r) {
		return
	}
	if err := s.st.DeletePerson(r.Context(), site.Key, id); err != nil {
		serverErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
