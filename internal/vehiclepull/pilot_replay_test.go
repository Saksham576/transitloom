//go:build pilot

package vehiclepull_test

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/austeralabs/transitloom/internal/realtime"
	"github.com/austeralabs/transitloom/internal/vehiclepull"
)

func TestPilotReplayCases(t *testing.T) {
	anchor := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	path := timetable(t, anchor)
	cases := replayCases(anchor)
	byName := make(map[string]replayCase)
	for _, c := range cases {
		byName[c.name] = c
	}
	late, early := byName["late"], byName["early"]
	if len(late.frames) == 0 || !reflect.DeepEqual(late.frames, early.frames) {
		t.Fatal("the late and early assignments must have identical observations")
	}
	for id, want := range late.assignments {
		if other, ok := early.assignments[id]; !ok || want.trip == other.trip {
			t.Fatalf("%s: identical input needs two distinct assignments", id)
		}
	}

	// These are measurements of the original stateless matcher, not acceptance targets.
	for _, tc := range []struct {
		name                              string
		samples, hints, badHints, correct int
	}{
		{"onTime", 6510, 0, 0, 90},
		{"late", 6510, 0, 0, 0},
		{"early", 6510, 0, 0, 90},
		{"initialCode", 6510, 30, 0, 30},
		{"growingDelay", 6750, 0, 0, 30},
		{"wrongCode", 6510, 6510, 3, 87},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := byName[tc.name]
			hints, badHints := checkReplayInputs(t, c)
			if hints != tc.hints || badHints != tc.badHints {
				t.Fatalf("got %d hints (%d incorrect), want %d (%d incorrect)", hints, badHints, tc.hints, tc.badHints)
			}
			result := replayOriginal(t, path, c)
			t.Logf("frames=%d samples=%d wrong=%d changes=%d correctCheckpoints=%d/%d hints=%d badHints=%d",
				len(c.frames), result.samples, result.wrong, result.changes, result.correct, result.checkpoints, hints, badHints)
			if result.samples != tc.samples || result.checkpoints != 90 || result.correct != tc.correct {
				t.Errorf("want %d samples and %d/90 correct checkpoints", tc.samples, tc.correct)
			}
			// Even on time, each leg has one false assignment halfway between stops, then a return.
			if tc.name == "onTime" && (result.wrong != 540 || result.changes != 1080) {
				t.Errorf("on-time reference: want 540 wrong assignments and 1080 changes")
			}
		})
	}
}

func checkReplayInputs(t *testing.T, c replayCase) (hints, badHints int) {
	t.Helper()
	if len(c.assignments) != 30 {
		t.Fatalf("got %d assignments, want 30", len(c.assignments))
	}
	last := make(map[string]realtime.VehicleReport)
	for i, frame := range c.frames {
		if i > 0 && frame.at.Sub(c.frames[i-1].at) != 15*time.Second {
			t.Fatalf("unexpected snapshot time %v", frame.at)
		}
		for _, r := range frame.reports {
			want, ok := c.assignments[r.ID]
			if !ok || r.Line != want.route || r.RecordedAt == nil || !r.RecordedAt.Equal(frame.at) {
				t.Fatalf("unexpected observation %+v at %v", r, frame.at)
			}
			start, middle := want.checkpoints[0], want.checkpoints[1]
			if prev, seen := last[r.ID]; seen {
				if frame.at.Sub(*prev.RecordedAt) != 15*time.Second || r.Longitude < prev.Longitude || r.Longitude-prev.Longitude > .0011 {
					t.Fatalf("%s: discontinuous trajectory at %v", r.ID, frame.at)
				}
			} else if frame.at != start || !want.inService || want.serviceDay != 20261218 || want.direction != 0 {
				t.Fatalf("%s: unexpected dispatch record %+v", r.ID, want)
			}
			last[r.ID] = r
			if k := slices.Index(want.checkpoints[:], frame.at); k >= 0 {
				if math.Abs(r.Longitude-[]float64{27.01, 27.10, 27.19}[k]) > 1e-8 {
					t.Fatalf("%s: wrong stop at %v", r.ID, frame.at)
				}
			}
			if r.TripID == "" {
				continue
			}
			hints++
			if c.name == "initialCode" && frame.at != start {
				t.Fatalf("%s: hint after first observation", r.ID)
			}
			if r.TripID != want.trip {
				badHints++
				if frame.at != middle {
					t.Fatalf("%s: incorrect hint outside middle checkpoint", r.ID)
				}
			}
		}
	}
	for id, want := range c.assignments {
		if at := last[id].RecordedAt; at == nil || *at != want.checkpoints[2] {
			t.Fatalf("%s: incomplete trajectory", id)
		}
	}
	return hints, badHints
}

