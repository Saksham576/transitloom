package editing

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/austeralabs/transitloom/internal/feeds"
	"github.com/austeralabs/transitloom/internal/platform/auth"
	"github.com/austeralabs/transitloom/internal/platform/httpx"
	"github.com/austeralabs/transitloom/internal/vehiclepull"
)

type sourceStore interface {
	VehicleSource(context.Context, string) (*feeds.VehicleSource, error)
	PrepareVehicleSource(context.Context, feeds.VehicleSourceChange, string) (*feeds.VehicleSource, error)
	SaveVehicleSource(context.Context, feeds.VehicleSourceChange, string) (*feeds.VehicleSource, error)
	DeleteVehicleSource(context.Context, string, string) error
}

type PanelVehicleSources interface {
	Apply(feeds.VehicleSource)
	Remove(string)
	Probe(context.Context, feeds.VehicleSource) (vehiclepull.Report, error)
	Snapshot(feedID, revision string) (vehiclepull.Snapshot, bool)
}

type sourceStatus struct {
	vehiclepull.Report
	Revision      string     `json:"revision"`
	State         string     `json:"state"`
	LastAttemptAt *time.Time `json:"lastAttemptAt"`
	LastSuccessAt *time.Time `json:"lastSuccessAt"`
	NextAttemptAt *time.Time `json:"nextAttemptAt"`
	ErrorCode     *string    `json:"errorCode"`
}

func sourceTime(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	utc := at.UTC()
	return &utc
}

func statusOf(s vehiclepull.Status) *sourceStatus {
	state := "waiting"
	if s.ErrorCode != "" {
		state = "error"
	} else if !s.LastSuccessAt.IsZero() {
		state = "live"
	}
	return &sourceStatus{
		Report: s.Report, Revision: s.Revision, State: state, ErrorCode: nonEmpty(s.ErrorCode),
		LastAttemptAt: sourceTime(s.LastAttemptAt), LastSuccessAt: sourceTime(s.LastSuccessAt), NextAttemptAt: sourceTime(s.NextAttemptAt),
	}
}

// The database selects the source even while the runner is starting or switching revisions.
func (p *panel) agencySnapshot(source *feeds.VehicleSource) vehiclepull.Snapshot {
	snapshot, ok := p.VehicleSources.Snapshot(source.FeedID, source.Revision)
	if !ok {
		return vehiclepull.Snapshot{AsOf: time.Now(), Status: vehiclepull.Status{Revision: source.Revision}}
	}
	return snapshot
}

type sourceView struct {
	Configured bool `json:"configured"`
	*feeds.VehicleSource
	SourceStatus *sourceStatus `json:"sourceStatus,omitempty"`
}

func (p *panel) writeSource(w http.ResponseWriter, source *feeds.VehicleSource) {
	view := sourceView{Configured: true, VehicleSource: source}
	if source.Enabled {
		view.SourceStatus = statusOf(p.agencySnapshot(source).Status)
	}
	w.Header().Set("ETag", `"`+source.Revision+`"`)
	httpx.OK(w, view)
}

func (p *panel) getVehicleSource(w http.ResponseWriter, r *http.Request, _ *auth.User, feed *feeds.Feed) {
	s, err := p.Feeds.VehicleSource(r.Context(), feed.ID)
	if errors.Is(err, feeds.ErrNotFound) {
		httpx.OK(w, sourceView{})
		return
	}
	if err != nil {
		sourceError(w, r, err)
		return
	}
	p.writeSource(w, s)
}

func sourceError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, feeds.ErrNotFound):
		httpx.NotFound(w)
	case errors.Is(err, feeds.ErrVehicleSourceConflict):
		httpx.Error(w, http.StatusConflict, "The vehicle source changed. Reload the settings and try again.")
	case errors.Is(err, feeds.ErrVehicleSecretRequired):
		httpx.BadRequest(w, "Enter a new credential for this vehicle source.")
	case errors.Is(err, feeds.ErrVehicleSecretUnavailable):
		httpx.Error(w, http.StatusUnprocessableEntity, "The server cannot use this vehicle source credential. Check the encryption key.")
	case errors.Is(err, feeds.ErrInvalidVehicleSource):
		httpx.BadRequest(w, "Check the public HTTPS address, authentication method and polling interval.")
	default:
		httpx.Internal(w, r, err)
	}
}

