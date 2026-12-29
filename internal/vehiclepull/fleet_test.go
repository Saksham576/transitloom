package vehiclepull

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/austeralabs/transitloom/internal/feeds"
	"github.com/austeralabs/transitloom/internal/realtime"
)

// fakeMatcher gives every vehicle the same decision and remembers what it was told about the previous list.
type fakeMatcher struct {
	Matcher
	status   string
	previous map[string]realtime.Vehicle
	calls    int
}

func (m *fakeMatcher) PrepareFleet(_ context.Context, path string, reports []realtime.VehicleReport, _ time.Time, previous map[string]realtime.Vehicle) ([]realtime.Vehicle, error) {
	m.calls++
	m.previous = previous
	var out []realtime.Vehicle
	for _, r := range reports {
		out = append(out, realtime.Vehicle{ID: r.ID, RouteID: r.Line, Timestamp: *r.RecordedAt, MatchStatus: m.status, MatchReason: path})
	}
	return out, nil
}

func fleetRow(id, line string, at time.Time) string {
	return strings.TrimSuffix(row(id, at), "}") + fmt.Sprintf(`,"line":%q}`, line)
}

func TestFleetSnapshotIsolation(t *testing.T) {
	a, b := publicSource(), publicSource()
	repo := &sourceRepo{sources: []feeds.VehicleSource{a, b}, path: "one.zip"}
	synctest.Test(t, func(t *testing.T) {
		client := fetchFunc(func(_ context.Context, s feeds.VehicleSource) ([]byte, error) {
			return snapshot(fleetRow("bus", s.FeedID, time.Now())), nil
		})
		m := &fakeMatcher{status: realtime.Matched}
		r := NewRunner(repo, repo, client, m)
		r.reconcile(t.Context())
		poll := func(s feeds.VehicleSource) map[string]realtime.Vehicle {
			t.Helper()
			time.Sleep(time.Second)
			r.mu.Lock()
			for id, j := range r.jobs {
				j.status.NextAttemptAt = time.Now().Add(time.Hour)
				if id == s.FeedID {
					j.status.NextAttemptAt = time.Now()
				}
			}
			r.mu.Unlock()
			calls := m.calls
			r.dispatch(t.Context())
			r.workers.Wait()
			if got, _ := r.Snapshot(s.FeedID, s.Revision); m.calls != calls+1 || got.Status.ErrorCode != "" || len(got.Vehicles) != 1 || got.Vehicles[0].RouteID != s.FeedID {
				t.Fatalf("poll of %s: %+v", s.FeedID, got)
			}
			return m.previous
		}
		for _, s := range []feeds.VehicleSource{a, b} {
			if prev := poll(s); len(prev) != 0 {
				t.Fatalf("first list started with %+v", prev)
			}
		}
		for _, s := range []feeds.VehicleSource{a, b, a} {
			if prev := poll(s); len(prev) != 1 || prev["bus"].RouteID != s.FeedID {
				t.Fatalf("%s continued from %+v", s.FeedID, prev)
			}
		}

		before, _ := r.Snapshot(a.FeedID, a.Revision)
		time.Sleep(time.Second)
		if _, err := r.Probe(t.Context(), a); err != nil || len(m.previous) != 0 {
			t.Fatalf("probe used the live fleet: %+v, %v", m.previous, err)
		}
		if after, _ := r.Snapshot(a.FeedID, a.Revision); !after.Vehicles[0].Timestamp.Equal(before.Vehicles[0].Timestamp) {
			t.Fatal("probe changed the live fleet")
		}
		if prev := poll(a); len(prev) != 1 {
			t.Fatal("probe ended continuity")
		}

		repo.path = "two.zip"
		if prev := poll(a); len(prev) != 0 {
			t.Fatalf("trips of the old schedule survived: %+v", prev)
		}
		if prev := poll(a); len(prev) != 1 {
			t.Fatal("no continuity on the new schedule")
		}
		a.Revision = "changed"
		repo.setSources(a, b)
		r.Apply(a)
		if prev := poll(a); len(prev) != 0 {
			t.Fatalf("the old settings' fleet survived: %+v", prev)
		}
	})
}

func TestFleetSnapshotOrdering(t *testing.T) {
	s := publicSource()
	repo := &sourceRepo{sources: []feeds.VehicleSource{s}, path: "one.zip"}
	synctest.Test(t, func(t *testing.T) {
		at := time.Now()
		var body []byte
		m := &fakeMatcher{}
		r := NewRunner(repo, repo, fetchFunc(func(context.Context, feeds.VehicleSource) ([]byte, error) { return body, nil }), m)
		r.reconcile(t.Context())
		for _, step := range []struct {
			name     string
			decision string
			path     string
			body     []byte
			vehicles int
			seconds  int // Measurement time of the kept position.
			status   string
			code     string
		}{
			{"first", "matched", "one.zip", snapshot(row("bus", at)), 1, 0, "matched", ""},
			{"equal", "uncertain", "one.zip", snapshot(row("bus", at)), 1, 0, "matched", ""},
			{"older", "uncertain", "one.zip", snapshot(row("bus", at.Add(-time.Minute))), 1, 0, "matched", ""},
			{"newer", "uncertain", "one.zip", snapshot(row("bus", at.Add(time.Second))), 1, 1, "uncertain", ""},
			{"off duty", "offDuty", "one.zip", snapshot(row("bus", at.Add(2*time.Second))), 1, 2, "offDuty", ""},
			{"failure", "matched", "one.zip", []byte("bad"), 1, 2, "offDuty", "invalidSnapshot"},
			{"new schedule", "unmatched", "two.zip", snapshot(row("bus", at.Add(time.Second))), 1, 1, "unmatched", ""},
			{"left the list", "matched", "two.zip", snapshot(row("tram", at)), 1, 0, "matched", ""},
			{"back", "uncertain", "two.zip", snapshot(row("bus", at)), 1, 0, "uncertain", ""},
			{"empty", "matched", "two.zip", snapshot(), 0, 0, "", ""},
		} {
			body, m.status, repo.path = step.body, step.decision, step.path
			time.Sleep(time.Second)
			r.mu.Lock()
			r.jobs[s.FeedID].status.NextAttemptAt = time.Now()
			r.mu.Unlock()
			r.dispatch(t.Context())
			r.workers.Wait()
			got, _ := r.Snapshot(s.FeedID, s.Revision)
			if len(got.Vehicles) != step.vehicles || got.Status.ErrorCode != step.code {
				t.Fatalf("%s: %+v", step.name, got)
			}
			if step.vehicles == 0 {
				continue
			}
			v := got.Vehicles[0]
			if !v.Timestamp.Equal(at.Add(time.Duration(step.seconds)*time.Second)) || v.MatchStatus != step.status {
				t.Errorf("%s: %+v", step.name, v)
			}
			if step.code != "" {
				continue
			}
			// The counts describe the kept decisions, not the discarded ones.
			var want Stats
			want.CountDecisions(got.Vehicles)
			st := got.Status.Stats
			if st.Matched != want.Matched || st.Uncertain != want.Uncertain || st.Unmatched != want.Unmatched || st.OffDuty != want.OffDuty {
				t.Errorf("%s: stats %+v for %s", step.name, st, v.MatchStatus)
			}
		}
	})
}