type replayResult struct {
	samples, wrong, changes int
	checkpoints, correct    int
}

func replayOriginal(t *testing.T, path schedulePath, c replayCase) replayResult {
	t.Helper()
	store := realtime.NewStore(time.Now)
	last := make(map[string]string)
	var result replayResult
	for _, frame := range c.frames {
		body, err := json.Marshal(map[string]any{"vehicles": frame.reports})
		must(t, err)
		positions, _, err := vehiclepull.PrepareSnapshot(t.Context(), store, string(path), body, frame.at.Add(5*time.Second))
		must(t, err)
		if len(positions) != len(frame.reports) {
			t.Fatalf("lost positions at %v", frame.at)
		}
		for _, v := range positions {
			want, ok := c.assignments[v.ID]
			if !ok || v.Timestamp != frame.at || v.TripID == "" {
				t.Fatalf("missing or unexpected assignment at %v: %+v", frame.at, v)
			}
			result.samples++
			correct := v.TripID == want.trip && v.RouteID == want.route
			if !correct {
				result.wrong++
			}
			if prev, seen := last[v.ID]; seen && prev != v.TripID {
				result.changes++
			}
			last[v.ID] = v.TripID
			if slices.Contains(want.checkpoints[:], frame.at) {
				result.checkpoints++
				if correct {
					result.correct++
				}
			}
		}
	}
	return result
}

// Only reports are sent to the matcher. Dispatch records stay with the evaluator.
type replayCase struct {
	name        string
	frames      []replayFrame
	assignments map[string]assignment
}

type replayFrame struct {
	at      time.Time
	reports []realtime.VehicleReport
}

type assignment struct {
	route, trip string
	serviceDay  int
	direction   int
	inService   bool
	checkpoints [3]time.Time
}

// The same bus can be two minutes late or one minute early on the next departure.
func replayCases(anchor time.Time) []replayCase {
	day := anchor.UTC().Add(-time.Hour)
	serviceDay := day.Year()*10000 + int(day.Month())*100 + day.Day()
	var cases []replayCase
	for _, name := range []string{"onTime", "late", "early", "initialCode", "growingDelay", "wrongCode"} {
		c := replayCase{name: name, assignments: make(map[string]assignment)}
		snapshots := make(map[time.Time][]realtime.VehicleReport)
		for n := range 30 {
			route, slot := n/15, 1+n%15
			var delay, extra time.Duration
			switch name {
			case "late", "initialCode":
				delay = 2 * time.Minute
			case "early":
				slot-- // Lower slot numbers depart later in timetable.
				delay = -time.Minute
			case "growingDelay":
				extra = 2 * time.Minute
			}
			// Fix the dispatch record before generating the observations or corrupting any hints.
			id := fmt.Sprintf("bus-%02d", (n*7+13)%30)
			trip := route*20 + slot
			start := anchor.Add(time.Duration(1-slot)*3*time.Minute + delay)
			c.assignments[id] = assignment{
				route: fmt.Sprintf("R%d", route), trip: fmt.Sprintf("T%d", trip),
				serviceDay: serviceDay, direction: 0, inService: true,
				checkpoints: [3]time.Time{start, start.Add(27*time.Minute + extra), start.Add(54*time.Minute + extra)},
			}
			addTrajectory(snapshots, name, id, trip, start, n%10 == 0)
		}
		for at, reports := range snapshots {
			c.frames = append(c.frames, replayFrame{at, reports})
		}
		slices.SortFunc(c.frames, func(a, b replayFrame) int { return a.at.Compare(b.at) })
		cases = append(cases, c)
	}
	return cases
}

func addTrajectory(snapshots map[time.Time][]realtime.VehicleReport, name, id string, trip int, at time.Time, stress bool) {
	for stop := 1; stop <= 19; stop++ {
		// One 15-second dwell per stop. Eight slower legs add two minutes by stop 9.
		ticks := 12
		if name == "growingDelay" && stop <= 8 {
			ticks++
		}
		if stop == 19 {
			ticks = 1 // Finish on arrival.
		}
		for tick := range ticks {
			r := observation(1, trip, stop, at)
			r.ID = id
			if tick > 0 {
				r.Longitude += .01 * float64(tick-1) / float64(ticks-1)
			}
			switch {
			case name == "wrongCode" && stress && stop == 10 && tick == 0:
				r.TripID = fmt.Sprintf("T%d", trip-1)
			case name == "wrongCode", name == "initialCode" && stop == 1 && tick == 0:
				r.TripID = fmt.Sprintf("T%d", trip)
			}
			snapshots[at] = append(snapshots[at], r)
			at = at.Add(15 * time.Second)
		}
	}
}
