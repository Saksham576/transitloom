//go:build pilot

package vehiclepull_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/austeralabs/transitloom/internal/editing"
	"github.com/austeralabs/transitloom/internal/feeds"
	"github.com/austeralabs/transitloom/internal/platform/auth"
	"github.com/austeralabs/transitloom/internal/platform/config"
	"github.com/austeralabs/transitloom/internal/platform/dbtest"
	"github.com/austeralabs/transitloom/internal/platform/ids"
	"github.com/austeralabs/transitloom/internal/realtime"
	"github.com/austeralabs/transitloom/internal/vehiclepull"
)

type schedulePath string

func (p schedulePath) SchedulePath(context.Context, string) (string, error) { return string(p), nil }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// 100 routes, 20 departures three minutes apart per route. Each bus has a distinct assignment.
func timetable(t *testing.T, at time.Time) schedulePath { return timetableEvery(t, at, 180) }

// Every leg takes three minutes, whatever the headway in seconds.
func timetableEvery(t *testing.T, at time.Time, headway int) schedulePath {
	day := at.UTC().Add(-time.Hour).Truncate(24 * time.Hour)
	base := int(at.Sub(day) / time.Second)
	var routes, stops, trips, times strings.Builder
	routes.WriteString("route_id,route_short_name,route_type\n")
	stops.WriteString("stop_id,stop_name,stop_lat,stop_lon\n")
	trips.WriteString("route_id,service_id,trip_id,direction_id\n")
	times.WriteString("trip_id,arrival_time,departure_time,stop_id,stop_sequence\n")
	for line := range 100 {
		fmt.Fprintf(&routes, "R%d,R%d,3\n", line, line)
		for k := range 21 {
			fmt.Fprintf(&stops, "%d-%d,Stop %d,%.5f,%.5f\n", line, k, k, 38+float64(line)*.002, 27+float64(k)*.01)
		}
		for slot := range 20 {
			id := line*20 + slot
			fmt.Fprintf(&trips, "R%d,W,T%d,0\n", line, id)
			for k := range 21 {
				sec := base + 180*k - headway*slot
				clock := fmt.Sprintf("%02d:%02d:%02d", sec/3600, sec/60%60, sec%60)
				fmt.Fprintf(&times, "T%d,%s,%s,%d-%d,%d\n", id, clock, clock, line, k, k+1)
			}
		}
	}
	path := filepath.Join(t.TempDir(), "pilot.zip")
	file, err := os.Create(path)
	must(t, err)
	z := zip.NewWriter(file)
	for name, body := range map[string]string{
		"agency":         "agency_id,agency_name,agency_url,agency_timezone\n1,Pilot,https://example.org,UTC\n",
		"calendar_dates": "service_id,date,exception_type\nW," + day.Format("20060102") + ",1\n",
		"routes":         routes.String(), "stops": stops.String(), "trips": trips.String(), "stop_times": times.String(),
	} {
		w, err := z.Create(name + ".txt")
		must(t, err)
		_, err = io.WriteString(w, body)
		must(t, err)
	}
	must(t, z.Close())
	must(t, file.Close())
	return schedulePath(path)
}

func observation(agency, i, stop int, at time.Time) realtime.VehicleReport {
	v := realtime.VehicleReport{ID: fmt.Sprintf("%d-%04d", agency, i), Line: fmt.Sprintf("R%d", i/20),
		Latitude: 38 + float64(i/20)*.002 + .0001, Longitude: 27 + float64(stop)*.01, RecordedAt: &at}
	if agency == 0 {
		v.TripID = fmt.Sprintf("T%d", i)
	}
	return v
}

type provider struct {
	size              atomic.Int64
	hold              atomic.Bool
	entered, canceled chan struct{}
	calls, bytes      [2]atomic.Int64
}

