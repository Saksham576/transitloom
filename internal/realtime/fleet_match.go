package realtime

import (
	"context"
	"math"
	"strings"
	"time"
)

// Agency serviceStatus values. An omitted status means the duty is unknown.
const (
	ServiceUnknown = "unknown"
	InService      = "inService"
	OutOfService   = "outOfService"
)

const (
	Matched   = "matched"
	Uncertain = "uncertain"
	Unmatched = "unmatched"
	OffDuty   = "offDuty"
)

const (
	// A first observation must fit one trip this much better than any other, or the trip stays uncertain.
	ambiguitySeconds = 120
	// An assignment supports the next measurement only within this gap.
	continuityGap = 2 * time.Minute
)

// PrepareFleet evaluates private agency reports without publishing positions. previous holds the vehicles of the last
// list matched against the same schedule, keyed by ID. It is only read.
func (s *Store) PrepareFleet(ctx context.Context, zipPath string, reports []VehicleReport, received time.Time, previous map[string]Vehicle) ([]Vehicle, error) {
	return s.prepare(ctx, zipPath, reports, received, func(m *batchMatcher, v *Vehicle, r VehicleReport) {
		m.matchFleet(v, r, previous[v.ID])
	})
}

func (s *batchMatcher) matchFleet(v *Vehicle, r VehicleReport, prev Vehicle) {
	v.MatchMethod = "none"
	switch r.ServiceStatus {
	case OutOfService:
		v.MatchStatus, v.MatchReason = OffDuty, "reportedOffDuty"
		return
	case "", ServiceUnknown, InService:
	default:
		v.MatchStatus, v.MatchReason = Uncertain, "invalidStatus"
		return
	}
	if s.schedule == nil {
		v.MatchStatus, v.MatchReason = Unmatched, "noSchedule"
		return
	}
	line := strings.TrimSpace(r.Line)
	routes := s.routesForLine(line)
	if line != "" && len(routes) == 0 {
		v.MatchStatus, v.MatchReason = Uncertain, "unknownLine"
		return
	}
	if len(routes) == 1 {
		v.RouteID, v.RouteLabel = routes[0], s.routeLabels[routes[0]]
	}
	var reported *trip
	if id := strings.TrimSpace(r.TripID); id != "" {
		reported = s.tripsByID[id]
		if reported == nil {
			v.MatchStatus, v.MatchReason = Uncertain, "reportedConflict"
			return
		}
	}

	method := "inferred"
	chosen, reason := s.continued(v, routes, prev)
	switch followed := chosen.trip != nil || reason != ""; {
	case !followed:
		chosen, reason = s.firstObservation(v, routes, reported)
	case reported != nil && reported.id != prev.TripID:
		reason = "reportedConflict"
	case prev.MatchMethod != "inferred":
		// Following a guess does not confirm it.
		method = "continuity"
	}
	switch reason {
	case "":
	case "noCandidate":
		v.MatchStatus, v.MatchReason = Unmatched, reason
		return
	default:
		v.MatchStatus, v.MatchReason = Uncertain, reason
		return
	}
	if reported != nil {
		method = "reported"
	}
	v.MatchStatus, v.MatchMethod, v.ServiceDay = Matched, method, chosen.day
	s.assign(v, chosen, false)
}

func continuityEligible(prev, next Vehicle) bool {
	gap := next.Timestamp.Sub(prev.Timestamp)
	return prev.MatchStatus == Matched && gap > 0 && gap <= continuityGap
}

