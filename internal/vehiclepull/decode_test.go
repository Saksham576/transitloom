package vehiclepull

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/austeralabs/transitloom/internal/realtime"
)

var now = time.Date(2026, 12, 18, 6, 12, 3, 0, time.UTC)

func TestDecodeSnapshot(t *testing.T) {
	body := []byte(`{"extra": {"version":1}, "vehicles":[
		{"id":"arac-104","latitude":38.4189,"longitude":27.1287,"recordedAt":"2026-12-18T09:12:00+03:00",
		 "line":"M1","tripId":"T1","speedKmh":36,"bearing":0,"extra":[1]},
		{"id":"arac-105","latitude":38.4195,"longitude":27.1293,"recordedAt":"2026-12-18T06:12:03Z"}
	]}`)
	reports, stats, err := DecodeSnapshot(body, now)
	if err != nil || stats != (Stats{Total: 2, Valid: 2}) || len(reports) != 2 {
		t.Fatalf("reports %v, stats %+v, err %v", reports, stats, err)
	}
	a, b := reports[0], reports[1]
	if a.ID != "arac-104" || a.Latitude != 38.4189 || a.Longitude != 27.1287 || a.Line != "M1" || a.TripID != "T1" ||
		a.RecordedAt == nil || !a.RecordedAt.Equal(now.Add(-3*time.Second)) || a.SpeedKmh == nil || *a.SpeedKmh != 36 || a.Bearing == nil || *a.Bearing != 0 {
		t.Fatalf("first report %+v", a)
	}
	if b.ID != "arac-105" || b.RecordedAt == nil || !b.RecordedAt.Equal(now) || b.Bearing != nil || b.SpeedKmh != nil {
		t.Fatalf("second report %+v", b)
	}
}

func snapshot(rows ...string) []byte {
	return []byte(`{"vehicles":[` + strings.Join(rows, ",") + `]}`)
}

func row(id string, at time.Time) string {
	return fmt.Sprintf(`{"id":%q,"latitude":0,"longitude":0,"recordedAt":%q}`, id, at.Format(time.RFC3339Nano))
}

func TestDecodeSnapshotRejectsBrokenLists(t *testing.T) {
	first := row("bus", now)
	for _, input := range []string{"", "null", "[]", "{}", `{"vehicles":null}`, `{"vehicles":{}}`, `{"vehicles":[]}{ }`,
		`{"vehicles":[],"vehicles":[]}`, `{"vehicles":[]`, `{"vehicles":[]}garbage`} {
		if reports, _, err := DecodeSnapshot([]byte(input), now); err == nil || reports != nil {
			t.Errorf("accepted %q", input)
		}
	}
	for name, bad := range map[string]string{
		"null":             "null",
		"empty":            "{}",
		"missing id":       `{"latitude":0,"longitude":0,"recordedAt":"2026-12-18T06:12:03Z"}`,
		"blank":            row("", now),
		"padding":          row(" bus", now),
		"too long":         row(strings.Repeat("ç", 101), now),
		"duplicate":        first,
		"duplicate stale":  row("bus", now.Add(-time.Hour)),
		"repeated key":     strings.Replace(first, `"id":"bus"`, `"id":"bus","id":"x"`, 1),
		"missing latitude": `{"id":"x","longitude":0,"recordedAt":"2026-12-18T06:12:03Z"}`,
		"null longitude":   `{"id":"x","latitude":0,"longitude":null,"recordedAt":"2026-12-18T06:12:03Z"}`,
		"latitude":         strings.Replace(row("x", now), `"latitude":0`, `"latitude":90.01`, 1),
		"longitude":        strings.Replace(row("x", now), `"longitude":0`, `"longitude":-180.1`, 1),
		"string latitude":  strings.Replace(row("x", now), `"latitude":0`, `"latitude":"0"`, 1),
		"push alias":       strings.Replace(row("x", now), "recordedAt", "timestamp", 1),
		"null time":        `{"id":"x","latitude":0,"longitude":0,"recordedAt":null}`,
		"missing zone":     strings.Replace(row("x", now), "03Z", "03", 1),
		"bad offset":       strings.Replace(row("x", now), "03Z", "03+24:00", 1),
		"invalid UTF-8":    strings.Replace(row("x", now), "x", "\xff", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if got, _, err := DecodeSnapshot(snapshot(first, bad), now); err == nil || got != nil {
				t.Fatalf("returned partial or invalid list %+v, err %v", got, err)
			}
		})
	}
}

func TestDecodeSnapshotTimeWindow(t *testing.T) {
	old := row("old", now.Add(-5*time.Minute-time.Nanosecond))
	future := row("future", now.Add(2*time.Minute+time.Nanosecond))
	got, stats, err := DecodeSnapshot(snapshot(old, row("left", now.Add(-5*time.Minute)), future, row("right", now.Add(2*time.Minute))), now)
	if err != nil || stats != (Stats{Total: 4, Valid: 2, Stale: 1, Future: 1}) || len(got) != 2 || got[0].ID != "left" || got[1].ID != "right" {
		t.Fatalf("got %+v, stats %+v, err %v", got, stats, err)
	}
	got, stats, err = DecodeSnapshot(snapshot(old, future), now)
	if !errors.Is(err, ErrNoCurrentPositions) || got != nil || stats != (Stats{Total: 2, Stale: 1, Future: 1}) {
		t.Fatalf("out of window: %+v, %+v, %v", got, stats, err)
	}
	got, stats, err = DecodeSnapshot(snapshot(), now)
	if err != nil || len(got) != 0 || stats != (Stats{}) {
		t.Fatalf("empty list: %+v, %+v, %v", got, stats, err)
	}
}