func (p *provider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/fleet/"))
	if err != nil || a < 0 || a > 1 || r.Method != "GET" || r.Header.Get("Authorization") != fmt.Sprintf("Bearer fake-%d", a) {
		w.WriteHeader(401)
		return
	}
	p.calls[a].Add(1)
	if a == 0 && p.hold.Load() {
		close(p.entered)
		<-r.Context().Done()
		close(p.canceled)
		return
	}
	rows := make([]realtime.VehicleReport, int(p.size.Load()))
	now := time.Now().UTC().Truncate(time.Second)
	for i := range rows {
		rows[i] = observation(a, i, i%20, now.Add(-time.Duration(i%10)*time.Second))
	}
	body, err := json.Marshal(map[string]any{"vehicles": rows})
	if err != nil {
		w.WriteHeader(500)
		return
	}
	p.bytes[a].Store(int64(len(body)))
	w.Header().Set("Content-Type", "application/json")
	w.Write(body)
}

type panelResult struct {
	elapsed time.Duration
	size    int
	ages    []time.Duration
	err     error
}

func readPanel(ctx context.Context, base, id string, agency, n int) panelResult {
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/admin/v1/feeds/"+id+"/vehicles", nil)
	if err != nil {
		return panelResult{err: err}
	}
	req.Header.Set("X-Test-Editor", id)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return panelResult{err: err}
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return panelResult{err: err}
	}
	elapsed := time.Since(start)
	var out struct {
		Source   string
		AsOf     time.Time
		Vehicles []struct {
			ID, TripID, RouteID string
			RecordedAt          time.Time
		}
	}
	if err = json.Unmarshal(data, &out); err != nil {
		return panelResult{err: err}
	}
	if res.StatusCode != 200 || out.Source != "agencyApi" || len(out.Vehicles) != n {
		return panelResult{err: fmt.Errorf("status=%d source=%s size=%d", res.StatusCode, out.Source, len(out.Vehicles))}
	}
	ages := make([]time.Duration, len(out.Vehicles))
	for i, v := range out.Vehicles {
		ages[i] = out.AsOf.Sub(v.RecordedAt)
		if v.ID != fmt.Sprintf("%d-%04d", agency, i) || v.TripID != fmt.Sprintf("T%d", i) || v.RouteID != fmt.Sprintf("R%d", i/20) || ages[i] < 0 || ages[i] > 45*time.Second {
			return panelResult{err: fmt.Errorf("unexpected position for %d/%d: %+v", agency, i, v)}
		}
	}
	return panelResult{elapsed: elapsed, size: len(data), ages: ages}
}

