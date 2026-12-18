//go:build pilot

package vehiclepull

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/austeralabs/transitloom/internal/realtime"
)

// Only the pilot build routes the reserved documentation address to the local TLS server.
func PilotClient(server *httptest.Server, credentials *Credentials) *Client {
	c := NewClient(credentials)
	c.http.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "203.0.113.7" {
			return nil, fmt.Errorf("unexpected pilot host")
		}
		local := req.Clone(req.Context())
		local.URL.Host = server.Listener.Addr().String()
		return server.Client().Transport.RoundTrip(local)
	})
	return c
}

// Run two due jobs together without a 15-second sleep between load samples. Run is not started here.
func (r *Runner) PilotRound(ctx context.Context) {
	r.mu.Lock()
	for _, j := range r.jobs {
		j.status.NextAttemptAt = time.Now()
	}
	r.mu.Unlock()
	r.dispatch(ctx)
	r.workers.Wait()
}

func PilotP95(samples []time.Duration) time.Duration {
	ordered := slices.Clone(samples)
	slices.Sort(ordered)
	return ordered[(len(ordered)*95-1)/100]
}

func pilotBody(n int, epoch time.Time, lag time.Duration) string {
	rows := make([]string, n)
	for i := range rows {
		// Ten-second device clock, with reports staggered over the ten phases.
		phase := epoch.Add(-time.Duration((i+3)%10) * time.Second)
		at := phase.Add(time.Since(phase).Truncate(10 * time.Second)).Add(-lag)
		rows[i] = row(fmt.Sprintf("v%d", i), at)
	}
	return string(snapshot(rows...))
}

func TestPilotFreshness(t *testing.T) {
	for _, n := range []int{1, 500, 2000} {
		for _, interval := range []int{15, 30, 60} {
			for _, phase := range []int{1, 7, 14} {
				t.Run(fmt.Sprintf("%d/%ds/%d", n, interval, phase), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						measureAge(t, n, interval, phase)
					})
				})
			}
		}
	}
}

func measureAge(t *testing.T, n, interval, phase int) {
	source := publicSource()
	source.IntervalSeconds = interval
	repo := &sourceRepo{}
	repo.setSources(source)
	client := NewClient(&Credentials{})
	start := time.Now()
	calls := 0
	client.http.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		data := pilotBody(n, start, 0)
		time.Sleep(200 * time.Millisecond)
		return response(200, data), nil
	})
	r, stop := startRunner(t, repo, client)
	defer stop()
	var ages []time.Duration
	fresh := 0
	for k := 0; k < 120; k++ {
		time.Sleep(time.Until(start.Add(time.Duration(phase+15*k) * time.Second)))
		synctest.Wait()
		snap, ok := r.Snapshot(source.FeedID, source.Revision)
		if !ok || snap.Status.ErrorCode != "" || len(snap.Vehicles) != n {
			t.Fatalf("check %d size=%d error=%q", k, len(snap.Vehicles), snap.Status.ErrorCode)
		}
		for _, v := range snap.Vehicles {
			age := snap.AsOf.Sub(v.Timestamp)
			ages = append(ages, age)
			if age >= 0 && age <= 45*time.Second {
				fresh++
			}
		}
	}
	t.Logf("age n=%d interval=%d phase=%d calls=%d fresh=%d/%d p95=%v max=%v", n, interval, phase, calls, fresh, n*120, PilotP95(ages), slices.Max(ages))
	if calls != 1800/interval || (interval <= 30 && fresh != 120*n) {
		t.Fatal("unexpected cadence or missing fresh reports")
	}
}

