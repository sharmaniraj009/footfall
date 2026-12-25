package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// What the dashboard and the MCP tools read. Every query is for one site.

type EventTotals struct {
	Events int64 `json:"events"`
	People int64 `json:"people"` // signed-in people
	Visits int64 `json:"visits"` // browser-tab visits, signed in or not
}

type EventDay struct {
	Day string `json:"day"`
	EventTotals
}

type EventCount struct {
	Name string `json:"name"`
	EventTotals
}

// EventSeriesPoint is one event's totals on one day, for trend lines.
type EventSeriesPoint struct {
	Day  string `json:"day"`
	Name string `json:"name"`
	EventTotals
}

type EventSummary struct {
	Days     int                `json:"days"`
	Totals   EventTotals        `json:"totals"`
	Previous EventTotals        `json:"previous"` // the same length of time just before
	Series   []EventSeriesPoint `json:"series"`   // per event, per day
	Daily    []EventDay         `json:"daily"`
	Names    []EventCount       `json:"names"`   // every event, most frequent first
	Pages    []EventCount       `json:"pages"`   // page views by route
	Sources  []EventCount       `json:"sources"` // where visits came from
}

const totalsCols = `COUNT(*), COUNT(DISTINCT user_id), COUNT(DISTINCT session_id)`

func since(days int) time.Time { return time.Now().UTC().AddDate(0, 0, -days) }

func (s *Store) EventSummary(ctx context.Context, site string, days int) (*EventSummary, error) {
	out := &EventSummary{Days: days, Daily: []EventDay{}, Names: []EventCount{}, Pages: []EventCount{}}
	cut := since(days)
	if err := s.db.QueryRow(ctx, `SELECT `+totalsCols+` FROM events WHERE site = $1 AND at >= $2`, site, cut).
		Scan(&out.Totals.Events, &out.Totals.People, &out.Totals.Visits); err != nil {
		return nil, err
	}
	if err := s.db.QueryRow(ctx, `SELECT `+totalsCols+` FROM events WHERE site = $1 AND at >= $2 AND at < $3`, site, since(2*days), cut).
		Scan(&out.Previous.Events, &out.Previous.People, &out.Previous.Visits); err != nil {
		return nil, err
	}
	srows, err := s.db.Query(ctx, `SELECT to_char((at AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD'), name, `+totalsCols+`
		FROM events WHERE site = $1 AND at >= $2 GROUP BY 1, 2 ORDER BY 1, 2`, site, cut)
	if err != nil {
		return nil, err
	}
	if out.Series, err = pgx.CollectRows(srows, func(r pgx.CollectableRow) (EventSeriesPoint, error) {
		var p EventSeriesPoint
		return p, r.Scan(&p.Day, &p.Name, &p.Events, &p.People, &p.Visits)
	}); err != nil {
		return nil, err
	}
	if out.Series == nil {
		out.Series = []EventSeriesPoint{}
	}
	rows, err := s.db.Query(ctx, `SELECT to_char((at AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD'), `+totalsCols+`
		FROM events WHERE site = $1 AND at >= $2 GROUP BY 1 ORDER BY 1`, site, cut)
	if err != nil {
		return nil, err
	}
	if out.Daily, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (EventDay, error) {
		var d EventDay
		return d, r.Scan(&d.Day, &d.Events, &d.People, &d.Visits)
	}); err != nil {
		return nil, err
	}
	counts := func(q string) ([]EventCount, error) {
		rows, err := s.db.Query(ctx, q, site, cut)
		if err != nil {
			return nil, err
		}
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (EventCount, error) {
			var c EventCount
			return c, r.Scan(&c.Name, &c.Events, &c.People, &c.Visits)
		})
		if list == nil {
			list = []EventCount{}
		}
		return list, err
	}
	if out.Names, err = counts(`SELECT name, ` + totalsCols + ` FROM events WHERE site = $1 AND at >= $2 GROUP BY 1 ORDER BY 2 DESC, 1`); err != nil {
		return nil, err
	}
	if out.Pages, err = counts(`SELECT path, ` + totalsCols + ` FROM events WHERE site = $1 AND at >= $2 AND name = 'pageview' GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT 200`); err != nil {
		return nil, err
	}
	if out.Sources, err = counts(`SELECT source, ` + totalsCols + ` FROM events WHERE site = $1 AND at >= $2 AND source <> '' GROUP BY 1 ORDER BY 4 DESC, 1`); err != nil {
		return nil, err
	}
	if out.Daily == nil {
		out.Daily = []EventDay{}
	}
	return out, nil
}