func TestPilotLoad(t *testing.T) {
	pool := dbtest.New(t, feeds.Migrations(), editing.Migrations())
	cfg := config.Config{DataDir: t.TempDir()}
	m := feeds.New(pool, cfg)
	path := filepath.Join(cfg.DataDir, "synthetic.key")
	must(t, os.WriteFile(path, bytes.Repeat([]byte{6}, 32), 0600))
	credentials, err := vehiclepull.LoadCredentials(path)
	must(t, err)
	m.VehicleSecrets = credentials
	provider := &provider{entered: make(chan struct{}), canceled: make(chan struct{})}
	server := httptest.NewTLSServer(provider)
	defer server.Close()
	gps := realtime.NewStore(time.Now)
	runner := vehiclepull.NewRunner(m, timetable(t, time.Now()), vehiclepull.PilotClient(server, credentials), gps)
	city := ids.New()
	var sources [2]*feeds.VehicleSource
	for a := range sources {
		feed, err := m.Create(t.Context(), city, fmt.Sprintf("Pilot %d", a))
		must(t, err)
		s, err := m.SaveVehicleSource(t.Context(), feeds.VehicleSourceChange{
			VehicleSourceSettings: feeds.VehicleSourceSettings{FeedID: feed.ID, URL: fmt.Sprintf("https://203.0.113.7/fleet/%d", a), Enabled: true, IntervalSeconds: 15, AuthKind: feeds.AuthBearer},
			Secret:                fmt.Sprintf("fake-%d", a)}, "")
		must(t, err)
		sources[a] = s
		runner.Apply(*s)
	}
	mux := http.NewServeMux()
	editor := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user := &auth.User{CityID: city, Role: auth.RoleEditor, FeedIDs: []string{r.Header.Get("X-Test-Editor")}}
			next.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), user)))
		})
	}
	editing.New(pool, m, cfg).Routes(mux, editor, editing.PanelDeps{Feeds: m, Vehicles: gps, VehicleSources: runner})
	panel := httptest.NewServer(mux)
	defer panel.Close()
	const rounds = 30
	for _, n := range []int{0, 1, 500, 2000} {
		provider.size.Store(int64(n))
		runner.PilotRound(t.Context())
		for _, readers := range []int{0, 5} {
			var pull [2][]time.Duration
			var panels, ages []time.Duration
			maxBytes := 0
			var before [2]int64
			for a := range sources {
				before[a] = provider.calls[a].Load()
			}
			for round := range rounds {
				runner.PilotRound(t.Context())
				for a, s := range sources {
					snap, ok := runner.Snapshot(s.FeedID, s.Revision)
					st := snap.Status
					if !ok || st.ErrorCode != "" || len(snap.Vehicles) != n || st.Stats.Matched != n || !st.HasSchedule {
						t.Fatalf("n=%d a=%d round=%d size=%d status=%+v", n, a, round, len(snap.Vehicles), st)
					}
					pull[a] = append(pull[a], st.LastSuccessAt.Sub(st.LastAttemptAt))
				}
				results := make([]panelResult, readers)
				var wg sync.WaitGroup
				for i := range readers {
					wg.Go(func() {
						a := (i + round) % 2
						results[i] = readPanel(t.Context(), panel.URL, sources[a].FeedID, a, n)
					})
				}
				wg.Wait()
				for _, v := range results {
					must(t, v.err)
					panels = append(panels, v.elapsed)
					ages = append(ages, v.ages...)
					maxBytes = max(v.size, maxBytes)
				}
			}
			for a, s := range sources {
				if provider.calls[a].Load()-before[a] != rounds || len(gps.Active(s.FeedID)) != 0 {
					t.Fatal("unexpected outbound call count or public data")
				}
			}
			var p95, age95 time.Duration
			if len(ages) > 0 {
				age95 = vehiclepull.PilotP95(ages)
			}
			if readers > 0 {
				p95 = vehiclepull.PilotP95(panels)
			}
			t.Logf("load n=%d readers=%d pulls=%dx2 bytes=%d/%d pullP95=%v/%v reads=%d panelMaxBytes=%d panelP95=%v ageP95=%v", n, readers, rounds, provider.bytes[0].Load(), provider.bytes[1].Load(), vehiclepull.PilotP95(pull[0]), vehiclepull.PilotP95(pull[1]), len(panels), maxBytes, p95, age95)
		}
	}
	// Disable one source during a real TLS fetch and keep the other agency online.
	old := sources[0]
	gps.Upsert(old.FeedID, "", []realtime.VehicleReport{{ID: "original-gps", Latitude: 41, Longitude: 29}})
	provider.hold.Store(true)
	done := make(chan struct{})
	go func() { defer close(done); runner.PilotRound(t.Context()) }()
	wait := func(ch chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatal("rollback timed out")
		}
	}
	wait(provider.entered)
	settings := old.VehicleSourceSettings
	settings.Enabled = false
	disabled, err := m.SaveVehicleSource(t.Context(), feeds.VehicleSourceChange{VehicleSourceSettings: settings}, old.Revision)
	must(t, err)
	runner.Apply(*disabled)
	wait(provider.canceled)
	wait(done)
	before := provider.calls[0].Load()
	runner.PilotRound(t.Context())
	if _, ok := runner.Snapshot(old.FeedID, old.Revision); ok || provider.calls[0].Load() != before {
		t.Fatal("disabled job survived")
	}
	req := httptest.NewRequest("GET", "/admin/v1/feeds/"+old.FeedID+"/vehicles", nil)
	req.Header.Set("X-Test-Editor", old.FeedID)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var data struct {
		Source   string
		Vehicles []struct{ ID string }
	}
	must(t, json.Unmarshal(rec.Body.Bytes(), &data))
	if rec.Code != 200 || data.Source != "gps" || len(data.Vehicles) != 1 || data.Vehicles[0].ID != "original-gps" {
		t.Fatal("GPS not restored")
	}
	must(t, readPanel(t.Context(), panel.URL, sources[1].FeedID, 1, 2000).err)
	t.Log("rollback canceled=true additionalCalls=0 GPS=1 otherAgency=2000")
}

