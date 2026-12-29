package vehiclepull

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/austeralabs/transitloom/internal/feeds"
	"github.com/austeralabs/transitloom/internal/platform/config"
	"github.com/austeralabs/transitloom/internal/platform/dbtest"
	"github.com/austeralabs/transitloom/internal/platform/ids"
	"github.com/austeralabs/transitloom/internal/realtime"
)

type sourceRepo struct {
	mu                 sync.Mutex
	sources            []feeds.VehicleSource
	path               string
	dbErr, scheduleErr error
}

func (m *sourceRepo) setSources(s ...feeds.VehicleSource) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sources = s
}

func (m *sourceRepo) EnabledVehicleSources(context.Context) ([]feeds.VehicleSource, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sources, m.dbErr
}
func (m *sourceRepo) VehicleSource(_ context.Context, id string) (*feeds.VehicleSource, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dbErr != nil {
		return nil, m.dbErr
	}
	for _, s := range m.sources {
		if s.FeedID == id {
			return &s, nil
		}
	}
	return nil, feeds.ErrNotFound
}
func (m *sourceRepo) SchedulePath(context.Context, string) (string, error) {
	return m.path, m.scheduleErr
}

type fetchFunc func(context.Context, feeds.VehicleSource) ([]byte, error)

func (f fetchFunc) Fetch(ctx context.Context, s feeds.VehicleSource) ([]byte, error) {
	return f(ctx, s)
}

func startRunner(t *testing.T, repo *sourceRepo, client Fetcher) (*Runner, context.CancelFunc) {
	t.Helper()
	r := NewRunner(repo, repo, client, realtime.NewStore(time.Now))
	ctx, cancel := context.WithCancel(t.Context())
	go r.Run(ctx)
	synctest.Wait()
	return r, cancel
}

func TestOneRequestPerFeed(t *testing.T) {
	a, b := publicSource(), publicSource()
	repo := &sourceRepo{sources: []feeds.VehicleSource{a, b}}
	synctest.Test(t, func(t *testing.T) {
		requests := make(chan string, 10)
		release := make(chan struct{})
		client := fetchFunc(func(ctx context.Context, s feeds.VehicleSource) ([]byte, error) {
			requests <- s.FeedID
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return snapshot(), nil
			}
		})
		r, stop := startRunner(t, repo, client)
		defer stop()
		if len(requests) != 1 || <-requests != a.FeedID {
			t.Fatal("expected staggered start")
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if len(requests) != 1 || <-requests != b.FeedID {
			t.Fatal("overlap or starvation")
		}
		if _, err := r.Probe(t.Context(), a); err == nil || err.Error() != "busy" {
			t.Fatalf("overlapping probe: %v", err)
		}
		for range 5 {
			r.Snapshot(a.FeedID, a.Revision)
		}
		if len(requests) != 0 {
			t.Fatal("panel triggered requests")
		}
		stop()
		synctest.Wait()
		if len(r.busy) != 0 {
			t.Fatal("worker survived cancellation")
		}
	})
}

func TestSharedLimit(t *testing.T) {
	var sources []feeds.VehicleSource
	for range 6 {
		sources = append(sources, publicSource())
	}
	synctest.Test(t, func(t *testing.T) {
		started := make(chan string, 10)
		release := make(chan struct{})
		client := fetchFunc(func(ctx context.Context, s feeds.VehicleSource) ([]byte, error) {
			started <- s.FeedID
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return snapshot(), nil
			}
		})
		r, stop := startRunner(t, &sourceRepo{sources: sources[:5]}, client)
		defer stop()
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if len(started) != 4 {
			t.Fatalf("started %d", len(started))
		}
		if _, err := r.Probe(t.Context(), sources[5]); err == nil || err.Error() != "busy" {
			t.Fatalf("probe passed shared limit: %v", err)
		}
		release <- struct{}{}
		synctest.Wait()
		if len(started) != 5 || len(r.busy) != 4 {
			t.Fatal("queued job did not start")
		}
	})
}

func TestProviderBackoff(t *testing.T) {
	source := publicSource()
	repo := &sourceRepo{sources: []feeds.VehicleSource{source}}
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		var failure error = &FetchError{Code: "network"}
		client := fetchFunc(func(context.Context, feeds.VehicleSource) ([]byte, error) {
			calls++
			if failure != nil {
				return nil, failure
			}
			return snapshot(), nil
		})
		r, stop := startRunner(t, repo, client)
		defer stop()
		read := func() Status {
			s, ok := r.Snapshot(source.FeedID, source.Revision)
			if !ok {
				t.Fatal("missing status")
			}
			return s.Status
		}
		advance := func(d time.Duration) {
			t.Helper()
			before := calls
			if got := time.Until(read().NextAttemptAt); got != d {
				t.Fatalf("next in %v want %v", got, d)
			}
			time.Sleep(d)
			synctest.Wait()
			if calls != before+1 {
				t.Fatalf("requests %d -> %d", before, calls)
			}
		}
		failure = &FetchError{Code: "serverError"}
		for _, seconds := range []int{60, 120, 240, 300} {
			advance(time.Duration(seconds) * time.Second)
		}
		failure = nil
		advance(5 * time.Minute)
		if st := read(); st.ErrorCode != "" || st.LastSuccessAt.IsZero() {
			t.Fatalf("not recovered: %+v", st)
		}
		failure = &FetchError{Code: "rateLimited", RetryAt: time.Now().Add(630 * time.Second)}
		advance(30 * time.Second)
		if _, err := r.Probe(t.Context(), source); err == nil || err.Error() != "rateLimited" {
			t.Fatal("ignored Retry-After")
		}
		failure = &FetchError{Code: "unauthorized"}
		advance(10 * time.Minute)
		before := calls
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if calls != before || !read().NextAttemptAt.IsZero() {
			t.Fatal("retried rejected credentials")
		}
		source.Revision = "updated"
		repo.setSources(source)
		failure = &FetchError{Code: "forbidden"}
		r.Apply(source)
		synctest.Wait()
		if calls != before+1 || read().ErrorCode != "forbidden" || !read().NextAttemptAt.IsZero() {
			t.Fatal("new configuration did not retry once")
		}
		repo.setSources()
		time.Sleep(time.Minute)
		synctest.Wait()
		if _, ok := r.Snapshot(source.FeedID, source.Revision); ok {
			t.Fatal("deleted feed still present")
		}
	})
}