// FunnelStep is an event name, and for page views optionally one route.
type FunnelStep struct {
	Name string `json:"name"`
	Path string `json:"path,omitempty"`
}

type FunnelResult struct {
	FunnelStep
	Count int64 `json:"count"` // people who got this far, in order
	// MedianSeconds is the typical time from the step before to this one; nil
	// for the first step or when nobody got here.
	MedianSeconds *float64 `json:"medianSeconds"`
}

// EventFunnel counts who did each step after the one before it, within the
// period. Someone signed in counts once however many visits it took; a
// signed-out visit counts by itself.
func (s *Store) EventFunnel(ctx context.Context, site string, steps []FunnelStep, days int) ([]FunnelResult, error) {
	if len(steps) == 0 {
		return []FunnelResult{}, nil
	}
	args := []any{site, since(days)}
	var q strings.Builder
	q.WriteString(`WITH e AS (SELECT COALESCE('u:' || user_id, 's:' || session_id) AS actor, name, path, at FROM events WHERE site = $1 AND at >= $2)`)
	for i, st := range steps {
		args = append(args, st.Name, st.Path)
		match := fmt.Sprintf(`e.name = $%d AND ($%d = '' OR e.path = $%d)`, len(args)-1, len(args), len(args))
		if i == 0 {
			fmt.Fprintf(&q, `, s0 AS (SELECT e.actor, MIN(e.at) AS at, NULL::timestamptz AS prev FROM e WHERE %s GROUP BY e.actor)`, match)
			continue
		}
		// The same event twice in a row has to happen twice.
		after := ">="
		if st == steps[i-1] {
			after = ">"
		}
		fmt.Fprintf(&q, `, s%d AS (SELECT e.actor, MIN(e.at) AS at, MIN(p.at) AS prev FROM e JOIN s%d p ON p.actor = e.actor WHERE %s AND e.at %s p.at GROUP BY e.actor)`,
			i, i-1, match, after)
	}
	q.WriteString(` SELECT `)
	for i := range steps {
		if i > 0 {
			q.WriteString(", ")
		}
		fmt.Fprintf(&q, `(SELECT COUNT(*) FROM s%d), (SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY EXTRACT(epoch FROM at - prev)) FROM s%d)`, i, i)
	}
	counts := make([]int64, len(steps))
	medians := make([]*float64, len(steps))
	dest := make([]any, 0, 2*len(steps))
	for i := range counts {
		dest = append(dest, &counts[i], &medians[i])
	}
	if err := s.db.QueryRow(ctx, q.String(), args...).Scan(dest...); err != nil {
		return nil, err
	}
	out := make([]FunnelResult, len(steps))
	for i, st := range steps {
		out[i] = FunnelResult{st, counts[i], medians[i]}
	}
	return out, nil
}

type PathCount struct {
	Step  string `json:"step"` // an event name, "pageview /route", or "" for the start or end of a visit
	Count int64  `json:"count"`
}

type EventPaths struct {
	Total  int64       `json:"total"`
	Before []PathCount `json:"before"`
	After  []PathCount `json:"after"`
}

