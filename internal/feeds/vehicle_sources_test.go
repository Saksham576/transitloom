package feeds

import (
	"errors"
	"io/fs"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/austeralabs/transitloom/internal/platform/config"
	"github.com/austeralabs/transitloom/internal/platform/db"
	"github.com/austeralabs/transitloom/internal/platform/dbtest"
	"github.com/austeralabs/transitloom/internal/platform/ids"
)

func publicSource(id string) VehicleSourceChange {
	return VehicleSourceChange{VehicleSourceSettings: VehicleSourceSettings{
		FeedID: id, Enabled: true, URL: "https://203.0.113.7/fleet", AuthKind: AuthNone, IntervalSeconds: 30,
	}}
}

func TestVehicleSourceRoundTrip(t *testing.T) {
	ctx := t.Context()
	m := newModule(t, "")
	bus := createFeed(t, m, ids.New(), "bus")
	other := createFeed(t, m, ids.New(), "other")
	if _, err := m.VehicleSource(ctx, bus.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("without source: %v", err)
	}
	input := publicSource(bus.ID)
	first, err := m.SaveVehicleSource(ctx, input, "")
	if err != nil || first.VehicleSourceSettings != input.VehicleSourceSettings || !ids.Valid(first.Revision) || first.UpdatedAt.IsZero() || first.HasSecret {
		t.Fatalf("create: %+v %v", first, err)
	}
	input.Enabled = false
	input.IntervalSeconds = 15
	second, err := m.SaveVehicleSource(ctx, input, first.Revision)
	if err != nil || second.Revision == first.Revision || second.Enabled || second.IntervalSeconds != 15 {
		t.Fatalf("update: %+v %v", second, err)
	}
	if _, err = m.SaveVehicleSource(ctx, publicSource(other.ID), ""); err != nil {
		t.Fatal(err)
	}
	reopened := New(m.pool, config.Config{})
	active, err := reopened.EnabledVehicleSources(ctx)
	if err != nil || len(active) != 1 || active[0].FeedID != other.ID {
		t.Fatalf("enabled: %+v %v", active, err)
	}
	got, err := reopened.VehicleSource(ctx, bus.ID)
	if err != nil || got.Revision != second.Revision || got.VehicleSourceSettings != input.VehicleSourceSettings {
		t.Fatalf("reload: %+v %v", got, err)
	}
	if err := m.DeleteVehicleSource(ctx, bus.ID, second.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := m.VehicleSource(ctx, bus.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("source not deleted")
	}
	if err := m.Delete(ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.VehicleSource(ctx, other.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("source survived feed deletion")
	}
}

func TestVehicleSourceRevisionConflict(t *testing.T) {
	ctx := t.Context()
	m := newModule(t, "")
	in := publicSource(createFeed(t, m, ids.New(), "bus").ID)
	var revision string
	for _, interval := range []int{30, 60} {
		in.IntervalSeconds = interval
		var wg sync.WaitGroup
		results := make(chan error, 2)
		for range 2 {
			wg.Go(func() { _, err := m.SaveVehicleSource(ctx, in, revision); results <- err })
		}
		wg.Wait()
		a, b := <-results, <-results
		if a == nil {
			a, b = b, a
		}
		if !errors.Is(a, ErrVehicleSourceConflict) || b != nil {
			t.Fatalf("concurrent saves: %v / %v", a, b)
		}
		got, err := m.VehicleSource(ctx, in.FeedID)
		if err != nil || got.IntervalSeconds != interval {
			t.Fatalf("winner: %+v %v", got, err)
		}
		if err := m.DeleteVehicleSource(ctx, in.FeedID, revision); !errors.Is(err, ErrVehicleSourceConflict) {
			t.Fatalf("stale delete: %v", err)
		}
		revision = got.Revision
	}
	if err := m.DeleteVehicleSource(ctx, in.FeedID, revision); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SaveVehicleSource(ctx, in, revision); !errors.Is(err, ErrVehicleSourceConflict) {
		t.Fatalf("stale update recreated source: %v", err)
	}
}

func TestVehicleSourceValidation(t *testing.T) {
	m := newModule(t, "")
	ctx := t.Context()
	in := publicSource(createFeed(t, m, ids.New(), "bus").ID)
	for _, bad := range []string{"", "http://203.0.113.1", "https://localhost/", "https://10.0.0.1", "https://x:y@example.org/", "https://example.org/?token=x", "https://example.org/?", "https://example.org/#", "https://example.org:8080"} {
		if IsAcceptableVehicleSourceURL(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, interval := range []int{-1, 0, 14, 20, 61} {
		in.IntervalSeconds = interval
		if _, err := m.SaveVehicleSource(ctx, in, ""); !errors.Is(err, ErrInvalidVehicleSource) {
			t.Errorf("interval %d: %v", interval, err)
		}
	}
	in.IntervalSeconds = 30
	in.AuthKind = "basic"
	if _, err := m.SaveVehicleSource(ctx, in, ""); !errors.Is(err, ErrInvalidVehicleSource) {
		t.Fatalf("unknown auth: %v", err)
	}
	in.AuthKind = AuthBearer
	in.Secret = "token"
	if _, err := m.SaveVehicleSource(ctx, in, ""); err == nil {
		t.Fatal("stored token without encryption")
	}
}

func TestVehicleSourceMigrationKeepsGPS(t *testing.T) {
	ctx := t.Context()
	set := Migrations()
	initial, err := fs.ReadFile(set.Files, "001_initial.sql")
	if err != nil {
		t.Fatal(err)
	}
	pool := dbtest.New(t, db.Migrations{Module: set.Module, Files: fstest.MapFS{"001_initial.sql": &fstest.MapFile{Data: initial}}})
	m := New(pool, config.Config{})
	f := createFeed(t, m, ids.New(), "bus")
	key, err := m.CreateVehicleKey(ctx, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Migrate(ctx, pool, set); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.FeedForVehicleKey(ctx, f.ID, key); err != nil {
		t.Fatal(err)
	}
	if _, err := m.VehicleSource(ctx, f.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unexpected default: %v", err)
	}
	if _, err := m.SaveVehicleSource(ctx, publicSource(f.ID), ""); err != nil {
		t.Fatal(err)
	}
}