// continued follows the previous trip to the new position. Without a trip or a reason, the evidence for that trip has
// ended and the report must be judged on its own.
func (s *batchMatcher) continued(v *Vehicle, routes []string, prev Vehicle) (chosen tripCandidate, reason string) {
	t := s.tripsByID[prev.TripID]
	if t == nil || !continuityEligible(prev, *v) {
		return
	}
	first, last := t.stops[0], t.stops[len(t.stops)-1]
	// A bus waiting at the terminal resembles every departure in turn. Only the agency can name its trip there.
	if prev.MatchMethod == "inferred" && prev.CurrentStopSequence == first.sequence {
		return
	}
	// Near its last stop a trip goes on only while the bus still approaches it.
	if prev.CurrentStopSequence == last.sequence &&
		distanceMeters(v.Latitude, v.Longitude, last.lat, last.lon) >= distanceMeters(prev.Latitude, prev.Longitude, last.lat, last.lon) {
		return
	}
	best, tied := math.MaxFloat64, false
	s.scanTrips(v, routes, t, false, func(c tripCandidate) {
		if c.day != prev.ServiceDay {
			return
		}
		// Weigh a metre like a second of change in the delay. That separates two visits to one stop and the two
		// sides of a street, and shows a bus that turned back.
		for i, st := range t.stops {
			if !st.hasCoord {
				continue
			}
			cost := distanceMeters(v.Latitude, v.Longitude, st.lat, st.lon)
			if cost > maxSnapMeters {
				continue
			}
			if st.scheduled >= 0 && prev.DelaySeconds != nil {
				cost += math.Abs(float64(c.clock - st.scheduled - *prev.DelaySeconds))
			}
			if cost > best {
				continue
			}
			// Halfway between two stops the later one will do. Two equal visits to one stop leave the direction open.
			tied = cost == best && chosen.stop().stopID == st.stopID
			best, chosen, chosen.index = cost, c, i
		}
	})
	switch {
	case chosen.trip == nil || chosen.stop().sequence < prev.CurrentStopSequence:
		return tripCandidate{}, ""
	case tied:
		return tripCandidate{}, "ambiguous"
	}
	return chosen, ""
}

// firstObservation judges a report by itself. Every alternative is compared with the winner, so GTFS row order cannot
// break a tie.
func (s *batchMatcher) firstObservation(v *Vehicle, routes []string, reported *trip) (tripCandidate, string) {
	s.choices = s.choices[:0]
	s.scanTrips(v, routes, reported, true, func(c tripCandidate) {
		c.cost = c.distance + 600
		if c.stop().scheduled >= 0 {
			c.cost = c.distance + 2*math.Abs(c.lateness(v))
		}
		s.choices = append(s.choices, c)
	})
	if len(s.choices) == 0 {
		if reported != nil {
			return tripCandidate{}, "reportedConflict"
		}
		return tripCandidate{}, "noCandidate"
	}
	best := 0
	for i, c := range s.choices {
		if c.cost < s.choices[best].cost {
			best = i
		}
	}
	chosen := s.choices[best]
	for i, other := range s.choices {
		if i != best && other.cost-chosen.cost < 2*ambiguitySeconds {
			return tripCandidate{}, "ambiguous"
		}
	}
	if chosen.stop().scheduled < 0 {
		return tripCandidate{}, "insufficientEvidence"
	}
	return chosen, ""
}

// lateness compares the clock with the time the trip is due at the vehicle's position. Between stops it follows the
// nearer leg. The nearest stop alone would make a punctual bus look late before the halfway point and early after it.
func (c tripCandidate) lateness(v *Vehicle) float64 {
	at := c.stop()
	due, nearest := float64(at.scheduled), math.MaxFloat64
	for _, i := range [...]int{c.index - 1, c.index + 1} {
		if i < 0 || i >= len(c.trip.stops) || !c.trip.stops[i].hasCoord || c.trip.stops[i].scheduled < 0 {
			continue
		}
		next := c.trip.stops[i]
		// Degrees of longitude shrink with latitude. Over one leg a flat plane is accurate enough.
		east := math.Cos(at.lat * math.Pi / 180)
		legX, legY := (next.lon-at.lon)*east, next.lat-at.lat
		x, y := (v.Longitude-at.lon)*east, v.Latitude-at.lat
		share := 0.0
		if length := legX*legX + legY*legY; length > 0 {
			share = min(1, max(0, (x*legX+y*legY)/length))
		}
		if off := math.Hypot(x-share*legX, y-share*legY); off < nearest {
			nearest = off
			due = float64(at.scheduled) + share*float64(next.scheduled-at.scheduled)
		}
	}
	return float64(c.clock) - due
}
