package vehiclepull

import (
	"slices"
	"strings"
	"time"

	"github.com/austeralabs/transitloom/internal/realtime"
)

// Report is all that a connection test returns. It never includes vehicle identities.
type Report struct {
	Stats       Stats `json:"stats"`
	HasSchedule bool  `json:"hasSchedule"`
}

type Status struct {
	Report
	Revision                                    string
	LastAttemptAt, LastSuccessAt, NextAttemptAt time.Time
	ErrorCode                                   string
}

type Snapshot struct {
	AsOf     time.Time
	Status   Status
	Vehicles []realtime.Vehicle
}

// Snapshot reads one configuration only. A pending first poll has a status and an empty list.
func (r *Runner) Snapshot(feedID, revision string) (Snapshot, bool) {
	r.mu.Lock()
	j := r.jobs[feedID]
	if j == nil || j.status.Revision != revision {
		r.mu.Unlock()
		return Snapshot{}, false
	}
	out := Snapshot{AsOf: time.Now(), Status: j.status}
	positions := j.list.positions
	r.mu.Unlock()

	// Each successful poll replaces the entire slice. Readers can filter the old one without the lock.
	out.Vehicles = make([]realtime.Vehicle, 0, len(positions))
	for _, v := range positions {
		if out.AsOf.Sub(v.Timestamp) <= realtime.StaleAfter {
			v.Bearing = copyValue(v.Bearing)
			v.SpeedMetersPerSecond = copyValue(v.SpeedMetersPerSecond)
			v.DelaySeconds = copyValue(v.DelaySeconds)
			v.StopUpdates = slices.Clone(v.StopUpdates)
			out.Vehicles = append(out.Vehicles, v)
		}
	}
	return out, true
}

func copyValue[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// Keep the decision about an equal or newer measurement, but only for IDs present in the latest complete response.
func mergePositions(previous, next []realtime.Vehicle, at time.Time) []realtime.Vehicle {
	slices.SortFunc(next, func(a, b realtime.Vehicle) int { return strings.Compare(a.ID, b.ID) })
	for i, v := range next {
		for len(previous) > 0 && previous[0].ID < v.ID {
			previous = previous[1:]
		}
		if len(previous) > 0 && previous[0].ID == v.ID && !previous[0].Timestamp.Before(v.Timestamp) {
			next[i] = previous[0]
		}
	}
	return slices.DeleteFunc(next, func(v realtime.Vehicle) bool { return at.Sub(v.Timestamp) > realtime.StaleAfter })
}
