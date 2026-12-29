package realtime

import (
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func fleetPosition(t *testing.T, store *Store, path string, r VehicleReport, at time.Time, previous ...Vehicle) Vehicle {
	t.Helper()
	before := make(map[string]Vehicle)
	for _, v := range previous {
		before[v.ID] = v
	}
	kept := maps.Clone(before)
	got, err := store.PrepareFleet(t.Context(), path, []VehicleReport{r}, at, before)
	if !reflect.DeepEqual(before, kept) {
		t.Fatal("matching changed the previous list")
	}
	if err != nil || len(got) != 1 || got[0].ID != r.ID || got[0].Latitude != r.Latitude || got[0].Longitude != r.Longitude {
		t.Fatalf("lost measurement: %+v, %v", got, err)
	}
	return got[0]
}

func checkDecision(t *testing.T, v Vehicle, status, method, reason string) {
	t.Helper()
	if v.MatchStatus != status || v.MatchMethod != method || v.MatchReason != reason {
		t.Errorf("want %s/%s/%s, got %+v", status, method, reason, v)
	}
	if status != "matched" && (v.TripID != "" || v.CurrentStopID != "" || v.CurrentStopName != "" || v.CurrentStopSequence != 0 || v.ServiceDay != 0 || v.DelaySeconds != nil || len(v.StopUpdates) != 0) {
		t.Errorf("assignment leaked for %s: %+v", status, v)
	}
}

func TestFleetDecision(t *testing.T) {
	files := maps.Clone(sampleGTFS)
	files["routes.txt"] += "R2,M2,Other,3\n"
	files["calendar_dates.txt"] = "service_id,date,exception_type\nW,20261126,2\n"
	path := filepath.Join(t.TempDir(), "gtfs.zip")
	writeZip(t, path, files)
	s := NewStore(time.Now)
	for _, tc := range []struct {
		name, line, trip, service string
		at                        time.Time
		status, method, reason    string
	}{
		{"reported", "m1", " T1 ", "inService", t0, "matched", "reported", ""},
		{"trip alone", "", "T1", "unknown", t0, "matched", "reported", ""},
		{"inferred", "R1", "", "", t0, "matched", "inferred", ""},
		{"off duty", "M1", "T1", "outOfService", t0, "offDuty", "none", "reportedOffDuty"},
		{"invalid status", "M1", "T1", "bad", t0, "uncertain", "none", "invalidStatus"},
		{"unknown line", "bad", "", "", t0, "uncertain", "none", "unknownLine"},
		{"unknown line with code", "bad", "T1", "", t0, "uncertain", "none", "unknownLine"},
		{"unknown code", "M1", "bad", "", t0, "uncertain", "none", "reportedConflict"},
		{"wrong route", "M2", "T1", "", t0, "uncertain", "none", "reportedConflict"},
		{"no trip on route", "M2", "", "", t0, "unmatched", "none", "noCandidate"},
		{"cancelled", "M1", "T1", "", t0.AddDate(0, 0, 1), "uncertain", "none", "reportedConflict"},
		{"too early", "M1", "T1", "", t0.Add(-17*time.Minute - time.Second), "uncertain", "none", "reportedConflict"},
		{"too late", "M1", "T1", "", t0.Add(38*time.Minute + time.Second), "uncertain", "none", "reportedConflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := report("bus", 38.4189, 27.1287)
			r.Line, r.TripID, r.ServiceStatus = tc.line, tc.trip, tc.service
			v := fleetPosition(t, s, path, r, tc.at)
			checkDecision(t, v, tc.status, tc.method, tc.reason)
			if tc.status == "matched" && (v.RouteID != "R1" || v.TripID != "T1" || v.ServiceDay != 20261125 || v.CurrentStopID != "S1" || v.DelaySeconds == nil || *v.DelaySeconds != 120) {
				t.Fatalf("unexpected match %+v", v)
			}
		})
	}
	r := report("bus", 39, 27)
	checkDecision(t, fleetPosition(t, s, path, r, t0), "unmatched", "none", "noCandidate")
	r.TripID = "T1"
	checkDecision(t, fleetPosition(t, s, path, r, t0), "uncertain", "none", "reportedConflict")
	checkDecision(t, fleetPosition(t, s, "", r, t0), "unmatched", "none", "noSchedule")
	r.ServiceStatus = "outOfService"
	checkDecision(t, fleetPosition(t, s, "", r, t0), "offDuty", "none", "reportedOffDuty")
	if len(s.feeds) != 0 {
		t.Fatal("fleet matching wrote to the GPS store")
	}
}