// The feed ID always comes from the authorized route. A probe also accepts a draft without an interval.
func readSourceChange(w http.ResponseWriter, r *http.Request, feedID string, probe bool) (feeds.VehicleSourceChange, string, bool) {
	var body struct {
		Enabled         *bool  `json:"enabled"`
		URL             string `json:"url"`
		AuthKind        string `json:"authKind"`
		IntervalSeconds *int   `json:"intervalSeconds"`
		Revision        string `json:"revision"`
		Secret          string `json:"secret"`
	}
	if !httpx.Decode(w, r, &body) {
		return feeds.VehicleSourceChange{}, "", false
	}
	if !probe && (body.Enabled == nil || body.IntervalSeconds == nil) {
		sourceError(w, r, feeds.ErrInvalidVehicleSource)
		return feeds.VehicleSourceChange{}, "", false
	}
	interval := 30
	if body.IntervalSeconds != nil {
		interval = *body.IntervalSeconds
	}
	return feeds.VehicleSourceChange{VehicleSourceSettings: feeds.VehicleSourceSettings{
		FeedID: feedID, Enabled: probe || *body.Enabled, URL: body.URL, AuthKind: body.AuthKind, IntervalSeconds: interval,
	}, Secret: body.Secret}, body.Revision, true
}

func (p *panel) saveVehicleSource(w http.ResponseWriter, r *http.Request, user *auth.User, feed *feeds.Feed) {
	change, revision, ok := readSourceChange(w, r, feed.ID, false)
	if !ok {
		return
	}
	s, err := p.Feeds.SaveVehicleSource(r.Context(), change, revision)
	if err != nil {
		sourceError(w, r, err)
		return
	}
	p.VehicleSources.Apply(*s)
	action := "vehicle_source_saved"
	if !s.Enabled {
		action = "vehicle_source_disabled"
	}
	if p.audit(w, r, user, &feed.ID, action, "", nil) {
		p.writeSource(w, s)
	}
}

func (p *panel) deleteVehicleSource(w http.ResponseWriter, r *http.Request, user *auth.User, feed *feeds.Feed) {
	revision := strings.TrimSpace(r.Header.Get("If-Match"))
	if len(revision) >= 2 && revision[0] == '"' && revision[len(revision)-1] == '"' {
		revision = revision[1 : len(revision)-1]
	}
	if err := p.Feeds.DeleteVehicleSource(r.Context(), feed.ID, revision); err != nil {
		sourceError(w, r, err)
		return
	}
	p.VehicleSources.Remove(feed.ID)
	if p.audit(w, r, user, &feed.ID, "vehicle_source_deleted", "", nil) {
		httpx.NoContent(w)
	}
}

func (p *panel) testVehicleSource(w http.ResponseWriter, r *http.Request, _ *auth.User, feed *feeds.Feed) {
	change, revision, ok := readSourceChange(w, r, feed.ID, true)
	if !ok {
		return
	}
	draft, err := p.Feeds.PrepareVehicleSource(r.Context(), change, revision)
	if err != nil {
		sourceError(w, r, err)
		return
	}
	report, err := p.VehicleSources.Probe(r.Context(), *draft)
	if err != nil {
		code := "unavailable"
		var failure *vehiclepull.FetchError
		if errors.As(err, &failure) {
			code = failure.Code
		}
		httpx.JSON(w, http.StatusUnprocessableEntity, struct {
			vehiclepull.Report
			Error     string `json:"error"`
			ErrorCode string `json:"errorCode"`
		}{report, "The agency vehicle API test failed.", code})
		return
	}
	httpx.OK(w, report)
}
