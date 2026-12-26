package store

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// LandingCount is visits, and how many of them reached the goal.
type LandingCount struct {
	Name    string `json:"name"`
	Visits  int64  `json:"visits"`
	Reached int64  `json:"reached"`
}

type ClickCount struct {
	Name   string `json:"name"` // the text on the link or button
	Visits int64  `json:"visits"`
	Times  int64  `json:"times"`
}

type ScrollCount struct {
	Depth  int   `json:"depth"` // percent of the page
	Visits int64 `json:"visits"`
}

// Landing is everything on a lite site's one screen.
type Landing struct {
	Days      int            `json:"days"`
	Totals    LandingCount   `json:"totals"`
	Previous  LandingCount   `json:"previous"` // the same length of time just before
	Daily     []LandingCount `json:"daily"`    // Name is the day
	Sources   []LandingCount `json:"sources"`
	Campaigns []LandingCount `json:"campaigns"`
	Devices   []LandingCount `json:"devices"`
	Clicks    []ClickCount   `json:"clicks"`
	Scroll    []ScrollCount  `json:"scroll"`
}

// visitsCTE has one row per visit. The client's values aren't checked for this
// kind of site, so a depth counts only when it is a number.
const visitsCTE = `WITH v AS (
	SELECT session_id, MIN(at) AS at, COALESCE(NULLIF(MAX(source), ''), 'unknown') AS source, MAX(campaign) AS campaign,
	       COALESCE(MAX(device) FILTER (WHERE device <> 'server'), 'unknown') AS device,
	       COALESCE(BOOL_OR(name = $4), false) AS reached,
	       COALESCE(MAX(CASE WHEN name = 'scroll' AND jsonb_typeof(props->'depth') = 'number' THEN (props->>'depth')::numeric END), 0) AS depth
	  FROM events WHERE site = $1 AND at >= $2 AND at < $3 AND session_id IS NOT NULL GROUP BY session_id
) `

func (s *Store) Landing(ctx context.Context, site, goal string, days int) (*Landing, error) {
	out := &Landing{Days: days}
	from, to := since(days), time.Now().UTC().Add(time.Hour)
	const counts = `COUNT(*), COUNT(*) FILTER (WHERE reached)`

	if err := s.db.QueryRow(ctx, visitsCTE+`SELECT `+counts+` FROM v`, site, from, to, goal).
		Scan(&out.Totals.Visits, &out.Totals.Reached); err != nil {
		return nil, err
	}
	if err := s.db.QueryRow(ctx, visitsCTE+`SELECT `+counts+` FROM v`, site, since(2*days), from, goal).
		Scan(&out.Previous.Visits, &out.Previous.Reached); err != nil {
		return nil, err
	}
	for _, g := range []struct {
		into       *[]LandingCount
		key, order string
	}{
		{&out.Daily, `to_char(at AT TIME ZONE 'UTC', 'YYYY-MM-DD')`, `1`},
		{&out.Sources, `source`, `2 DESC, 1`},
		{&out.Campaigns, `campaign`, `2 DESC, 1`},
		{&out.Devices, `device`, `2 DESC, 1`},
	} {
		rows, err := s.db.Query(ctx, visitsCTE+`SELECT `+g.key+`, `+counts+` FROM v GROUP BY 1 ORDER BY `+g.order, site, from, to, goal)
		if err != nil {
			return nil, err
		}
		if *g.into, err = pgx.CollectRows(rows, pgx.RowToStructByPos[LandingCount]); err != nil {
			return nil, err
		}
	}
	// Visits without a campaign say nothing here.
	out.Campaigns = slices.DeleteFunc(out.Campaigns, func(c LandingCount) bool { return c.Name == "" })
	rows, err := s.db.Query(ctx, `SELECT props->>'on', COUNT(DISTINCT session_id), COUNT(*) FROM events
		WHERE site = $1 AND at >= $2 AND name = 'click' AND props->>'on' IS NOT NULL
		GROUP BY 1 ORDER BY 2 DESC, 3 DESC, 1 LIMIT 20`, site, from)
	if err != nil {
		return nil, err
	}
	if out.Clicks, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ClickCount]); err != nil {
		return nil, err
	}
	rows, err = s.db.Query(ctx, visitsCTE+`SELECT d, (SELECT COUNT(*) FROM v WHERE depth >= d) FROM unnest(ARRAY[25, 50, 75, 100]) d ORDER BY d`, site, from, to, goal)
	if err != nil {
		return nil, err
	}
	out.Scroll, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ScrollCount])
	return out, err
}