func TestPilotOutage(t *testing.T) {
	for _, n := range []int{1, 500, 2000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				source := publicSource()
				source.IntervalSeconds = 15
				repo := &sourceRepo{}
				repo.setSources(source)
				client := NewClient(&Credentials{})
				start := time.Now()
				var calls atomic.Int64
				client.http.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
					switch calls.Add(1) {
					case 2, 3, 4, 5:
						return response(503, ""), nil
					case 7:
						res := response(429, "")
						res.Header.Set("Retry-After", "75")
						return res, nil
					case 9:
						<-req.Context().Done()
						return nil, req.Context().Err()
					case 11:
						return response(200, pilotBody(n, start, 6*time.Minute)), nil
					case 13:
						return response(200, string(snapshot())), nil
					}
					return response(200, pilotBody(n, start, 0)), nil
				})
				r, stop := startRunner(t, repo, client)
				defer stop()
				check := func(seconds, count, size int, code string) {
					t.Helper()
					time.Sleep(time.Until(start.Add(time.Duration(seconds) * time.Second)))
					synctest.Wait()
					s, ok := r.Snapshot(source.FeedID, source.Revision)
					if !ok || s.Status.ErrorCode != code || calls.Load() != int64(count) || len(s.Vehicles) != size {
						t.Fatalf("at %d: calls=%d vehicles=%d error=%q", seconds, calls.Load(), len(s.Vehicles), s.Status.ErrorCode)
					}
				}
				check(0, 1, n, "")
				check(15, 2, n, "serverError")
				check(45, 3, n, "serverError")
				check(105, 4, n, "serverError")
				check(225, 5, n, "serverError")
				check(291, 5, n, "serverError")
				check(301, 5, 0, "serverError")
				check(464, 5, 0, "serverError")
				check(465, 6, n, "")
				check(480, 7, n, "rateLimited")
				check(554, 7, n, "rateLimited")
				check(555, 8, n, "")
				check(580, 9, n, "timeout")
				check(610, 10, n, "")
				check(625, 11, n, "noCurrentPositions")
				check(640, 12, n, "")
				check(655, 13, 0, "")
				check(670, 14, n, "")
				t.Logf("outage n=%d calls=%d 503=15,45,105,225 expiredBy=301 recovered=465 quota=480..555 timeout=570..610 stale=625..640 empty=655..670", n, calls.Load())
			})
		})
	}
}

// Exercise real TLS, a truncated body and the actual 15s/30s scheduler timers.
func TestPilotDisconnect(t *testing.T) {
	for _, n := range []int{1, 500, 2000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			s := publicSource()
			s.IntervalSeconds = 15
			repo := &sourceRepo{}
			repo.setSources(s)
			var attempts atomic.Int64
			start := time.Now()
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if attempts.Add(1) == 2 {
					w.Header().Set("Content-Length", "1000")
					io.WriteString(w, "{")
					w.(http.Flusher).Flush()
					panic(http.ErrAbortHandler)
				}
				io.WriteString(w, pilotBody(n, start, 0))
			}))
			defer server.Close()
			r := NewRunner(repo, repo, PilotClient(server, &Credentials{}), realtime.NewStore(time.Now))
			ctx, cancel := context.WithTimeout(t.Context(), 65*time.Second)
			done := make(chan struct{})
			go func() { defer close(done); r.Run(ctx) }()
			defer func() { cancel(); <-done }()
			var failed, first time.Time
			for ctx.Err() == nil {
				r.mu.Lock()
				var status Status
				if j := r.jobs[s.FeedID]; j != nil {
					status = j.status
				}
				r.mu.Unlock()
				if !status.LastSuccessAt.IsZero() && first.IsZero() {
					first = status.LastSuccessAt
				}
				if status.ErrorCode != "" && failed.IsZero() {
					failed = time.Now()
					old, _ := r.Snapshot(s.FeedID, s.Revision)
					if status.ErrorCode != "network" || first.IsZero() || len(old.Vehicles) != n || old.Status.LastSuccessAt != first {
						t.Fatalf("partial response: %+v", status)
					}
				}
				if !failed.IsZero() && status.LastSuccessAt.After(failed) {
					fresh, _ := r.Snapshot(s.FeedID, s.Revision)
					if attempts.Load() != 3 || len(fresh.Vehicles) != n || status.ErrorCode != "" {
						t.Fatal("failed to restore fleet")
					}
					t.Logf("disconnect n=%d calls=%d retained=%d first=%v failed=%v restored=%v recovery=%v", n, attempts.Load(), n, first.Sub(start), failed.Sub(start), status.LastSuccessAt.Sub(start), status.LastSuccessAt.Sub(failed))
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatal("did not recover")
		})
	}
}
