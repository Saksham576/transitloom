package realtime

import (
	"maps"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fleetPosition(t *testing.T, store *Store, path string, r VehicleReport, at time.Time) Vehicle {
	t.Helper()
	got, err := store.PrepareFleet(t.Context(), path, []VehicleReport{r}, at, nil)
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
					v = fleetPosition(t, s, path, r, t0.Add(time.Second))
					if v.TripID != "T2" || v.MatchMethod != "inferred" {
						t.Errorf("outside ambiguity threshold: %+v", v)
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
