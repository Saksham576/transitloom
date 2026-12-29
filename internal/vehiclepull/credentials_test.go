package vehiclepull

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/austeralabs/transitloom/internal/feeds"
	"github.com/austeralabs/transitloom/internal/platform/config"
	"github.com/austeralabs/transitloom/internal/platform/dbtest"
	"github.com/austeralabs/transitloom/internal/platform/ids"
)

func keyFile(t *testing.T, value byte, n int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "source.key")
	if err := os.WriteFile(path, bytes.Repeat([]byte{value}, n), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func credentials(t *testing.T, path string) *Credentials {
	t.Helper()
	c, err := LoadCredentials(path)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func settings() feeds.VehicleSourceSettings {
	return feeds.VehicleSourceSettings{FeedID: ids.New(), URL: "https://203.0.113.7/fleet", AuthKind: feeds.AuthBearer, Enabled: true, IntervalSeconds: 30}
}

func TestVehicleSourceKeyFile(t *testing.T) {
	t.Setenv("TRANSITLOOM_DATABASE_URL", "postgres://localhost/test")
	path := keyFile(t, 1, 32)
	t.Setenv("TRANSITLOOM_VEHICLE_SOURCE_KEY_FILE", path)
	cfg, err := config.Load()
	if err != nil || cfg.VehicleSourceKeyFile != path {
		t.Fatalf("key file configuration: %v", err)
	}
	for _, p := range []string{path + ".absent", keyFile(t, 2, 31), keyFile(t, 3, 33), "/dev/zero"} {
		if _, err := LoadCredentials(p); !errors.Is(err, feeds.ErrVehicleSecretUnavailable) {
			t.Errorf("key file: %v", err)
		}
	}
	c := credentials(t, "")
	s := settings()
	if _, err := c.Protect(s, "token", nil); !errors.Is(err, feeds.ErrVehicleSecretUnavailable) {
		t.Fatal("missing key accepted")
	}
	s.AuthKind = feeds.AuthNone
	req, err := c.NewRequest(t.Context(), feeds.VehicleSource{VehicleSourceSettings: s})
	if err != nil || len(req.Header) != 0 {
		t.Fatalf("public source without a key: %v", err)
	}
}

func TestSecretBoundToDestination(t *testing.T) {
	key := keyFile(t, 1, 32)
	c := credentials(t, key)
	s := settings()
	const secret = "sample-test-token"
	first, err := c.Protect(s, secret, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.Protect(s, secret, nil)
	if err != nil || bytes.Equal(first, second) || bytes.Contains(first, []byte(secret)) {
		t.Fatal("missing randomized encryption")
	}
	source := feeds.VehicleSource{VehicleSourceSettings: s, SecretCiphertext: first, HasSecret: true}
	for _, field := range []string{"feed", "path", "host", "kind", "ciphertext", "truncated", "key", "absent", "downgrade", "unknown"} {
		t.Run(field, func(t *testing.T) {
			bad := source
			reader := c
			switch field {
			case "feed":
				bad.FeedID = ids.New()
			case "path":
				bad.URL += "/other"
			case "host":
				bad.URL = "https://203.0.113.8/fleet"
			case "kind":
				bad.AuthKind = feeds.AuthAPIKey
			case "ciphertext":
				bad.SecretCiphertext = bytes.Clone(first)
				bad.SecretCiphertext[0] ^= 1
			case "truncated":
				bad.SecretCiphertext = first[:4]
			case "key":
				reader = credentials(t, keyFile(t, 2, 32))
			case "absent":
				reader = credentials(t, "")
			case "downgrade":
				bad.AuthKind = feeds.AuthNone
			case "unknown":
				bad.AuthKind = "basic"
			}
			req, err := reader.NewRequest(t.Context(), bad)
			if req != nil || err == nil || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), s.URL) {
				t.Fatal("invalid credential did not fail safely")
			}
		})
	}
	for _, bad := range []string{"", " a", "a b", "a\r\nCookie: x", "a\x00b", strings.Repeat("x", 8193)} {
		if _, err := c.Protect(s, bad, nil); err == nil {
			t.Fatal("accepted invalid header")
		}
	}
}

func TestVehicleSourceSecretsAndRotation(t *testing.T) {
	ctx := t.Context()
	pool := dbtest.New(t, feeds.Migrations())
	key := keyFile(t, 1, 32)
	first := credentials(t, key)
	m := feeds.New(pool, config.Config{})
	m.VehicleSecrets = first
	f, err := m.Create(ctx, ids.New(), "bus")
	if err != nil {
		t.Fatal(err)
	}
	const token = "test-token-one"
	in := feeds.VehicleSourceChange{VehicleSourceSettings: settings(), Secret: token}
	in.FeedID = f.ID
	saved, err := m.SaveVehicleSource(ctx, in, "")
	if err != nil || !saved.HasSecret {
		t.Fatalf("save: %v", err)
	}
	var stored []byte
	if err := pool.QueryRow(ctx, "SELECT secret_ciphertext FROM feeds.vehicle_sources WHERE feed_id=$1", f.ID).Scan(&stored); err != nil || !bytes.Equal(stored, saved.SecretCiphertext) || bytes.Contains(stored, []byte(token)) {
		t.Fatal("expected ciphertext only")
	}
	encoded, err := json.Marshal(saved)
	if err != nil || !bytes.Contains(encoded, []byte(`"hasSecret":true`)) || bytes.Contains(encoded, []byte(token)) || bytes.Contains(encoded, []byte(base64.StdEncoding.EncodeToString(stored))) {
		t.Fatal("unsafe JSON result")
	}
	var log bytes.Buffer
	slog.New(slog.NewJSONHandler(&log, nil)).Info("source", "change", in, "saved", saved)
	if msg := log.String() + fmt.Sprint(in, saved) + fmt.Sprintf("%#v %#v", in, saved); strings.Contains(msg, token) || strings.Contains(msg, in.URL) {
		t.Fatal("unsafe log output")
	}
	in.Secret = ""
	in.IntervalSeconds = 60
	saved, err = m.SaveVehicleSource(ctx, in, saved.Revision)
	if err != nil || !bytes.Equal(saved.SecretCiphertext, stored) {
		t.Fatalf("retain: %v", err)
	}
	for _, field := range []string{"url", "kind"} {
		edit := in
		if field == "url" {
			edit.URL += "/new"
		} else {
			edit.AuthKind = feeds.AuthAPIKey
		}
		if _, err := m.SaveVehicleSource(ctx, edit, saved.Revision); !errors.Is(err, feeds.ErrVehicleSecretRequired) {
			t.Fatalf("reused after %s change: %v", field, err)
		}
	}
	restored := credentials(t, key)
	active, err := m.EnabledVehicleSources(ctx)
	if err != nil || len(active) != 1 {
		t.Fatal("missing source on restart")
	}
	req, err := restored.NewRequest(ctx, active[0])
	if err != nil || req.Method != "GET" || req.URL.String() != in.URL || len(req.Header) != 1 || req.Header.Get("Authorization") != "Bearer "+token {
		t.Fatalf("restored bearer: %v", err)
	}
	m.VehicleSecrets = nil
	in.Enabled = false
	saved, err = m.SaveVehicleSource(ctx, in, saved.Revision)
	if err != nil || saved.Enabled || !saved.HasSecret {
		t.Fatalf("emergency disable: %v", err)
	}
	next := credentials(t, keyFile(t, 2, 32))
	m.VehicleSecrets = next
	in.Enabled = true
	if _, err := m.SaveVehicleSource(ctx, in, saved.Revision); !errors.Is(err, feeds.ErrVehicleSecretUnavailable) {
		t.Fatalf("reactivation with wrong key: %v", err)
	}
	in.Secret = "replacement"
	saved, err = m.SaveVehicleSource(ctx, in, saved.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.NewRequest(ctx, *saved); err == nil {
		t.Fatal("old key still usable")
	}
	req, err = next.NewRequest(ctx, *saved)
	if err != nil || req.Header.Get("Authorization") != "Bearer replacement" {
		t.Fatalf("rotated bearer: %v", err)
	}
	in.AuthKind = feeds.AuthAPIKey
	in.URL += "/new"
	in.Secret = "new-api-key"
	saved, err = m.SaveVehicleSource(ctx, in, saved.Revision)
	if err != nil {
		t.Fatal(err)
	}
	req, err = next.NewRequest(ctx, *saved)
	if err != nil || len(req.Header) != 1 || req.Header.Get("X-API-Key") != "new-api-key" {
		t.Fatalf("api key: %v", err)
	}
	in.AuthKind = feeds.AuthNone
	in.Secret = ""
	saved, err = m.SaveVehicleSource(ctx, in, saved.Revision)
	if err != nil || saved.HasSecret || saved.SecretCiphertext != nil {
		t.Fatalf("clear credential: %v", err)
	}
}