func TestFleetAmbiguousStart(t *testing.T) {
	for _, tc := range []struct{ name, route, second string }{
		{"same stop and time", "R1", "09:10:00"},
		{"three minutes apart", "R1", "09:13:00"},
		{"shared short name", "R2", "09:13:00"},
		{"equal scores beyond two minutes", "R1", "09:16:00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, reverse := range []bool{false, true} {
				files := maps.Clone(sampleGTFS)
				files["routes.txt"] += "R2,M1,Branch,1\n"
				a, b := "R1,W,T1\n", tc.route+",W,T2\n"
				if reverse {
					a, b = b, a
				}
				files["trips.txt"] = "route_id,service_id,trip_id\n" + a + b
				files["stop_times.txt"] += "T2," + tc.second + "," + tc.second + ",S1,1\n"
				path := filepath.Join(t.TempDir(), "gtfs.zip")
				writeZip(t, path, files)
				s := NewStore(time.Now)
				r := report("bus", 38.4189, 27.1287)
				at := t0
				if tc.second == "09:16:00" {
					at = t0.Add(time.Minute)
				}
				v := fleetPosition(t, s, path, r, at)
				checkDecision(t, v, "uncertain", "none", "ambiguous")
				if tc.route == "R2" && v.RouteID != "" {
					t.Errorf("picked an arbitrary route: %+v", v)
				}
				r.TripID = "T2"
				checkDecision(t, fleetPosition(t, s, path, r, at), "matched", "reported", "")
				if tc.second == "09:13:00" {
					r.TripID = ""
					// 09:12:01 is 121 seconds late or 59 early. One more second must not turn a guess into a fact.
					checkDecision(t, fleetPosition(t, s, path, r, t0.Add(time.Second)), "uncertain", "none", "ambiguous")
					v = fleetPosition(t, s, path, r, t0.Add(30*time.Second))
					if v.TripID != "T2" || v.MatchMethod != "inferred" {
						t.Errorf("two minutes closer to one trip: %+v", v)
					}
				}
			}
		})
	}
}

func TestFleetServiceDay(t *testing.T) {
	files := maps.Clone(sampleGTFS)
	files["stop_times.txt"] = strings.NewReplacer("09:10:00", "25:10:00", "09:20:00", "25:20:00").Replace(files["stop_times.txt"])
	path := filepath.Join(t.TempDir(), "gtfs.zip")
	writeZip(t, path, files)
	s := NewStore(time.Now)
	night := time.Date(2026, 11, 25, 22, 12, 0, 0, time.UTC)
	for _, code := range []string{"", "T1"} {
		r := report("bus", 38.4189, 27.1287)
		r.TripID = code
		for i, day := range []int{20261125, 20261126} {
			at := night.AddDate(0, 0, i)
			r.RecordedAt = &at
			v := fleetPosition(t, s, path, r, at.Add(time.Minute))
			if v.TripID != "T1" || v.ServiceDay != day || v.DelaySeconds == nil || *v.DelaySeconds != 120 {
				t.Errorf("service day %d: %+v", day, v)
			}
		}
	}
}

func TestFleetStopEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, times, status, reason string
		sequence                    int
	}{
		{"untimed", "T1,,,S1,1\nT1,09:20:00,09:20:00,S2,2\n", "uncertain", "insufficientEvidence", 0},
		{"second visit", "T1,08:10:00,08:10:00,S1,1\nT1,09:12:00,09:12:00,S1,3\n", "matched", "", 3},
		{"two possible visits", "T1,09:10:00,09:10:00,S1,1\nT1,09:13:00,09:13:00,S1,3\n", "uncertain", "ambiguous", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := maps.Clone(sampleGTFS)
			files["stop_times.txt"] = "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" + tc.times
			path := filepath.Join(t.TempDir(), "gtfs.zip")
			writeZip(t, path, files)
			s := NewStore(time.Now)
			for _, code := range []string{"", "T1"} {
				r := report("bus", 38.4189, 27.1287)
				r.TripID = code
				v := fleetPosition(t, s, path, r, t0)
				if tc.status != "matched" {
					checkDecision(t, v, tc.status, "none", tc.reason)
				}
				if v.MatchStatus != tc.status || v.CurrentStopSequence != tc.sequence {
					t.Fatalf("unexpected visit %+v", v)
				}
			}
		})
	}
}

func TestFleetMixedEvidenceTie(t *testing.T) {
	for _, order := range []string{"R1,W,T1\nR1,W,T2\n", "R1,W,T2\nR1,W,T1\n"} {
		files := maps.Clone(sampleGTFS)
		files["trips.txt"] = "route_id,service_id,trip_id\n" + order
		files["stop_times.txt"] = "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nT1,,,S1,1\nT2,09:07:00,09:07:00,S1,1\n"
		path := filepath.Join(t.TempDir(), "gtfs.zip")
		writeZip(t, path, files)
		v := fleetPosition(t, NewStore(time.Now), path, report("bus", 38.4189, 27.1287), t0)
		checkDecision(t, v, "uncertain", "none", "ambiguous")
	}
}

// Stops A to D lie 1 km apart on a straight road with two minutes between them. E is a kilometre up a side road after B.
var lineGTFS = map[string]string{
	"agency.txt":   sampleGTFS["agency.txt"],
	"calendar.txt": sampleGTFS["calendar.txt"],
	"stops.txt": "stop_id,stop_name,stop_lat,stop_lon\nA,A,38,27\nB,B,38,27.0114\nC,C,38,27.0228\nD,D,38,27.0342\n" +
		"E,E,38.0180,27.0114\n",
	"routes.txt": "route_id,route_short_name,route_type\nR1,M1,3\nR2,M2,3\n",
	"trips.txt":  "route_id,service_id,trip_id\nR1,W,T1\nR1,W,T2\n",
	"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
		legs("T1", "09:00", "A", "B", "C", "D") + legs("T2", "09:03", "A", "B", "C", "D"),
}

// legs is one trip that starts at the given time and needs two minutes per stop.
func legs(trip, start string, stops ...string) string {
	at, err := time.Parse("15:04", start)
	if err != nil {
		panic(err)
	}
	var b strings.Builder
	for i, stop := range stops {
		clock := at.Add(time.Duration(2*i) * time.Minute).Format("15:04:05")
		fmt.Fprintf(&b, "%s,%s,%s,%s,%d\n", trip, clock, clock, stop, i+1)
	}
	return b.String()
}

type fleetRoad struct {
	t     *testing.T
	store *Store
	path  string
}

func newFleetRoad(t *testing.T, change func(map[string]string)) fleetRoad {
	t.Helper()
	files := maps.Clone(lineGTFS)
	if change != nil {
		change(files)
	}
	path := filepath.Join(t.TempDir(), "gtfs.zip")
	writeZip(t, path, files)
	return fleetRoad{t, NewStore(time.Now), path}
}

// at matches one report at a local time of 25 November, km kilometres east of A.
func (f fleetRoad) at(clock string, km float64, code string, previous ...Vehicle) Vehicle {
	f.t.Helper()
	local, err := time.Parse("15:04:05", clock)
	if err != nil {
		f.t.Fatal(err)
	}
	r := report("bus", 38, 27+km*.0114)
	r.TripID = code
	return f.report(r, time.Date(2026, 11, 25, local.Hour()-3, local.Minute(), local.Second(), 0, time.UTC), previous...)
}

func (f fleetRoad) report(r VehicleReport, at time.Time, previous ...Vehicle) Vehicle {
	f.t.Helper()
	r.RecordedAt = &at
	return fleetPosition(f.t, f.store, f.path, r, at, previous...)
}