func TestDecodeSnapshotPositionAndMotion(t *testing.T) {
	for _, tc := range []struct {
		speed, bearing string
		known          bool
	}{
		{"0", "360", true}, {"200", "0", true}, {"null", "null", false}, {"-1", "361", false}, {"201", "-1", false}, {`"fast"`, `"north"`, false},
	} {
		input := fmt.Sprintf(`{"id":%q,"latitude":-90,"longitude":180,"recordedAt":"2026-12-18T06:12:03Z","speedKmh":%s,"bearing":%s}`, strings.Repeat("ş", 100), tc.speed, tc.bearing)
		got, _, err := DecodeSnapshot(snapshot(input), now)
		if err != nil || len(got) != 1 || (got[0].SpeedKmh != nil) != tc.known || (got[0].Bearing != nil) != tc.known {
			t.Fatalf("motion %+v: %+v, %v", tc, got, err)
		}
	}
}

func TestDecodeSnapshotLimits(t *testing.T) {
	rows := make([]string, 2001)
	for i := range rows {
		rows[i] = row(fmt.Sprint(i), now)
	}
	if got, _, err := DecodeSnapshot(snapshot(rows[:2000]...), now); err != nil || len(got) != 2000 {
		t.Fatalf("2000 rows: %d, %v", len(got), err)
	}
	if got, _, err := DecodeSnapshot(snapshot(rows...), now); !errors.Is(err, ErrSnapshotTooLarge) || got != nil {
		t.Fatal("accepted more than 2000 rows")
	}
	body := snapshot()
	body = append(body, strings.Repeat(" ", (5<<20)-len(body))...)
	if _, _, err := DecodeSnapshot(body, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := DecodeSnapshot(append(body, ' '), now); !errors.Is(err, ErrSnapshotTooLarge) {
		t.Fatal("accepted more than 5 MiB")
	}
}

func TestPrepareSnapshotWithoutSchedule(t *testing.T) {
	store := realtime.NewStore(time.Now)
	recorded := now.Add(-time.Minute)
	got, stats, err := PrepareSnapshot(t.Context(), store, "", snapshot(row("x", recorded)), now)
	if err != nil || len(got) != 1 || !got[0].Timestamp.Equal(recorded) || got[0].TripID != "" || stats != (Stats{Total: 1, Valid: 1}) {
		t.Fatalf("unmatched: %+v, %+v, %v", got, stats, err)
	}
	got, stats, err = PrepareSnapshot(t.Context(), store, "", snapshot(), now)
	if err != nil || got == nil || len(got) != 0 || stats != (Stats{}) {
		t.Errorf("explicit empty snapshot: %#v, %+v, %v", got, stats, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, body := range [][]byte{snapshot(), snapshot(row("x", recorded))} {
		if got, _, err := PrepareSnapshot(ctx, store, "", body, now); !errors.Is(err, context.Canceled) || got != nil {
			t.Errorf("canceled snapshot: %#v, %v", got, err)
		}
	}
}

func TestDecodeServiceStatus(t *testing.T) {
	for _, tc := range []struct{ field, want string }{
		{"", "unknown"},
		{`,"serviceStatus":"unknown"`, "unknown"},
		{`,"serviceStatus":"inService"`, "inService"},
		{`,"serviceStatus":"outOfService"`, "outOfService"},
		{`,"serviceStatus":"off"`, "invalid"},
		{`,"serviceStatus":""`, "invalid"},
		{`,"serviceStatus":null`, "invalid"},
		{`,"serviceStatus":false`, "invalid"},
		{`,"serviceStatus":{"value":"inService"}`, "invalid"},
	} {
		input := strings.TrimSuffix(row("bus", now), "}") + tc.field + "}"
		got, stats, err := DecodeSnapshot(snapshot(input, row("other", now)), now)
		if err != nil || len(got) != 2 || stats.Valid != 2 || got[0].ServiceStatus != tc.want || got[1].ServiceStatus != "unknown" {
			t.Errorf("%s: want %q, got %+v (%v)", tc.field, tc.want, got, err)
		}
	}
	for _, field := range []string{`,"serviceStatus":`, `,"serviceStatus":"unknown","serviceStatus":"outOfService"`} {
		input := strings.TrimSuffix(row("bus", now), "}") + field + "}"
		if got, _, err := DecodeSnapshot(snapshot(input), now); !errors.Is(err, ErrInvalidSnapshot) || got != nil {
			t.Fatalf("accepted invalid status field %s", field)
		}
	}
}
