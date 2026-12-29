package vehiclepull

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/austeralabs/transitloom/internal/feeds"
	"github.com/austeralabs/transitloom/internal/realtime"
)

const maxConcurrent = 4

type Sources interface {
	EnabledVehicleSources(context.Context) ([]feeds.VehicleSource, error)
	VehicleSource(context.Context, string) (*feeds.VehicleSource, error)
}

type Schedules interface {
	SchedulePath(context.Context, string) (string, error)
}

type Fetcher interface {
	Fetch(context.Context, feeds.VehicleSource) ([]byte, error)
}

type job struct {
	source  feeds.VehicleSource
	status  Status
	list    fleetList
	backoff time.Duration
	retryAt time.Time
}

// fleetList is a successful list with the schedule its trips come from.
type fleetList struct {
	positions    []realtime.Vehicle
	schedulePath string
}

// Runner owns the private fleet for a single serving process.
type Runner struct {
	sources   Sources
	schedules Schedules
	client    Fetcher
	matcher   Matcher

	mu      sync.Mutex
	jobs    map[string]*job
	busy    map[string]context.CancelFunc
	changes uint64
	stopped bool
	workers sync.WaitGroup
	wake    chan struct{}
}

func NewRunner(sources Sources, schedules Schedules, client Fetcher, matcher Matcher) *Runner {
	return &Runner{sources: sources, schedules: schedules, client: client, matcher: matcher,
		jobs: make(map[string]*job), busy: make(map[string]context.CancelFunc), wake: make(chan struct{}, 1)}
}

func (r *Runner) notify() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Apply follows a committed settings change. A canceled worker keeps its slot until it exits.
func (r *Runner) Apply(source feeds.VehicleSource) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.changes++
	r.replace(source, time.Now())
	r.notify()
}

func (r *Runner) Remove(feedID string) {
	r.Apply(feeds.VehicleSource{VehicleSourceSettings: feeds.VehicleSourceSettings{FeedID: feedID}})
}

func (r *Runner) replace(s feeds.VehicleSource, next time.Time) {
	id := s.FeedID
	if old := r.jobs[id]; old != nil && s.Enabled && old.source.Revision == s.Revision {
		return
	}
	if cancel := r.busy[id]; cancel != nil {
		cancel()
	}
	if !s.Enabled {
		delete(r.jobs, id)
		return
	}
	r.jobs[id] = &job{source: s, status: Status{Revision: s.Revision, NextAttemptAt: next}}
}

// Reconcile also covers feed deletion by cascade. Ignore a scan overtaken by an explicit change.
func (r *Runner) reconcile(ctx context.Context) {
	r.mu.Lock()
	version := r.changes
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	list, err := r.sources.EnabledVehicleSources(ctx)
	if err != nil {
		if ctx.Err() != context.Canceled {
			slog.Warn("could not refresh vehicle source settings")
		}
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if version != r.changes || ctx.Err() != nil {
		return
	}
	seen := make(map[string]bool, len(list))
	start := time.Now()
	for i, s := range list {
		seen[s.FeedID] = true
		r.replace(s, start.Add(time.Duration(i%15)*time.Second))
	}
	for id := range r.jobs {
		if !seen[id] {
			r.replace(feeds.VehicleSource{VehicleSourceSettings: feeds.VehicleSourceSettings{FeedID: id}}, start)
		}
	}
}

// Run loads enabled sources on startup and drains all requests before returning.
func (r *Runner) Run(ctx context.Context) {
	r.reconcile(ctx)
	refresh := time.NewTicker(30 * time.Second)
	defer refresh.Stop()
	timer := time.NewTimer(0)
	defer timer.Stop()
	for ctx.Err() == nil {
		timer.Reset(r.dispatch(ctx))
		select {
		case <-ctx.Done():
		case <-refresh.C:
			r.reconcile(ctx)
		case <-r.wake:
		case <-timer.C:
		}
	}
	r.mu.Lock()
	r.stopped = true
	for _, cancel := range r.busy {
		cancel()
	}
	r.mu.Unlock()
	r.workers.Wait()
}

// Pick the oldest due job first. Queued feeds consume no goroutines or HTTP slots.
func (r *Runner) dispatch(ctx context.Context) time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	for len(r.busy) < maxConcurrent && ctx.Err() == nil {
		var due *job
		for id, j := range r.jobs {
			at := j.status.NextAttemptAt
			if r.busy[id] == nil && !at.IsZero() && (due == nil || at.Before(due.status.NextAttemptAt)) {
				due = j
			}
		}
		if due == nil {
			break
		}
		if wait := time.Until(due.status.NextAttemptAt); wait > 0 {
			return wait
		}
		due.status.LastAttemptAt = time.Now()
		due.status.NextAttemptAt = time.Time{}
		work := r.reserve(ctx, due.source.FeedID)
		go r.poll(work, due)
	}
	return 30 * time.Second
}

// reserve runs under mu and is shared with manual connection tests.
func (r *Runner) reserve(ctx context.Context, id string) context.Context {
	work, cancel := context.WithCancel(ctx)
	r.busy[id] = cancel
	r.workers.Add(1)
	return work
}

func (r *Runner) release(id string) {
	r.mu.Lock()
	r.busy[id]()
	delete(r.busy, id)
	r.mu.Unlock()
	r.workers.Done()
	r.notify()
}

