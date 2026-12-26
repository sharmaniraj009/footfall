// Package store keeps events and people in Postgres.
package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema/*.sql
var schema embed.FS

var ErrNotFound = errors.New("not found")

type Store struct{ db *pgxpool.Pool }

// Open connects and brings the schema up to date.
func Open(ctx context.Context, url string) (*Store, error) {
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	s := &Store{db}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("database: %w", err)
	}
	return s, nil
}

func (s *Store) Close()                         { s.db.Close() }
func (s *Store) Ping(ctx context.Context) error { return s.db.Ping(ctx) }

func (s *Store) migrate(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// Two servers starting together take turns.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7305417)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS footfall_schema (file TEXT PRIMARY KEY)`); err != nil {
			return err
		}
		files, err := fs.Glob(schema, "schema/*.sql") // sorted by name
		if err != nil {
			return err
		}
		for _, f := range files {
			tag, err := tx.Exec(ctx, `INSERT INTO footfall_schema VALUES ($1) ON CONFLICT DO NOTHING`, f)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				continue
			}
			sql, _ := schema.ReadFile(f)
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("%s: %w", f, err)
			}
		}
		return nil
	})
}

// Event is one thing someone did. It has been checked against the site's
// config before it gets here (internal/ingest).
type Event struct {
	Site     string
	At       time.Time
	User     string // "" while signed out
	Session  string // "" for events sent by a server
	Name     string // "" only ties Session to User
	Path     string
	Props    map[string]any
	Device   string
	Source   string
	Campaign string
}

// AddEvents stores a batch. Events of people with tracking off are skipped.
// When a visit that began signed out turns out to be someone's, its earlier
// events are given to them, so a sign-up reads as one story.
//
// If Postgres rejects a row because of the row itself, the rest are stored
// and that one is dropped, so it can't hold everything back on each retry.
func (s *Store) AddEvents(ctx context.Context, events []Event) error {
	if len(events) == 0 {
		return nil
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return addSplit(ctx, tx, events) })
}

// addSplit narrows a failing batch down to the rows at fault, each part in a savepoint.
func addSplit(ctx context.Context, tx pgx.Tx, events []Event) error {
	err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error { return sp.SendBatch(ctx, queue(events)).Close() })
	if !badData(err) {
		return err
	}
	if len(events) == 1 {
		slog.Error("dropped an event the database can't store", "site", events[0].Site, "event", events[0].Name, "err", err)
		return nil
	}
	half := len(events) / 2
	if err := addSplit(ctx, tx, events[:half]); err != nil {
		return err
	}
	return addSplit(ctx, tx, events[half:])
}

func queue(events []Event) *pgx.Batch {
	b := &pgx.Batch{}
	type person struct{ site, user string }
	type visit struct{ site, user, session string }
	people, visits := map[person]bool{}, map[visit]bool{}
	for _, e := range events {
		if e.User != "" {
			if p := (person{e.Site, e.User}); !people[p] {
				people[p] = true
				b.Queue(`INSERT INTO people (site, id, joined_at) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, e.Site, e.User, e.At)
			}
			if e.Session != "" {
				visits[visit{e.Site, e.User, e.Session}] = true
			}
		}
		if e.Name == "" {
			continue
		}
		props := e.Props
		if props == nil {
			props = map[string]any{}
		}
		b.Queue(`INSERT INTO events (site, at, user_id, session_id, name, path, props, device, source, campaign)
			SELECT $1, $2, $3::text, $4, $5, $6, $7, $8, $9, $10
			 WHERE $3::text IS NULL OR EXISTS (SELECT 1 FROM people WHERE site = $1 AND id = $3::text AND tracking)`,
			e.Site, e.At, null(e.User), null(e.Session), e.Name, e.Path, props, e.Device, e.Source, e.Campaign)
	}
	for v := range visits {
		b.Queue(`UPDATE events SET user_id = $2
			  WHERE site = $1 AND session_id = $3 AND user_id IS NULL
			    AND EXISTS (SELECT 1 FROM people WHERE site = $1 AND id = $2 AND tracking)`, v.site, v.user, v.session)
	}
	return b
}

func null(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// badData reports an error caused by the row itself, which retrying can't fix.
func badData(err error) bool {
	var pe *pgconn.PgError
	if !errors.As(err, &pe) || len(pe.Code) < 2 {
		return false
	}
	switch pe.Code[:2] {
	case "22", "23", "54":
		return true
	}
	return false
}

/* ---------------- people ---------------- */

type Person struct {
	ID       string    `json:"id"`
	Label    string    `json:"label"`
	JoinedAt time.Time `json:"joinedAt"`
	Tracking bool      `json:"tracking"`
}

// PersonChange holds what to set; nil fields stay as they are.
type PersonChange struct {
	Label    *string    `json:"label"`
	JoinedAt *time.Time `json:"joinedAt"`
	Tracking *bool      `json:"tracking"`
}

// SetPerson creates or changes a person. Turning tracking off deletes what was stored.
func (s *Store) SetPerson(ctx context.Context, site, id string, c PersonChange) (*Person, error) {
	p := &Person{ID: id}
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO people (site, id, label, joined_at, tracking)
			VALUES ($1, $2, COALESCE($3, ''), COALESCE($4, now()), COALESCE($5, true))
			ON CONFLICT (site, id) DO UPDATE SET
			    label = COALESCE($3, people.label), joined_at = COALESCE($4, people.joined_at), tracking = COALESCE($5, people.tracking)
			RETURNING label, joined_at, tracking`, site, id, c.Label, c.JoinedAt, c.Tracking).
			Scan(&p.Label, &p.JoinedAt, &p.Tracking); err != nil {
			return err
		}
		if !p.Tracking {
			_, err := tx.Exec(ctx, `DELETE FROM events WHERE site = $1 AND user_id = $2`, site, id)
			return err
		}
		return nil
	})
	p.JoinedAt = p.JoinedAt.UTC()
	return p, err
}

func (s *Store) Person(ctx context.Context, site, id string) (*Person, error) {
	p := &Person{ID: id}
	err := s.db.QueryRow(ctx, `SELECT label, joined_at, tracking FROM people WHERE site = $1 AND id = $2`, site, id).
		Scan(&p.Label, &p.JoinedAt, &p.Tracking)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	p.JoinedAt = p.JoinedAt.UTC()
	return p, err
}

// DeletePerson removes someone and every event of theirs.
func (s *Store) DeletePerson(ctx context.Context, site, id string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM people WHERE site = $1 AND id = $2`, site, id)
	return err
}

// Purge deletes events older than days, then people nothing is left of. People
// who turned tracking off stay, so that stays off.
func (s *Store) Purge(ctx context.Context, days int) (int64, error) {
	tag, err := s.db.Exec(ctx, `DELETE FROM events WHERE at < now() - make_interval(days => $1)`, days)
	if err != nil {
		return 0, err
	}
	_, err = s.db.Exec(ctx, `DELETE FROM people p WHERE tracking AND joined_at < now() - make_interval(days => $1)
		AND NOT EXISTS (SELECT 1 FROM events e WHERE e.site = p.site AND e.user_id = p.id)`, days)
	return tag.RowsAffected(), err
}