func TestDiscardLateResult(t *testing.T) {
	for _, mode := range []string{"remove", "disable", "replace", "database", "release"} {
		t.Run(mode, func(t *testing.T) {
			s := publicSource()
			repo := &sourceRepo{sources: []feeds.VehicleSource{s}}
			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				first := true
				client := fetchFunc(func(ctx context.Context, source feeds.VehicleSource) ([]byte, error) {
					if first {
						first = false
						<-release
						return snapshot(row("late", time.Now())), nil
					}
					return snapshot(row("new", time.Now())), nil
				})
				r, stop := startRunner(t, repo, client)
				defer stop()
				changed := s
				switch mode {
				case "remove":
					r.Remove(s.FeedID)
				case "disable":
					changed.Enabled = false
					repo.setSources(changed)
					r.Apply(changed)
				case "replace":
					changed.Revision = "new"
					repo.setSources(changed)
					r.Apply(changed)
				case "database":
					repo.setSources()
				case "release":
					repo.path = "different.zip"
				}
				close(release)
				synctest.Wait()
				old, ok := r.Snapshot(s.FeedID, s.Revision)
				if len(old.Vehicles) != 0 || (mode != "release" && ok) {
					t.Fatalf("old source returned: %+v", old)
				}
				if mode == "replace" {
					newer, ok := r.Snapshot(s.FeedID, "new")
					if !ok || len(newer.Vehicles) != 1 || newer.Vehicles[0].ID != "new" {
						t.Fatal("replacement not applied")
					}
				}
			})
		})
	}
}

func TestSameAddressSeparateCredentials(t *testing.T) {
	c := credentials(t, keyFile(t, 1, 32))
	var sources []feeds.VehicleSource
	for _, key := range []string{"bus", "tram"} {
		s := publicSource()
		s.AuthKind = feeds.AuthAPIKey
		var err error
		s.SecretCiphertext, err = c.Protect(s.VehicleSourceSettings, key, nil)
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, s)
	}
	client := NewClient(c)
	client.http.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		return response(200, string(snapshot(row(req.Header.Get("X-API-Key"), time.Now())))), nil
	})
	synctest.Test(t, func(t *testing.T) {
		r, stop := startRunner(t, &sourceRepo{sources: sources}, client)
		defer stop()
		time.Sleep(10 * time.Second)
		synctest.Wait()
		for i, id := range []string{"bus", "tram"} {
			got, ok := r.Snapshot(sources[i].FeedID, sources[i].Revision)
			if !ok || len(got.Vehicles) != 1 || got.Vehicles[0].ID != id {
				t.Fatalf("expected %s, got %+v", id, got)
			}
		}
	})
}

func TestScheduleReadFailure(t *testing.T) {
	s := publicSource()
	repo := &sourceRepo{sources: []feeds.VehicleSource{s}, scheduleErr: errors.New("private detail")}
	synctest.Test(t, func(t *testing.T) {
		r, stop := startRunner(t, repo, fetchFunc(func(context.Context, feeds.VehicleSource) ([]byte, error) {
			return snapshot(row("unmatched", time.Now())), nil
		}))
		defer stop()
		snap, _ := r.Snapshot(s.FeedID, s.Revision)
		if snap.Status.ErrorCode != "scheduleUnavailable" || len(snap.Vehicles) != 0 {
			t.Fatalf("schedule error lost: %+v", snap)
		}
	})
}

func TestSavedSourceDeletedDuringFetch(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	pool := dbtest.New(t, feeds.Migrations())
	m := feeds.New(pool, config.Config{})
	creds := credentials(t, keyFile(t, 9, 32))
	m.VehicleSecrets = creds
	f, err := m.Create(ctx, ids.New(), "bus")
	if err != nil {
		t.Fatal(err)
	}
	in := feeds.VehicleSourceChange{VehicleSourceSettings: settings(), Secret: "test-bus"}
	in.FeedID = f.ID
	s, err := m.SaveVehicleSource(ctx, in, "")
	if err != nil {
		t.Fatal(err)
	}
	client := NewClient(creds)
	client.http.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") != "Bearer test-bus" {
			t.Error("missing stored credential")
		}
		if err := m.Delete(ctx, f.ID); err != nil {
			t.Error(err)
		}
		return response(200, string(snapshot(row("late", time.Now())))), nil
	})
	r := NewRunner(m, &sourceRepo{}, client, realtime.NewStore(time.Now))
	r.reconcile(ctx)
	if _, ok := r.Snapshot(f.ID, s.Revision); !ok {
		t.Fatal("stored source not loaded")
	}
	r.dispatch(ctx)
	r.workers.Wait()
	if _, ok := r.Snapshot(f.ID, s.Revision); ok {
		t.Fatal("accepted deleted source")
	}
}
