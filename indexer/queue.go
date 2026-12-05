package main

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// projectQueue runs per-project syncs triggered by hooks (GIT-10, ADR-6).
//
//   - Idempotent: enqueuing a project that is already waiting is a no-op (events coalesce).
//   - No concurrent sync of the same project: an event for a project that is running marks it
//     dirty, and it runs once more after the current run ends (so the newest state wins).
//   - Retries with exponential backoff (retryBase, doubled per attempt, capped at retryMax), up
//     to maxAttempts; then it gives up and leaves the project to the next full resync.
type projectQueue struct {
	sync        func(ctx context.Context, id int) error
	workers     int
	retryBase   time.Duration
	retryMax    time.Duration
	maxAttempts int
	log         *slog.Logger

	mu       sync.Mutex
	cond     *sync.Cond
	fifo     []int
	items    map[int]*queueItem
	running  int
	closed   bool
	counters map[string]int64
	wg       sync.WaitGroup
}

type queueItem struct {
	queued   bool // in fifo
	running  bool
	dirty    bool // new event while running
	retrying bool // waiting for a backoff timer
	attempt  int  // failed attempts so far
	timer    *time.Timer
}

func newProjectQueue(syncFn func(context.Context, int) error, workers int, log *slog.Logger) *projectQueue {
	q := &projectQueue{
		sync: syncFn, workers: max(workers, 1),
		retryBase: 2 * time.Second, retryMax: 5 * time.Minute, maxAttempts: 8,
		log: log, items: map[int]*queueItem{}, counters: map[string]int64{},
	}
	q.cond = sync.NewCond(&q.mu)
	return q
}

// Start launches the workers; they stop when ctx ends.
func (q *projectQueue) Start(ctx context.Context) {
	for range q.workers {
		q.wg.Add(1)
		go q.worker(ctx)
	}
	go func() {
		<-ctx.Done()
		q.mu.Lock()
		q.closed = true
		for _, it := range q.items {
			if it.timer != nil {
				it.timer.Stop()
			}
		}
		q.cond.Broadcast()
		q.mu.Unlock()
	}()
}

// Enqueue asks for a sync of project id. It never blocks.
func (q *projectQueue) Enqueue(id int) (state string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.counters["enqueued"]++
	it := q.items[id]
	switch {
	case it == nil:
		q.items[id] = &queueItem{queued: true}
		q.push(id)
		return "queued"
	case it.running:
		it.dirty = true
		q.counters["coalesced"]++
		return "queued_after_running"
	case it.retrying:
		// A fresh event: try now instead of waiting out the backoff; keep the attempt count.
		it.timer.Stop()
		it.retrying, it.timer, it.queued = false, nil, true
		q.push(id)
		return "queued"
	default: // already queued
		q.counters["coalesced"]++
		return "already_queued"
	}
}

func (q *projectQueue) push(id int) {
	q.fifo = append(q.fifo, id)
	q.cond.Signal()
}

func (q *projectQueue) worker(ctx context.Context) {
	defer q.wg.Done()
	for {
		q.mu.Lock()
		for len(q.fifo) == 0 && !q.closed {
			q.cond.Wait()
		}
		if q.closed {
			q.mu.Unlock()
			return
		}
		id := q.fifo[0]
		q.fifo = q.fifo[1:]
		it := q.items[id]
		it.queued, it.running = false, true
		q.running++
		q.mu.Unlock()

		err := q.sync(ctx, id)

		q.mu.Lock()
		q.running--
		it.running = false
		switch {
		case err == nil:
			q.counters["synced"]++
			it.attempt = 0
		case ctx.Err() != nil:
			q.mu.Unlock()
			return
		default:
			q.counters["failed"]++
			it.attempt++
		}
		switch {
		case it.dirty: // a newer event arrived: run again now
			it.dirty, it.queued = false, true
			q.push(id)
		case err == nil:
			delete(q.items, id)
		case it.attempt >= q.maxAttempts:
			q.counters["gave_up"]++
			delete(q.items, id)
			q.log.Error("hook sync: giving up; the next full resync will retry", "project_id", id,
				"attempts", it.attempt, "err", err)
		default:
			d := q.backoff(it.attempt)
			q.counters["retries"]++
			q.log.Warn("hook sync failed; retrying", "project_id", id, "attempt", it.attempt,
				"retry_in", d.String(), "err", err)
			it.retrying = true
			it.timer = time.AfterFunc(d, func() { q.retry(id, it) })
		}
		q.mu.Unlock()
	}
}

func (q *projectQueue) retry(id int, it *queueItem) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || q.items[id] != it || !it.retrying {
		return // superseded by an Enqueue
	}
	it.retrying, it.timer, it.queued = false, nil, true
	q.push(id)
}

// backoff returns the delay before retry number attempt (1-based).
func (q *projectQueue) backoff(attempt int) time.Duration {
	d := q.retryBase
	for i := 1; i < attempt && d < q.retryMax; i++ {
		d *= 2
	}
	return min(d, q.retryMax)
}

// QueueStatus is the queue snapshot in /status.
type QueueStatus struct {
	Queued   int              `json:"queued"`
	Running  int              `json:"running"`
	Retrying int              `json:"retrying"`
	Counters map[string]int64 `json:"counters"`
}

func (q *projectQueue) Status() QueueStatus {
	q.mu.Lock()
	defer q.mu.Unlock()
	st := QueueStatus{Queued: len(q.fifo), Running: q.running, Counters: map[string]int64{}}
	for _, it := range q.items {
		if it.retrying {
			st.Retrying++
		}
	}
	for k, v := range q.counters {
		st.Counters[k] = v
	}
	return st
}

// Idle reports whether nothing is queued, running or waiting for a retry (tests).
func (q *projectQueue) Idle() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items) == 0
}
