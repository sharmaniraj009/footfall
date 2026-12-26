package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strconv"

	"footfall/internal/config"
	"footfall/internal/ingest"
	"footfall/internal/store"
)

// A query answers one question. The dashboard asks over GET /api/<name>, MCP
// tools call the same functions.
type query func(ctx context.Context, q url.Values) (any, error)

// badRequest is an error whose words are meant for whoever asked.
type badRequest string

func (e badRequest) Error() string { return string(e) }

func (s *Server) serveQuery(q query) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out, err := q(r.Context(), r.URL.Query())
		var bad badRequest
		if errors.As(err, &bad) {
			writeErr(w, http.StatusBadRequest, bad.Error())
			return
		}
		if err != nil {
			serverErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// begin finds the site and period, and writes queued events so they count.
func (s *Server) begin(ctx context.Context, q url.Values) (*config.Site, int, error) {
	site := s.cfg.Sites[q.Get("site")]
	if site == nil {
		return nil, 0, badRequest("Unknown site: " + q.Get("site"))
	}
	days := min(30, s.cfg.Period())
	if v := q.Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return nil, 0, badRequest("days is a number from 1.")
		}
		days = min(n, s.cfg.Period())
	}
	return site, days, s.rec.Flush(ctx)
}

func step(site *config.Site, v string) (store.FunnelStep, error) {
	name, path, ok := site.ParseStep(v)
	if !ok {
		return store.FunnelStep{}, badRequest("Unknown step: " + v)
	}
	return store.FunnelStep{Name: name, Path: path}, nil
}

// GET /api/sites: the sites and what each records.
func (s *Server) qSites(context.Context, url.Values) (any, error) {
	type site struct {
		Key     string                            `json:"key"`
		Name    string                            `json:"name"`
		Origins []string                          `json:"origins"`
		Events  map[string]map[string]config.Prop `json:"events"` // null: any event is accepted
		Paths   []string                          `json:"paths"`
		Funnels []config.Funnel                   `json:"funnels"`
		Lite    bool                              `json:"lite"`
		Goal    string                            `json:"goal"`
	}
	list := []site{}
	for _, k := range s.cfg.SiteKeys() {
		c := s.cfg.Sites[k]
		list = append(list, site{k, c.Name, c.Origins, c.Events, append([]string{}, c.Paths...), append([]config.Funnel{}, c.Funnels...), c.Lite, c.Goal})
	}
	return map[string]any{"sites": list, "keepDays": s.cfg.KeepDays}, nil
}

// GET /api/summary?site=&days=
func (s *Server) qSummary(ctx context.Context, q url.Values) (any, error) {
	site, days, err := s.begin(ctx, q)
	if err != nil {
		return nil, err
	}
	sum, err := s.st.EventSummary(ctx, site.Key, days)
	if err != nil {
		return nil, err
	}
	// What can be picked as a step: what is listed, and what has been seen.
	names, paths := map[string]bool{}, map[string]bool{}
	for n := range site.Events {
		names[n] = true
	}
	for _, p := range site.Paths {
		paths[p] = true
	}
	for _, n := range sum.Names {
		if _, _, ok := site.ParseStep(n.Name); ok {
			names[n.Name] = true
		}
	}
	for _, p := range sum.Pages {
		if _, _, ok := site.ParseStep("pageview@" + p.Name); ok && p.Name != "" {
			paths[p.Name] = true
		}
	}
	return map[string]any{"summary": sum, "eventNames": sorted(names), "paths": sorted(paths)}, nil
}

func sorted(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// GET /api/landing?site=&days=: everything on a lite site's one screen.
func (s *Server) qLanding(ctx context.Context, q url.Values) (any, error) {
	site, days, err := s.begin(ctx, q)
	if err != nil {
		return nil, err
	}
	if !site.Lite {
		return nil, badRequest("This is not a lite site: " + site.Key)
	}
	return s.st.Landing(ctx, site.Key, site.Goal, days)
}

// GET /api/funnel?site=&days=&step=pageview@/&step=signup_done
func (s *Server) qFunnel(ctx context.Context, q url.Values) (any, error) {
	site, days, err := s.begin(ctx, q)
	if err != nil {
		return nil, err
	}
	raw := q["step"]
	if len(raw) < 2 || len(raw) > 8 {
		return nil, badRequest("A funnel needs 2 to 8 steps.")
	}
	steps := make([]store.FunnelStep, len(raw))
	for i, v := range raw {
		if steps[i], err = step(site, v); err != nil {
			return nil, err
		}
	}
	out, err := s.st.EventFunnel(ctx, site.Key, steps, days)
	return map[string]any{"steps": out}, err
}

// GET /api/paths?site=&days=&step=cart_add
func (s *Server) qPaths(ctx context.Context, q url.Values) (any, error) {
	site, days, err := s.begin(ctx, q)
	if err != nil {
		return nil, err
	}
	st, err := step(site, q.Get("step"))
	if err != nil {
		return nil, err
	}
	return s.st.EventPaths(ctx, site.Key, st, days)
}

// GET /api/retention?site=: the last 12 weeks' cohorts.
func (s *Server) qRetention(ctx context.Context, q url.Values) (any, error) {
	site, _, err := s.begin(ctx, q)
	if err != nil {
		return nil, err
	}
	out, err := s.st.EventRetention(ctx, site.Key, 12)
	return map[string]any{"cohorts": out}, err
}

// GET /api/people?site=&days=: people and visits seen, newest first.
func (s *Server) qPeople(ctx context.Context, q url.Values) (any, error) {
	site, days, err := s.begin(ctx, q)
	if err != nil {
		return nil, err
	}
	people, err := s.st.EventPeople(ctx, site.Key, days, 200)
	if err != nil {
		return nil, err
	}
	visits, err := s.st.EventVisits(ctx, site.Key, days, 100)
	return map[string]any{"people": people, "visits": visits}, err
}

// GET /api/timeline?site=&user=42  or  &session=…
func (s *Server) qTimeline(ctx context.Context, q url.Values) (any, error) {
	site, _, err := s.begin(ctx, q)
	if err != nil {
		return nil, err
	}
	user, session := q.Get("user"), q.Get("session")
	if !validUser(user) && !ingest.SessionRE.MatchString(session) {
		return nil, badRequest("Give a user or a session.")
	}
	out, err := s.st.EventTimeline(ctx, site.Key, user, session, 500)
	return map[string]any{"events": out}, err
}