// EventPaths is what happened just before and just after an event, within the
// same visit.
func (s *Store) EventPaths(ctx context.Context, site string, step FunnelStep, days int) (*EventPaths, error) {
	out := &EventPaths{Before: []PathCount{}, After: []PathCount{}}
	rows, err := s.db.Query(ctx, `
		WITH w AS (
		    SELECT name, path,
		           LAG(CASE WHEN name = 'pageview' THEN 'pageview ' || path ELSE name END) OVER v AS prev,
		           LEAD(CASE WHEN name = 'pageview' THEN 'pageview ' || path ELSE name END) OVER v AS next
		      FROM events WHERE site = $1 AND at >= $2 AND session_id IS NOT NULL
		    WINDOW v AS (PARTITION BY session_id ORDER BY at, id)
		), hit AS (SELECT prev, next FROM w WHERE name = $3 AND ($4 = '' OR path = $4))
		SELECT 'before', COALESCE(prev, ''), COUNT(*) FROM hit GROUP BY 2
		UNION ALL
		SELECT 'after', COALESCE(next, ''), COUNT(*) FROM hit GROUP BY 2
		ORDER BY 1, 3 DESC, 2`, site, since(days), step.Name, step.Path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var side string
		var c PathCount
		if err := rows.Scan(&side, &c.Step, &c.Count); err != nil {
			return nil, err
		}
		if side == "before" {
			out.Before = append(out.Before, c)
			out.Total += c.Count
		} else {
			out.After = append(out.After, c)
		}
	}
	return out, rows.Err()
}

type EventPerson struct {
	ID         string    `json:"id"`
	Label      string    `json:"label"`
	Events     int64     `json:"events"`
	Visits     int64     `json:"visits"`
	ActiveDays int64     `json:"activeDays"`
	LastSeen   time.Time `json:"lastSeen"`
}

// EventPeople lists the signed-in people seen in the period, most recent first.
func (s *Store) EventPeople(ctx context.Context, site string, days, limit int) ([]EventPerson, error) {
	rows, err := s.db.Query(ctx, `
		SELECT p.id, p.label, COUNT(*), COUNT(DISTINCT e.session_id), COUNT(DISTINCT (e.at AT TIME ZONE 'UTC')::date), MAX(e.at)
		  FROM events e JOIN people p ON p.site = e.site AND p.id = e.user_id
		 WHERE e.site = $1 AND e.at >= $2 GROUP BY p.site, p.id ORDER BY MAX(e.at) DESC LIMIT $3`, site, since(days), limit)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (EventPerson, error) {
		var p EventPerson
		err := r.Scan(&p.ID, &p.Label, &p.Events, &p.Visits, &p.ActiveDays, &p.LastSeen)
		p.LastSeen = p.LastSeen.UTC()
		return p, err
	})
	if list == nil {
		list = []EventPerson{}
	}
	return list, err
}

type EventVisit struct {
	Session string    `json:"session"`
	User    string    `json:"user"` // "" for a signed-out visit
	Label   string    `json:"label"`
	Device  string    `json:"device"`
	Started time.Time `json:"started"`
	Ended   time.Time `json:"ended"`
	Events  int64     `json:"events"`
	Entry   string    `json:"entry"` // the first route seen
	Source  string    `json:"source"`
}

// EventVisits lists recent visits, signed in or not, newest first.
func (s *Store) EventVisits(ctx context.Context, site string, days, limit int) ([]EventVisit, error) {
	rows, err := s.db.Query(ctx, `
		SELECT e.session_id, COALESCE(MAX(p.id), ''), COALESCE(MAX(p.label), ''), MAX(e.device), MIN(e.at), MAX(e.at), COUNT(*),
		       COALESCE((ARRAY_AGG(e.path ORDER BY e.at, e.id) FILTER (WHERE e.path <> ''))[1], ''), MAX(e.source)
		  FROM events e LEFT JOIN people p ON p.site = e.site AND p.id = e.user_id
		 WHERE e.site = $1 AND e.at >= $2 AND e.session_id IS NOT NULL GROUP BY e.session_id ORDER BY MAX(e.at) DESC LIMIT $3`, site, since(days), limit)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (EventVisit, error) {
		var v EventVisit
		err := r.Scan(&v.Session, &v.User, &v.Label, &v.Device, &v.Started, &v.Ended, &v.Events, &v.Entry, &v.Source)
		v.Started, v.Ended = v.Started.UTC(), v.Ended.UTC()
		return v, err
	})
	if list == nil {
		list = []EventVisit{}
	}
	return list, err
}

