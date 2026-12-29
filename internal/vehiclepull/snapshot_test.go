package vehiclepull

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/austeralabs/transitloom/internal/feeds"
	"github.com/austeralabs/transitloom/internal/realtime"
)

func TestEmptyVsFailedSnapshot(t *testing.T) {
	s := publicSource()
	synctest.Test(t, func(t *testing.T) {
		at := time.Now()
		body := snapshot(row("b", at), row("a", at))
		store := realtime.NewStore(time.Now)
		repo := &sourceRepo{sources: []feeds.VehicleSource{s}}
		client := fetchFunc(func(context.Context, feeds.VehicleSource) ([]byte, error) { return body, nil })
		r := NewRunner(repo, repo, client, store)
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		go r.Run(ctx)
		synctest.Wait()
		read := func() Snapshot {
			v, ok := r.Snapshot(s.FeedID, s.Revision)
			if !ok {
				t.Fatal("missing source")
			}
			return v
		}
		step := func(next []byte) Snapshot {
			body = next
			time.Sleep(time.Until(read().Status.NextAttemptAt))
			synctest.Wait()
			return read()
		}
		first := read()
		if len(first.Vehicles) != 2 || first.Vehicles[0].ID != "a" || first.Status.HasSchedule || first.Status.Stats.Valid != 2 || len(store.Active(s.FeedID)) != 0 {
			t.Fatalf("initial: %+v", first)
		}
		first.Vehicles[0].ID = "modified"
		if read().Vehicles[0].ID != "a" {
			t.Fatal("read mutated private list")
		}
		body = snapshot()
		if report, err := r.Probe(ctx, s); err != nil || report.Stats.Total != 0 || len(read().Vehicles) != 2 || read().Status != first.Status {
			t.Fatalf("probe changed state: %v", err)
		}
		got := step(snapshot(row("b", at.Add(-time.Minute))))
		if len(got.Vehicles) != 1 || got.Vehicles[0].ID != "b" || !got.Vehicles[0].Timestamp.Equal(at) {
			t.Fatalf("time regressed or missing retained: %+v", got)
		}
		lastSuccess := got.Status.LastSuccessAt
		for _, broken := range [][]byte{[]byte("bad"), snapshot(row("x", at.Add(-time.Hour)))} {
			got = step(broken)
			if len(got.Vehicles) != 1 || got.Status.LastSuccessAt != lastSuccess || got.Status.ErrorCode == "" {
				t.Fatalf("bad response replaced list: %+v", got)
			}
		}
		got = step(snapshot())
		if len(got.Vehicles) != 0 || got.Status.ErrorCode != "" || !got.Status.LastSuccessAt.After(lastSuccess) {
			t.Fatalf("empty did not clear: %+v", got)
		}
	})
}

func TestSnapshotExpiresDuringOutage(t *testing.T) {
	s := publicSource()
	synctest.Test(t, func(t *testing.T) {
		at := time.Now()
		client := fetchFunc(func(context.Context, feeds.VehicleSource) ([]byte, error) {
			if time.Now().Equal(at) {
				return snapshot(row("bus", at)), nil
			}
			return nil, &FetchError{Code: "unauthorized"}
		})
		r, stop := startRunner(t, &sourceRepo{sources: []feeds.VehicleSource{s}}, client)
		defer stop()
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		got, _ := r.Snapshot(s.FeedID, s.Revision)
		if len(got.Vehicles) != 1 || got.Status.ErrorCode != "unauthorized" {
			t.Fatalf("boundary: %+v", got)
		}
		time.Sleep(time.Nanosecond)
		got, _ = r.Snapshot(s.FeedID, s.Revision)
		if len(got.Vehicles) != 0 || !got.Status.LastSuccessAt.Equal(at) {
			t.Fatalf("expired: %+v", got)
		}
	})
}

func TestSnapshotDoesNotShareMeasurements(t *testing.T) {
	s := publicSource()
	r := NewRunner(nil, nil, nil, nil)
	r.Apply(s)
	bearing, speed, delay := float32(12), float32(23), 100
	r.jobs[s.FeedID].list.positions = []realtime.Vehicle{{
		ID: "bus", Timestamp: time.Now(), Bearing: &bearing, SpeedMetersPerSecond: &speed, DelaySeconds: &delay,
		StopUpdates: []realtime.StopTimeUpdate{{StopID: "A"}},
	}}
	got, _ := r.Snapshot(s.FeedID, s.Revision)
	v := got.Vehicles[0]
	*v.Bearing, *v.SpeedMetersPerSecond, *v.DelaySeconds = 0, 0, 0
	v.StopUpdates[0].StopID = "B"
	next, _ := r.Snapshot(s.FeedID, s.Revision)
	original := next.Vehicles[0]
	if *original.Bearing != 12 || *original.SpeedMetersPerSecond != 23 || *original.DelaySeconds != 100 || original.StopUpdates[0].StopID != "A" {
		t.Fatal("reader mutated the next snapshot")
	}
}

func TestProbeRejectsInvalidSnapshot(t *testing.T) {
	s := publicSource()
	client := fetchFunc(func(context.Context, feeds.VehicleSource) ([]byte, error) { return []byte("{}"), nil })
	r := NewRunner(nil, &sourceRepo{}, client, realtime.NewStore(time.Now))
	_, err := r.Probe(t.Context(), s)
	if err == nil || err.Error() != "invalidSnapshot" {
		t.Fatalf("inconsistent provider error: %v", err)
	}
}