func TestFleetContinuity(t *testing.T) {
	f := newFleetRoad(t, nil)
	// Two minutes late on T1 is one minute early on T2.
	start := f.at("09:02:00", 0, "T1")
	checkDecision(t, start, "matched", "reported", "")
	v := start
	for _, step := range []struct {
		clock string
		km    float64
		stop  string
	}{
		{"09:02:45", .375, "A"}, {"09:03:15", .625, "B"}, {"09:04:00", 1, "B"}, {"09:05:00", 1.5, ""}, {"09:06:00", 2, "C"},
		{"09:07:00", 2.6, "D"}, {"09:08:00", 3, "D"},
	} {
		v = f.at(step.clock, step.km, "", v)
		checkDecision(t, v, "matched", "continuity", "")
		if v.TripID != "T1" || v.ServiceDay != 20261125 || (step.stop != "" && v.CurrentStopID != step.stop) {
			t.Fatalf("lost T1 at %s: %+v", step.clock, v)
		}
		if step.km == float64(int(step.km)) && *v.DelaySeconds != 120 {
			t.Errorf("delay at %s was corrected: %d", step.clock, *v.DelaySeconds)
		}
	}
	// A confirming code stays the agency's claim.
	checkDecision(t, f.at("09:03:00", .5, "T1", start), "matched", "reported", "")

	// A guess is followed too, but it stays a guess even as the delay grows past the next departure's.
	v = f.at("09:01:00", .5, "")
	for _, step := range []struct {
		clock string
		km    float64
	}{{"09:02:30", 1}, {"09:04:15", 1.5}, {"09:06:00", 2}} {
		v = f.at(step.clock, step.km, "", v)
		if checkDecision(t, v, "matched", "inferred", ""); v.TripID != "T1" {
			t.Fatalf("lost T1 at %s: %+v", step.clock, v)
		}
	}

	// The same positions without a trustworthy start prove nothing, however often they repeat.
	v = f.at("09:02:00", 0, "")
	for _, step := range []struct {
		clock string
		km    float64
	}{{"09:02:00", 0}, {"09:02:45", .375}, {"09:03:15", .625}, {"09:04:00", 1}, {"09:05:15", 1.625}, {"09:06:00", 2}} {
		v = f.at(step.clock, step.km, "", v)
		checkDecision(t, v, "uncertain", "none", "ambiguous")
	}
}

// Halfway between stops the nearest stop's time is a minute off. On-time and late buses must read the same there.
func TestFleetBetweenStops(t *testing.T) {
	f := newFleetRoad(t, nil)
	for _, km := range []float64{0, .25, .45, .55, .75, 1, 1.4, 1.6, 2} {
		due := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC).Add(time.Duration(km * 120 * float64(time.Second)))
		v := f.at(due.Format("15:04:05"), km, "")
		checkDecision(t, v, "matched", "inferred", "")
		if v.TripID != "T1" {
			t.Errorf("on time at %.2f km: %+v", km, v)
		}
		checkDecision(t, f.at(due.Add(2*time.Minute).Format("15:04:05"), km, ""), "uncertain", "none", "ambiguous")
	}
}