type EventRow struct {
	At      time.Time       `json:"at"`
	Session string          `json:"session"`
	Name    string          `json:"name"`
	Path    string          `json:"path"`
	Props   json.RawMessage `json:"props"`
	Device  string          `json:"device"`
}

// EventTimeline is one person's events, or one visit's, newest first. Give
// either user or session.
func (s *Store) EventTimeline(ctx context.Context, site, user, session string, limit int) ([]EventRow, error) {
	where, arg := `session_id = $2`, session
	if user != "" {
		where, arg = `user_id = $2`, user
	}
	rows, err := s.db.Query(ctx, `SELECT at, COALESCE(session_id, ''), name, path, props, device FROM events WHERE site = $1 AND `+where+` ORDER BY at DESC, id DESC LIMIT $3`, site, arg, limit)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (EventRow, error) {
		var e EventRow
		err := r.Scan(&e.At, &e.Session, &e.Name, &e.Path, &e.Props, &e.Device)
		e.At = e.At.UTC()
		return e, err
	})
	if list == nil {
		list = []EventRow{}
	}
	return list, err
}

// RetentionCohort is the people who joined in one week and how many of them did
// anything in each week after.
type RetentionCohort struct {
	Week   string  `json:"week"` // Monday, YYYY-MM-DD
	Size   int64   `json:"size"`
	Active []int64 `json:"active"` // index 0 is the sign-up week
}

// EventRetention follows the last weeks' sign-up cohorts. Someone counts as
// active in a week when they have any event in it. People with tracking off are
// left out.
func (s *Store) EventRetention(ctx context.Context, site string, weeks int) ([]RetentionCohort, error) {
	rows, err := s.db.Query(ctx, `
		WITH c AS (
		    SELECT id, date_trunc('week', joined_at AT TIME ZONE 'UTC')::date AS week FROM people
		     WHERE site = $1 AND tracking AND joined_at AT TIME ZONE 'UTC' >= date_trunc('week', now() AT TIME ZONE 'UTC') - make_interval(weeks => $2 - 1)
		), a AS (
		    SELECT DISTINCT e.user_id, date_trunc('week', e.at AT TIME ZONE 'UTC')::date AS week
		      FROM events e JOIN c ON c.id = e.user_id WHERE e.site = $1
		)
		SELECT to_char(c.week, 'YYYY-MM-DD'), -1, COUNT(*) FROM c GROUP BY 1
		UNION ALL
		SELECT to_char(c.week, 'YYYY-MM-DD'), (a.week - c.week) / 7, COUNT(*) FROM c JOIN a ON a.user_id = c.id WHERE a.week >= c.week GROUP BY 1, 2
		ORDER BY 1, 2`, site, weeks)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RetentionCohort{}
	thisWeek := time.Now().UTC()
	thisWeek = thisWeek.AddDate(0, 0, -((int(thisWeek.Weekday()) + 6) % 7)).Truncate(24 * time.Hour)
	for rows.Next() {
		var week string
		var n int
		var count int64
		if err := rows.Scan(&week, &n, &count); err != nil {
			return nil, err
		}
		if n < 0 {
			start, _ := time.Parse("2006-01-02", week)
			elapsed := int(thisWeek.Sub(start).Hours()/(24*7)) + 1 // weeks that have begun, this one included
			out = append(out, RetentionCohort{Week: week, Size: count, Active: make([]int64, max(elapsed, 1))})
			continue
		}
		if c := &out[len(out)-1]; c.Week == week && n < len(c.Active) {
			c.Active[n] = count
		}
	}
	return out, rows.Err()
}
