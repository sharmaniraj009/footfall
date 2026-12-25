package ingest

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"footfall/internal/store"
)

const (
	flushEvery = 5 * time.Second
	// maxQueued caps the events held in memory, so a database outage can't grow
	// it without limit. Past it, new events are dropped.
	maxQueued = 20000
)

// Recorder queues events in memory and writes them in batches, so recording
// costs a request no database round trip.
type Recorder struct {
	st *store.Store

	mu      sync.Mutex
	queued  []store.Event
	dropped int

	flushing sync.Mutex // one flush at a time: when Flush returns, all queued before it is written
}

func NewRecorder(st *store.Store) *Recorder { return &Recorder{st: st} }

func (r *Recorder) Add(events ...store.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if room := maxQueued - len(r.queued); room < len(events) {
		r.dropped += len(events) - room
		events = events[:room]
	}
	r.queued = append(r.queued, events...)
}

// Flush writes everything queued. On failure it is kept for the next one.
func (r *Recorder) Flush(ctx context.Context) error {
	r.flushing.Lock()
	defer r.flushing.Unlock()
	r.mu.Lock()
	events, dropped := r.queued, r.dropped
	r.queued, r.dropped = nil, 0
	r.mu.Unlock()
	if dropped > 0 {
		slog.Error("events dropped: the queue was full", "count", dropped)
	}
	err := r.st.AddEvents(ctx, events)
	if err != nil {
		r.mu.Lock()
		later := r.queued
		r.queued = events
		if room := maxQueued - len(events); room < len(later) {
			r.dropped += len(later) - room
			later = later[:room]
		}
		r.queued = append(r.queued, later...)
		r.mu.Unlock()
	}
	return err
}

// Run flushes on a timer until ctx ends, then once more so nothing is lost on shutdown.
func (r *Recorder) Run(ctx context.Context) {
	t := time.NewTicker(flushEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			last, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := r.Flush(last); err != nil {
				slog.Error("final write of events", "err", err)
			}
			return
		case <-t.C:
			if err := r.Flush(ctx); err != nil {
				slog.Warn("write events", "err", err)
			}
		}
	}
}