func TestFleetReset(t *testing.T) {
	f := newFleetRoad(t, nil)
	at := func(clock string, km float64, code string, previous ...Vehicle) Vehicle {
		t.Helper()
		return f.at(clock, km, code, previous...)
	}
	b := at("09:04:00", 1, "T1", at("09:02:00", 0, "T1"))

	t.Run("age", func(t *testing.T) {
		for _, tc := range []struct {
			clock, status string
		}{{"09:03:59", "uncertain"}, {"09:04:00", "uncertain"}, {"09:04:01", "matched"}, {"09:06:00", "matched"}, {"09:06:01", "uncertain"}} {
			if v := at(tc.clock, 1.5, "", at("09:04:00", 1.4, "T1")); v.MatchStatus != tc.status {
				t.Errorf("next measurement at %s: %+v", tc.clock, v)
			}
		}
	})
	t.Run("unreliable previous", func(t *testing.T) {
		for _, change := range []func(*Vehicle){
			func(v *Vehicle) { v.MatchStatus = Uncertain },
			func(v *Vehicle) { v.TripID = "" },
			func(v *Vehicle) { v.TripID = "removed" },
			func(v *Vehicle) { v.ServiceDay = 20261124 },
		} {
			prev := b
			change(&prev)
			checkDecision(t, at("09:05:00", 1.5, "", prev), "uncertain", "none", "ambiguous")
		}
	})
	t.Run("duty ends", func(t *testing.T) {
		r := report("bus", 38, 27.0171)
		r.ServiceStatus = OutOfService
		off := f.report(r, b.Timestamp.Add(time.Minute), b)
		checkDecision(t, off, "offDuty", "none", "reportedOffDuty")
		checkDecision(t, at("09:06:00", 2, "", off), "uncertain", "none", "ambiguous")
	})
	t.Run("changed code", func(t *testing.T) {
		v := at("09:05:00", 1.5, "T2", b)
		checkDecision(t, v, "uncertain", "none", "reportedConflict")
		v = at("09:06:00", 2, "T2", v)
		if checkDecision(t, v, "matched", "reported", ""); v.TripID != "T2" {
			t.Errorf("kept the old trip: %+v", v)
		}
		checkDecision(t, at("09:05:00", 1.5, "unknown", b), "uncertain", "none", "reportedConflict")
	})
	t.Run("reverse", func(t *testing.T) {
		v := at("09:06:00", 2, "", b)
		checkDecision(t, v, "matched", "continuity", "")
		for _, step := range []struct {
			clock string
			km    float64
		}{{"09:07:00", 1.4}, {"09:08:00", 1}, {"09:09:00", .5}} {
			if v = at(step.clock, step.km, "", v); v.TripID == "T1" {
				t.Errorf("still on T1 driving back at %.1f km: %+v", step.km, v)
			}
		}
	})
	t.Run("jitter halfway", func(t *testing.T) {
		v := at("09:05:00", 1.51, "", b)
		if checkDecision(t, v, "matched", "continuity", ""); v.CurrentStopSequence != 3 {
			t.Fatalf("expected C: %+v", v)
		}
		checkDecision(t, at("09:05:15", 1.49, "", v), "matched", "continuity", "")
	})
	t.Run("last stop", func(t *testing.T) {
		v := at("09:06:00", 2, "", b)
		for _, step := range []struct {
			clock string
			km    float64
		}{{"09:07:15", 2.6}, {"09:07:45", 2.9}, {"09:08:00", 3}} {
			v = at(step.clock, step.km, "", v)
			checkDecision(t, v, "matched", "continuity", "")
		}
		if v = at("09:08:30", 3, "", v); v.MatchMethod == "continuity" {
			t.Errorf("kept a finished trip: %+v", v)
		}
	})
}

func TestFleetWaitingAtFirstStop(t *testing.T) {
	f := newFleetRoad(t, nil)
	// A bus standing at the terminal looks like T1 at its departure and like T2 three minutes later.
	v := f.at("09:00:00", 0, "")
	if checkDecision(t, v, "matched", "inferred", ""); v.TripID != "T1" {
		t.Fatalf("first departure: %+v", v)
	}
	for _, clock := range []string{"09:01:30", "09:03:00", "09:04:00", "09:05:00"} {
		km := max(0, float64(int(clock[4]-'0')-3)/2)
		v = f.at(clock, km, "", v)
	}
	if v.TripID != "T2" || v.CurrentStopID != "B" {
		t.Errorf("the guess at the terminal outlived the departure: %+v", v)
	}
}