// The assignment is fixed before constructing each report, including intentionally incorrect hints.
func TestPilotTripAccuracy(t *testing.T) {
	anchor := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	path := timetable(t, anchor)
	for a, method := range []string{"tripId", "line"} {
		store := realtime.NewStore(time.Now)
		match := func(v realtime.VehicleReport) realtime.Vehicle {
			t.Helper()
			body, err := json.Marshal(map[string]any{"vehicles": []realtime.VehicleReport{v}})
			must(t, err)
			positions, _, err := vehiclepull.PrepareSnapshot(t.Context(), store, string(path), body, v.RecordedAt.Add(5*time.Second))
			must(t, err)
			if len(positions) != 1 {
				t.Fatal("lost a current position")
			}
			return positions[0]
		}
		// Freeze the original matcher as a comparison, including its known mistakes.
		for _, tc := range []struct {
			mode               string
			withCode, lineOnly int
		}{
			{"baseline", 90, 90},
			{"delayed", 90, 87},
			{"wrongID", 87, 90},
			{"sustainedDelay", 90, 0},
		} {
			mode := tc.mode
			correct, wrong, unmatched, stable := 0, 0, 0, 0
			for trip := range 30 {
				line, slot := trip/15, 1+trip%15
				id := line*20 + slot
				good := 0
				for k, stop := range []int{1, 10, 19} {
					delay := []int{-30, 30, 60}[k]
					stress := k == 1 && trip%10 == 0
					if (mode == "delayed" && stress) || mode == "sustainedDelay" {
						delay = 120
					}
					at := anchor.Add(time.Duration(180*(stop-slot)+delay) * time.Second)
					report := observation(a, id, stop, at)
					if mode == "wrongID" && stress && a == 0 {
						report.TripID = fmt.Sprintf("T%d", id-1)
					}
					v := match(report)
					switch {
					case v.TripID == "":
						unmatched++
					case v.TripID == fmt.Sprintf("T%d", id) && v.RouteID == fmt.Sprintf("R%d", line):
						correct++
						good++
					default:
						wrong++
					}
				}
				if good == 3 {
					stable++
				}
			}
			t.Logf("accuracy method=%s mode=%s correct=%d wrong=%d unmatched=%d stable=%d/30", method, mode, correct, wrong, unmatched, stable)
			want := tc.withCode
			if a == 1 {
				want = tc.lineOnly
			}
			if correct != want || unmatched != 0 {
				t.Errorf("%s/%s: want %d correct, %d wrong and no missing assignments", method, mode, want, 90-want)
			}
		}
		if a == 0 {
			continue
		}
		for _, where := range []string{"depot", "nearStop"} {
			assigned := 0
			for i := range 5 {
				report := observation(a, i, i, anchor)
				report.TripID = ""
				if where == "depot" {
					report.Latitude = 39
				}
				if match(report).TripID != "" {
					assigned++
				}
			}
			t.Logf("offDuty where=%s assigned=%d/5", where, assigned)
			if (where == "depot" && assigned != 0) || (where == "nearStop" && assigned != 5) {
				t.Errorf("off-duty reference changed at %s: %d/5 assigned", where, assigned)
			}
		}
	}
}
