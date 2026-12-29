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
	Matched          = "matched"
	Uncertain        = "uncertain"
	Unmatched        = "unmatched"
	OffDuty          = "offDuty"
	ambiguitySeconds = 120
)

// PrepareFleet evaluates private agency reports without publishing positions.
// This first-observation policy does not yet use previous assignments.
func (s *Store) PrepareFleet(ctx context.Context, zipPath string, reports []VehicleReport, received time.Time, previous map[string]Vehicle) ([]Vehicle, error) {
	return s.prepare(ctx, zipPath, reports, received, (*batchMatcher).matchFleet)
}

func (s *batchMatcher) matchFleet(v *Vehicle, r VehicleReport) {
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

	s.choices = s.choices[:0]
	s.scanTrips(v, routes, reported, true, func(c tripCandidate) {
		s.choices = append(s.choices, c)
	})
	if len(s.choices) == 0 {
		if reported != nil {
			v.MatchStatus, v.MatchReason = Uncertain, "reportedConflict"
		} else {
			v.MatchStatus, v.MatchReason = Unmatched, "noCandidate"
		}
		return
	}
	chosen, reason := firstObservation(s.choices)
	if reason != "" {
		v.MatchStatus, v.MatchReason = Uncertain, reason
		return
	}
	v.MatchStatus, v.MatchMethod = Matched, "inferred"
	if reported != nil {
		v.MatchMethod = "reported"
	}
	v.ServiceDay = chosen.day
	s.assign(v, chosen, false)
}

// Compare all alternatives with the winner so GTFS row order cannot break a tie.
func firstObservation(choices []tripCandidate) (tripCandidate, string) {
	best := 0
	for i, c := range choices {
		if c.score() < choices[best].score() {
			best = i
		}
	}
	chosen := choices[best]
	for i, other := range choices {
		if i == best {
			continue
		}
		if other.score() == chosen.score() || (other.stop().stopID == chosen.stop().stopID && chosen.nearTime() && other.nearTime()) {
			return tripCandidate{}, "ambiguous"
		}
	}
	if chosen.stop().scheduled < 0 {
		return tripCandidate{}, "insufficientEvidence"
	}
	return chosen, ""
}

func (c tripCandidate) nearTime() bool {
	at := c.stop().scheduled
	return at >= 0 && math.Abs(float64(c.clock-at)) <= ambiguitySeconds
}