func TestFleetSharedSection(t *testing.T) {
	f := newFleetRoad(t, func(files map[string]string) {
		files["trips.txt"] = "route_id,service_id,trip_id\nR1,W,T1\nR2,W,S1\n"
		files["stop_times.txt"] = "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			legs("T1", "09:00", "A", "B", "C", "D") + legs("S1", "09:00", "A", "B", "E")
	})
	read := func(clock string, lat, km float64, code string, previous ...Vehicle) Vehicle {
		t.Helper()
		at, _ := time.Parse("15:04:05", clock)
		r := VehicleReport{ID: "bus", Latitude: lat, Longitude: 27 + km*.0114, TripID: code}
		return f.report(r, time.Date(2026, 11, 25, at.Hour()-3, at.Minute(), at.Second(), 0, time.UTC), previous...)
	}
	checkDecision(t, read("09:02:00", 38, 1, ""), "uncertain", "none", "ambiguous")
	v := read("09:02:00", 38, 1, "T1", read("09:01:00", 38, .5, "T1"))
	// The wrong hint stops counting once the bus is at a stop the trip never serves.
	v = read("09:04:00", 38.0180, 1, "", v)
	if v.TripID != "S1" || v.MatchMethod != "inferred" {
		t.Errorf("followed T1 up the side road: %+v", v)
	}
	// A line that excludes the previous trip ends it as well.
	r := report("bus", 38, 27.0114)
	r.Line = "M2"
	prev := read("09:01:00", 38, .5, "T1")
	got := f.report(r, prev.Timestamp.Add(time.Minute), prev)
	if got.TripID != "S1" || got.MatchMethod != "inferred" {
		t.Errorf("ignored the new line: %+v", got)
	}
}

func TestFleetRepeatedStop(t *testing.T) {
	f := newFleetRoad(t, func(files map[string]string) {
		files["trips.txt"] = "route_id,service_id,trip_id\nR1,W,T1\n"
		files["stop_times.txt"] = "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			legs("T1", "09:00", "A", "B", "C", "D", "C", "B", "A")
	})
	v := f.at("09:03:00", 0, "T1") // three minutes late
	for _, step := range []struct {
		clock    string
		km       float64
		sequence int
	}{{"09:05:00", 1, 2}, {"09:07:00", 2, 3}, {"09:09:00", 3, 4}, {"09:11:00", 2, 5}, {"09:13:00", 1, 6}, {"09:15:00", 0, 7}} {
		v = f.at(step.clock, step.km, "", v)
		if v.MatchMethod != "continuity" || v.CurrentStopSequence != step.sequence || *v.DelaySeconds != 180 {
			t.Fatalf("visit at %s: want stop %d, got %+v", step.clock, step.sequence, v)
		}
	}
	// Both visits are a minute from where the previous delay puts the bus.
	f = newFleetRoad(t, func(files map[string]string) {
		files["trips.txt"] = "route_id,service_id,trip_id\nR1,W,T1\n"
		files["stop_times.txt"] = "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T1,09:00:00,09:00:00,A,1\nT1,09:02:00,09:02:00,B,2\nT1,09:04:00,09:04:00,B,3\nT1,09:10:00,09:10:00,C,4\n"
	})
	v = f.at("09:01:00", .4, "T1")
	v.DelaySeconds = new(int)
	checkDecision(t, f.at("09:03:00", 1, "", v), "uncertain", "none", "ambiguous")
}

func TestFleetContinuityAcrossMidnight(t *testing.T) {
	f := newFleetRoad(t, func(files map[string]string) {
		files["stop_times.txt"] = "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T1,23:58:00,23:58:00,A,1\nT1,24:00:00,24:00:00,B,2\nT2,24:01:00,24:01:00,A,1\nT2,24:03:00,24:03:00,B,2\n"
	})
	// Two minutes late, T1 passes A on 25 November and B on the 26th. Both belong to the service of the 25th.
	r := report("bus", 38, 27)
	r.TripID = "T1"
	before := f.report(r, time.Date(2026, 11, 25, 20, 59, 59, 0, time.UTC))
	r.TripID, r.Longitude = "", 27.0114
	after := f.report(r, time.Date(2026, 11, 25, 21, 1, 58, 0, time.UTC), before)
	checkDecision(t, before, "matched", "reported", "")
	checkDecision(t, after, "matched", "continuity", "")
	if before.ServiceDay != 20261125 || after.ServiceDay != 20261125 || after.TripID != "T1" || *after.DelaySeconds != 118 {
		t.Errorf("midnight split the trip:\n%+v\n%+v", before, after)
	}
}
