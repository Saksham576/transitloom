package editing

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/austeralabs/transitloom/internal/feeds"
	"github.com/austeralabs/transitloom/internal/platform/auth"
	"github.com/austeralabs/transitloom/internal/platform/config"
	"github.com/austeralabs/transitloom/internal/platform/dbtest"
	"github.com/austeralabs/transitloom/internal/platform/httpx"
	"github.com/austeralabs/transitloom/internal/platform/ids"
	"github.com/austeralabs/transitloom/internal/publishing"
	"github.com/austeralabs/transitloom/internal/realtime"
	"github.com/austeralabs/transitloom/internal/vehiclepull"
)

type sourceHarness struct {
	t                  *testing.T
	mux                *http.ServeMux
	editor, admin      *auth.User
	id, other, foreign string
	feeds              *feeds.Module
	gps                *trackedGPS
	creds              *vehiclepull.Credentials
	current            *feeds.VehicleSource
	snap               vehiclepull.Snapshot
	actions            []string
	probes             int
	probeError         error
}

type trackedGPS struct {
	*realtime.Store
	snapshots int
}

func (g *trackedGPS) Snapshot(id string) (time.Time, []realtime.Vehicle) {
	g.snapshots++
	return g.Store.Snapshot(id)
}

func newSourceHarness(t *testing.T) *sourceHarness {
	t.Helper()
	pool := dbtest.New(t, feeds.Migrations(), Migrations())
	cfg := config.Config{DataDir: t.TempDir()}
	m := feeds.New(pool, cfg)
	key := filepath.Join(cfg.DataDir, "test.key")
	if err := os.WriteFile(key, bytes.Repeat([]byte{9}, 32), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := vehiclepull.LoadCredentials(key)
	if err != nil {
		t.Fatal(err)
	}
	m.VehicleSecrets = c
	city := ids.New()
	h := &sourceHarness{t: t, mux: http.NewServeMux(), feeds: m, creds: c, gps: &trackedGPS{Store: realtime.NewStore(time.Now)}}
	h.id = createSourceFeed(t, m, city, "Bus")
	h.other = createSourceFeed(t, m, city, "Other")
	h.foreign = createSourceFeed(t, m, ids.New(), "Bus")
	h.editor = &auth.User{Role: auth.RoleEditor, CityID: city, FeedIDs: []string{h.id}}
	h.admin = &auth.User{Role: auth.RoleAdmin, CityID: city}
	require := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if auth.UserFrom(r.Context()) == nil {
				httpx.Unauthorized(w)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	pub := fakePublishing{release: &publishing.Release{Feeds: []publishing.ReleaseFeed{{Name: "Bus"}}}}
	New(pool, m, cfg).Routes(h.mux, require, PanelDeps{Feeds: m, Audit: h, Publishing: pub, Vehicles: h.gps, VehicleSources: h})
	return h
}

func createSourceFeed(t *testing.T, m *feeds.Module, city, name string) string {
	t.Helper()
	f, err := m.Create(t.Context(), city, name)
	if err != nil {
		t.Fatal(err)
	}
	return f.ID
}

func (h *sourceHarness) Record(_ context.Context, city, _ string, id *string, action, subject string, details any) error {
	if city != h.editor.CityID || id == nil || *id != h.id || subject != "" || details != nil {
		h.t.Fatal("audit should contain only the agency and action")
	}
	h.actions = append(h.actions, action)
	return nil
}
func (h *sourceHarness) Apply(s feeds.VehicleSource) { h.current = &s; h.snap = vehiclepull.Snapshot{} }
func (h *sourceHarness) Remove(id string) {
	if id != h.id {
		h.t.Fatal("wrong source removed")
	}
	h.current = nil
}
func (h *sourceHarness) Snapshot(id, revision string) (vehiclepull.Snapshot, bool) {
	if id != h.id || h.current == nil || h.current.Revision != revision {
		h.t.Fatal("unexpected snapshot request")
	}
	return h.snap, h.snap.Status.Revision == revision
}
func (h *sourceHarness) Probe(ctx context.Context, s feeds.VehicleSource) (vehiclepull.Report, error) {
	h.probes++
	req, err := h.creds.NewRequest(ctx, s)
	if err != nil || req.Header.Get("Authorization") != "Bearer test-secret" || s.FeedID != h.id {
		h.t.Fatal("draft credential did not match target")
	}
	if h.probeError != nil {
		return vehiclepull.Report{}, h.probeError
	}
	return vehiclepull.Report{Stats: vehiclepull.Stats{Total: 5, Valid: 3, Stale: 1, Future: 1, Matched: 2, Uncertain: 1}, HasSchedule: true}, nil
}

func (h *sourceHarness) request(user *auth.User, method, id, suffix string, body any, match string, want int) *httptest.ResponseRecorder {
	h.t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		h.t.Fatal(err)
	}
	req := httptest.NewRequest(method, "/admin/v1/feeds/"+id+"/"+suffix, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	if match != "" {
		req.Header.Set("If-Match", match)
	}
	if user != nil {
		req = req.WithContext(auth.WithUser(req.Context(), user))
	}
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	if rec.Code != want || rec.Header().Get("Cache-Control") != "no-store" {
		h.t.Fatalf("%s %s: got %d, want %d, cache %q", method, suffix, rec.Code, want, rec.Header().Get("Cache-Control"))
	}
	if strings.Contains(rec.Body.String(), "test-secret") || strings.Contains(strings.ToLower(rec.Body.String()), "ciphertext") {
		h.t.Fatal("response exposed credentials")
	}
	return rec
}

func sourceBody() map[string]any {
	return map[string]any{"url": "https://203.0.113.7/positions", "authKind": "bearer", "secret": "test-secret", "enabled": true, "intervalSeconds": 30}
}

func TestVehicleSourceAccess(t *testing.T) {
	h := newSourceHarness(t)
	for _, route := range []struct{ method, path string }{{"GET", "vehicle-source"}, {"PUT", "vehicle-source"}, {"DELETE", "vehicle-source"}, {"POST", "vehicle-source/test"}, {"GET", "vehicles"}, {"GET", "service-alerts"}} {
		for _, tc := range []struct {
			user   *auth.User
			id     string
			status int
		}{{nil, h.id, 401}, {h.editor, h.other, 404}, {h.admin, h.foreign, 404}, {h.editor, h.foreign, 404}, {h.admin, "bad", 404}, {h.admin, ids.New(), 404}} {
			h.request(tc.user, route.method, tc.id, route.path, sourceBody(), "", tc.status)
		}
	}
	rec := h.request(h.admin, "GET", h.other, "vehicle-source", nil, "", 200)
	if strings.TrimSpace(rec.Body.String()) != `{"configured":false}` || h.probes != 0 || len(h.actions) != 0 {
		t.Fatal("unexpected source settings or side effects")
	}
}

func TestProbeHasNoSideEffects(t *testing.T) {
	h := newSourceHarness(t)
	body := sourceBody()
	for _, saved := range []bool{false, true} {
		if saved {
			h.request(h.editor, "PUT", h.id, "vehicle-source", body, "", 200)
			delete(body, "secret")
			body["revision"] = h.current.Revision
		}
		before := h.current
		rec := h.request(h.editor, "POST", h.id, "vehicle-source/test", body, "", 200)
		var result struct {
			Stats       vehiclepull.Stats
			HasSchedule bool
		}
		decode(t, rec, 200, &result)
		if result.Stats.Total != 5 || result.Stats.Matched != 2 || !result.HasSchedule || strings.Contains(rec.Body.String(), "https") || strings.Contains(rec.Body.String(), "vehicles") {
			t.Fatal("expected only aggregate probe information")
		}
		if before != h.current || (!saved && len(h.actions) != 0) || (saved && len(h.actions) != 1) {
			t.Fatal("probe changed configuration or scheduler")
		}
		s, err := h.feeds.VehicleSource(t.Context(), h.id)
		if (!saved && err != feeds.ErrNotFound) || (saved && (err != nil || s.Revision != before.Revision)) {
			t.Fatal("probe saved draft")
		}
	}
	h.probeError = &vehiclepull.FetchError{Code: "unauthorized"}
	rec := h.request(h.editor, "POST", h.id, "vehicle-source/test", body, "", 422)
	if !strings.Contains(rec.Body.String(), `"errorCode":"unauthorized"`) {
		t.Fatal("lost provider failure code")
	}
	body["url"] = "https://203.0.113.7/other"
	h.request(h.editor, "POST", h.id, "vehicle-source/test", body, "", 400)
	body["url"] = "https://127.0.0.1/api"
	body["secret"] = "test-secret"
	h.request(h.editor, "POST", h.id, "vehicle-source/test", body, "", 400)
	if h.probes != 3 {
		t.Fatal("sent a request despite invalid draft")
	}
}

func TestPanelSourceDoesNotMarkPublicRealtime(t *testing.T) {
	h := newSourceHarness(t)
	h.request(h.editor, "PUT", h.id, "vehicle-source", sourceBody(), "", 200)
	now := time.Now()
	h.snap = vehiclepull.Snapshot{
		AsOf: now, Status: vehiclepull.Status{Revision: h.current.Revision, LastSuccessAt: now},
		Vehicles: []realtime.Vehicle{{ID: "private", Timestamp: now}},
	}
	for _, gps := range []bool{false, true} {
		if gps {
			h.gps.Upsert(h.id, "", []realtime.VehicleReport{{ID: "public", Latitude: 41}})
		}
		req := httptest.NewRequest("GET", "/admin/v1/feeds", nil)
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, req.WithContext(auth.WithUser(req.Context(), h.editor)))
		var list []adminFeed
		decode(t, rec, 200, &list)
		if len(list) != 1 || list[0].ID != h.id || !list[0].Published || list[0].Realtime != gps {
			t.Fatalf("unexpected public indicator with GPS=%v: %+v", gps, list)
		}
	}
}

func TestPanelFleetDecisions(t *testing.T) {
	h := newSourceHarness(t)
	h.request(h.editor, "PUT", h.id, "vehicle-source", sourceBody(), "", 200)
	now := time.Now()
	h.snap = vehiclepull.Snapshot{
		AsOf: now, Status: vehiclepull.Status{Revision: h.current.Revision, LastSuccessAt: now},
		Vehicles: []realtime.Vehicle{
			{ID: "A", TripID: "T1", MatchStatus: realtime.Matched, MatchMethod: "continuity", ServiceDay: 20261225},
			{ID: "B", MatchStatus: realtime.Uncertain, MatchMethod: "none", MatchReason: "ambiguous"},
			{ID: "C", MatchStatus: realtime.Unmatched, MatchMethod: "none", MatchReason: "noCandidate"},
			{ID: "D", MatchStatus: realtime.OffDuty, MatchMethod: "none", MatchReason: "reportedOffDuty"},
		},
	}
	for _, path := range []string{"vehicles", "service-alerts"} {
		h.request(nil, "GET", h.id, path, nil, "", 401)
		h.request(h.editor, "GET", h.other, path, nil, "", 404)
		h.request(h.admin, "GET", h.foreign, path, nil, "", 404)
	}
	rec := h.request(h.editor, "GET", h.id, "vehicles", nil, "", 200)
	var fleet struct{ Vehicles []panelVehicle }
	decode(t, rec, 200, &fleet)
	if len(fleet.Vehicles) != 4 || strings.Contains(strings.ToLower(rec.Body.String()), "serviceday") {
		t.Fatalf("fleet: %s", rec.Body)
	}
	for i, want := range h.snap.Vehicles {
		v := fleet.Vehicles[i]
		if v.ID != want.ID || v.MatchStatus != want.MatchStatus || v.MatchMethod != want.MatchMethod || v.MatchReason != want.MatchReason || (v.TripID != nil) != (i == 0) {
			t.Errorf("vehicle %d: %+v", i, v)
		}
	}
	var summary struct {
		ActiveVehicles, MatchedVehicles, UncertainVehicles, UnmatchedVehicles, OffDutyVehicles int
	}
	decode(t, h.request(h.editor, "GET", h.id, "service-alerts", nil, "", 200), 200, &summary)
	if summary.ActiveVehicles != 4 || summary.MatchedVehicles != 1 || summary.UncertainVehicles != 1 || summary.UnmatchedVehicles != 1 || summary.OffDutyVehicles != 1 {
		t.Fatalf("summary: %+v", summary)
	}

	// GPS answers stay as they were.
	body := sourceBody()
	body["enabled"], body["revision"] = false, h.current.Revision
	h.request(h.editor, "PUT", h.id, "vehicle-source", body, "", 200)
	h.gps.Upsert(h.id, "", []realtime.VehicleReport{{ID: "A", Latitude: 41}})
	for _, path := range []string{"vehicles", "service-alerts"} {
		if text := h.request(h.editor, "GET", h.id, path, nil, "", 200).Body.String(); strings.Contains(text, "matchStatus") || strings.Contains(text, "uncertainVehicles") {
			t.Errorf("GPS %s gained agency fields: %s", path, text)
		}
	}
}

func TestVehicleSourceLifecycle(t *testing.T) {
	h := newSourceHarness(t)
	body := sourceBody()
	delete(body, "enabled")
	h.request(h.editor, "PUT", h.id, "vehicle-source", body, "", 400)
	body["enabled"] = true
	rec := h.request(h.editor, "PUT", h.id, "vehicle-source", body, "", 200)
	var settings struct {
		Configured, Enabled, HasSecret bool
		Revision, URL, AuthKind        string
		IntervalSeconds                int
	}
	decode(t, rec, 200, &settings)
	if !settings.Configured || !settings.Enabled || !settings.HasSecret || settings.URL != body["url"] || settings.AuthKind != "bearer" || settings.IntervalSeconds != 30 || h.current == nil || settings.Revision != h.current.Revision {
		t.Fatal("saved source not activated")
	}
	get := h.request(h.admin, "GET", h.id, "vehicle-source", nil, "", 200)
	etag := get.Header().Get("ETag")
	if etag != `"`+settings.Revision+`"` {
		t.Fatal("missing revision ETag")
	}
	h.request(h.admin, "PUT", h.id, "vehicle-source", body, "", 409)
	h.request(h.admin, "DELETE", h.id, "vehicle-source", nil, "", 409)
	body["revision"] = ids.New()
	h.request(h.admin, "PUT", h.id, "vehicle-source", body, "", 409)
	if h.current.Revision != settings.Revision {
		t.Fatal("stale save applied")
	}
	h.gps.Upsert(h.id, "", []realtime.VehicleReport{{ID: "A", Latitude: 41}})
	read := func(source, state string, lat float64, active, matched int) {
		t.Helper()
		type sourceState struct {
			State, Revision, ErrorCode string
			LastSuccessAt              *time.Time
		}
		var fleet struct {
			Source       string
			SourceStatus *sourceState
			Vehicles     []panelVehicle
		}
		var summary struct {
			Source                          string
			SourceStatus                    *sourceState
			ActiveVehicles, MatchedVehicles int
		}
		decode(t, h.request(h.editor, "GET", h.id, "vehicles", nil, "", 200), 200, &fleet)
		snapshots := h.gps.snapshots
		decode(t, h.request(h.admin, "GET", h.id, "service-alerts", nil, "", 200), 200, &summary)
		if snapshots != h.gps.snapshots {
			t.Fatal("summary loaded the entire GPS fleet")
		}
		if fleet.Source != source || summary.Source != source || fleet.Vehicles == nil || len(fleet.Vehicles) != active || summary.ActiveVehicles != active || summary.MatchedVehicles != matched {
			t.Fatalf("inconsistent fleet: %+v, summary %+v", fleet, summary)
		}
		if active > 0 && fleet.Vehicles[0].Latitude != lat {
			t.Fatal("wrong position for shared ID")
		}
		for _, status := range []*sourceState{fleet.SourceStatus, summary.SourceStatus} {
			if state == "" {
				if status != nil {
					t.Fatal("leaked old source status")
				}
				continue
			}
			if status == nil || status.State != state || status.Revision != settings.Revision {
				t.Fatalf("status %+v", status)
			}
			if state == "error" && (status.LastSuccessAt == nil || status.ErrorCode != "timeout") {
				t.Fatal("lost stale data warning")
			}
		}
	}
	read("agencyApi", "waiting", 0, 0, 0)
	now := time.Now()
	h.snap = vehiclepull.Snapshot{AsOf: now, Status: vehiclepull.Status{Revision: settings.Revision, LastAttemptAt: now, LastSuccessAt: now, NextAttemptAt: now.Add(30 * time.Second)}, Vehicles: []realtime.Vehicle{{ID: "A", Latitude: 39, TripID: "T", MatchStatus: realtime.Matched, Timestamp: now}, {ID: "B", Timestamp: now}}}
	read("agencyApi", "live", 39, 2, 1)
	h.snap.Status.ErrorCode = "timeout"
	read("agencyApi", "error", 39, 2, 1)
	h.feeds.VehicleSecrets = nil
	body["revision"] = settings.Revision
	body["enabled"] = false
	delete(body, "secret")
	h.request(h.admin, "PUT", h.id, "vehicle-source", body, "", 200)
	if h.current == nil || h.current.Enabled || h.current.Revision == settings.Revision {
		t.Fatal("disable did not reach scheduler")
	}
	read("gps", "", 41, 1, 0)
	h.request(h.editor, "DELETE", h.id, "vehicle-source", nil, etag, 409)
	h.request(h.editor, "DELETE", h.id, "vehicle-source", nil, `"`+h.current.Revision+`"`, 204)
	if h.current != nil || !slices.Equal(h.actions, []string{"vehicle_source_saved", "vehicle_source_disabled", "vehicle_source_deleted"}) {
		t.Fatalf("delete or audit: %+v", h.actions)
	}
	read("gps", "", 41, 1, 0)
}
