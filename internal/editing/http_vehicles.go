package editing

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/austeralabs/transitloom/internal/feeds"
	"github.com/austeralabs/transitloom/internal/platform/auth"
	"github.com/austeralabs/transitloom/internal/platform/httpx"
	"github.com/austeralabs/transitloom/internal/vehiclepull"
)

type panelVehicle struct {
	ID           string    `json:"id"`
	Latitude     float64   `json:"latitude"`
	Longitude    float64   `json:"longitude"`
	RecordedAt   time.Time `json:"recordedAt"`
	Bearing      *float32  `json:"bearing"`
	SpeedKmh     *float32  `json:"speedKmh"`
	RouteID      *string   `json:"routeId"`
	RouteLabel   *string   `json:"routeLabel"`
	TripID       *string   `json:"tripId"`
	StopID       *string   `json:"stopId"`
	StopName     *string   `json:"stopName"`
	DelaySeconds *int      `json:"delaySeconds"`
	// Only the agency API explains its decisions. GPS vehicles have a trip or none.
	MatchStatus string `json:"matchStatus,omitempty"`
	MatchMethod string `json:"matchMethod,omitempty"`
	MatchReason string `json:"matchReason,omitempty"`
}

type vehicleSnapshot struct {
	AsOf time.Time `json:"asOf"`
	fleetSource
	Vehicles []panelVehicle `json:"vehicles"`
}

type fleetSource struct {
	Source       string        `json:"source"`
	SourceStatus *sourceStatus `json:"sourceStatus,omitempty"`
}

// A nil private snapshot selects GPS. Only the list needs the full GPS snapshot.
func (p *panel) panelFleet(ctx context.Context, feedID string) (fleetSource, *vehiclepull.Snapshot, error) {
	source, err := p.Feeds.VehicleSource(ctx, feedID)
	if errors.Is(err, feeds.ErrNotFound) || (err == nil && !source.Enabled) {
		return fleetSource{Source: "gps"}, nil, nil
	}
	if err != nil {
		return fleetSource{}, nil, err
	}
	snap := p.agencySnapshot(source)
	return fleetSource{Source: "agencyApi", SourceStatus: statusOf(snap.Status)}, &snap, nil
}

func (p *panel) listVehicles(w http.ResponseWriter, r *http.Request, _ *auth.User, feed *feeds.Feed) {
	source, snap, err := p.panelFleet(r.Context(), feed.ID)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if snap == nil {
		snap = &vehiclepull.Snapshot{}
		snap.AsOf, snap.Vehicles = p.Vehicles.Snapshot(feed.ID)
	}
	out := vehicleSnapshot{AsOf: snap.AsOf.UTC(), fleetSource: source, Vehicles: make([]panelVehicle, 0, len(snap.Vehicles))}
	for _, v := range snap.Vehicles {
		position := panelVehicle{
			ID: v.ID, Latitude: v.Latitude, Longitude: v.Longitude, RecordedAt: v.Timestamp.UTC(),
			Bearing: v.Bearing, RouteID: nonEmpty(v.RouteID), RouteLabel: nonEmpty(v.RouteLabel),
			TripID: nonEmpty(v.TripID), StopID: nonEmpty(v.CurrentStopID), StopName: nonEmpty(v.CurrentStopName),
			DelaySeconds: v.DelaySeconds,
			MatchStatus:  v.MatchStatus, MatchMethod: v.MatchMethod, MatchReason: v.MatchReason,
		}
		if v.SpeedMetersPerSecond != nil {
			kmh := *v.SpeedMetersPerSecond * 3.6
			position.SpeedKmh = &kmh
		}
		out.Vehicles = append(out.Vehicles, position)
	}
	httpx.OK(w, out)
}
