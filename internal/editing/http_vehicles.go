package editing

import (
	"net/http"
	"time"

	"github.com/austeralabs/transitloom/internal/feeds"
	"github.com/austeralabs/transitloom/internal/platform/auth"
	"github.com/austeralabs/transitloom/internal/platform/httpx"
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
}

type vehicleSnapshot struct {
	AsOf     time.Time      `json:"asOf"`
	Source   string         `json:"source"`
	Vehicles []panelVehicle `json:"vehicles"`
}

func (p *panel) listVehicles(w http.ResponseWriter, _ *http.Request, _ *auth.User, feed *feeds.Feed) {
	asOf, positions := p.Vehicles.Snapshot(feed.ID)
	out := vehicleSnapshot{AsOf: asOf.UTC(), Source: "gps", Vehicles: make([]panelVehicle, 0, len(positions))}
	for _, v := range positions {
		position := panelVehicle{
			ID: v.ID, Latitude: v.Latitude, Longitude: v.Longitude, RecordedAt: v.Timestamp.UTC(),
			Bearing: v.Bearing, RouteID: nonEmpty(v.RouteID), RouteLabel: nonEmpty(v.RouteLabel),
			TripID: nonEmpty(v.TripID), StopID: nonEmpty(v.CurrentStopID), StopName: nonEmpty(v.CurrentStopName),
			DelaySeconds: v.DelaySeconds,
		}
		if v.SpeedMetersPerSecond != nil {
			kmh := *v.SpeedMetersPerSecond * 3.6
			position.SpeedKmh = &kmh
		}
		out.Vehicles = append(out.Vehicles, position)
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.OK(w, out)
}