func (r *Runner) Probe(ctx context.Context, s feeds.VehicleSource) (Report, error) {
	r.mu.Lock()
	if r.stopped || r.busy[s.FeedID] != nil || len(r.busy) >= maxConcurrent {
		r.mu.Unlock()
		return Report{}, &FetchError{Code: "busy"}
	}
	if j := r.jobs[s.FeedID]; j != nil && j.source.URL == s.URL && time.Now().Before(j.retryAt) {
		err := &FetchError{Code: "rateLimited", RetryAt: j.retryAt}
		r.mu.Unlock()
		return Report{}, err
	}
	ctx = r.reserve(ctx, s.FeedID)
	r.mu.Unlock()
	defer r.release(s.FeedID)
	_, report, err := r.collect(ctx, s, fleetList{})
	if err != nil && ctx.Err() == nil {
		return report, classify(err)
	}
	return report, err
}

// collect fetches, matches and merges one list. Decisions in last count only for the schedule they were made against.
func (r *Runner) collect(ctx context.Context, s feeds.VehicleSource, last fleetList) (fleetList, Report, error) {
	path, err := r.schedules.SchedulePath(ctx, s.FeedID)
	if err != nil {
		return fleetList{}, Report{}, &FetchError{Code: "scheduleUnavailable"}
	}
	if last.schedulePath != path {
		last = fleetList{}
	}
	report := Report{HasSchedule: path != ""}
	body, err := r.client.Fetch(ctx, s)
	if err != nil {
		return fleetList{}, report, err
	}
	previous := make(map[string]realtime.Vehicle, len(last.positions))
	for _, v := range last.positions {
		previous[v.ID] = v
	}
	positions, stats, err := PrepareFleetSnapshot(ctx, r.matcher, path, body, time.Now(), previous)
	report.Stats = stats
	if err != nil {
		return fleetList{}, report, err
	}
	current, err := r.schedules.SchedulePath(ctx, s.FeedID)
	if err != nil {
		return fleetList{}, report, &FetchError{Code: "scheduleUnavailable"}
	}
	if current != path {
		return fleetList{}, report, &FetchError{Code: "scheduleChanged"}
	}
	positions = mergePositions(last.positions, positions, time.Now())
	report.Stats.CountDecisions(positions)
	return fleetList{positions, path}, report, nil
}

// Check both before sending credentials and before accepting results, including after a cascade delete.
func (r *Runner) checkSource(ctx context.Context, j *job) error {
	current, err := r.sources.VehicleSource(ctx, j.source.FeedID)
	if err != nil && !errors.Is(err, feeds.ErrNotFound) {
		return &FetchError{Code: "sourceUnavailable"}
	}
	if current != nil && current.Enabled && current.Revision == j.source.Revision && current.FeedID == j.source.FeedID {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.jobs[j.source.FeedID] == j && ctx.Err() == nil {
		r.changes++
		delete(r.jobs, j.source.FeedID)
		if current != nil && current.FeedID == j.source.FeedID {
			r.replace(*current, time.Now())
		}
	}
	return context.Canceled
}

func (r *Runner) poll(ctx context.Context, j *job) {
	id := j.source.FeedID
	defer r.release(id)
	var list fleetList
	var report Report
	err := r.checkSource(ctx, j)
	if err == nil {
		list, report, err = r.collect(ctx, j.source, j.list)
	}
	if err == nil {
		err = r.checkSource(ctx, j)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.jobs[id] != j || ctx.Err() != nil {
		return
	}
	at := time.Now()
	if err == nil {
		j.list = list
		j.status.LastSuccessAt = at
		j.status.Report = report
		j.status.ErrorCode = ""
		j.backoff = 0
		j.retryAt = time.Time{}
		j.status.NextAttemptAt = j.status.LastAttemptAt.Add(time.Duration(j.source.IntervalSeconds) * time.Second)
		return
	}
	j.failed(at, report, classify(err))
}

func classify(err error) *FetchError {
	var failure *FetchError
	switch {
	case errors.As(err, &failure):
		return failure
	case errors.Is(err, ErrNoCurrentPositions):
		return &FetchError{Code: "noCurrentPositions"}
	case errors.Is(err, ErrSnapshotTooLarge):
		return &FetchError{Code: "tooLarge"}
	case errors.Is(err, ErrInvalidSnapshot):
		return &FetchError{Code: "invalidSnapshot"}
	default:
		return &FetchError{Code: "invalidResponse"}
	}
}

func (j *job) failed(at time.Time, report Report, failure *FetchError) {
	j.status.Report = report
	j.status.ErrorCode = failure.Code
	j.retryAt = failure.RetryAt
	interval := time.Duration(j.source.IntervalSeconds) * time.Second
	switch failure.Code {
	case "unauthorized", "forbidden", "credentialUnavailable", "invalidSource":
		j.status.NextAttemptAt = time.Time{}
		return
	case "network", "timeout", "serverError", "rateLimited", "sourceUnavailable", "scheduleUnavailable":
		j.backoff = min(5*time.Minute, 2*max(interval, j.backoff))
		interval = j.backoff
	default:
		j.backoff = 0
	}
	j.status.NextAttemptAt = at.Add(interval)
	if j.retryAt.After(j.status.NextAttemptAt) {
		j.status.NextAttemptAt = j.retryAt
	}
}
