package feeds

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/austeralabs/transitloom/internal/platform/ids"
)

const (
	AuthNone   = "none"
	AuthBearer = "bearer"
	AuthAPIKey = "apiKey"
)

var (
	ErrInvalidVehicleSource     = errors.New("invalid vehicle source settings")
	ErrVehicleSourceConflict    = errors.New("vehicle source changed, reload it before saving")
	ErrVehicleSecretRequired    = errors.New("a new vehicle source credential is required")
	ErrVehicleSecretUnavailable = errors.New("vehicle source credential unavailable")
)

// VehicleSecrets validates a retained ciphertext or encrypts a replacement.
type VehicleSecrets interface {
	Protect(VehicleSourceSettings, string, []byte) ([]byte, error)
}

type VehicleSourceSettings struct {
	FeedID          string `json:"-"`
	Enabled         bool   `json:"enabled"`
	URL             string `json:"url"`
	AuthKind        string `json:"authKind"`
	IntervalSeconds int    `json:"intervalSeconds"`
}

// VehicleSourceChange carries a write-only replacement. An empty secret retains a compatible credential.
type VehicleSourceChange struct {
	VehicleSourceSettings
	Secret string `json:"-"`
}

type VehicleSource struct {
	VehicleSourceSettings
	SecretCiphertext []byte    `json:"-"`
	HasSecret        bool      `json:"hasSecret"`
	Revision         string    `json:"revision"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

// Log only the feed ID, even when the caller logs the whole change.
func (s VehicleSourceChange) String() string       { return "vehicle source change for " + s.FeedID }
func (s VehicleSource) String() string             { return "vehicle source for " + s.FeedID }
func (s VehicleSourceChange) GoString() string     { return s.String() }
func (s VehicleSource) GoString() string           { return s.String() }
func (s VehicleSourceChange) LogValue() slog.Value { return slog.StringValue(s.String()) }
func (s VehicleSource) LogValue() slog.Value       { return slog.StringValue(s.String()) }

// IsAcceptableVehicleSourceURL checks the address text. Connections must still use PublicOnlyDialer.
func IsAcceptableVehicleSourceURL(raw string) bool {
	if !IsAcceptableRealtimeURL(raw) || strings.ContainsAny(raw, "?#") {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && !strings.HasSuffix(u.Host, ":") && (u.Port() == "" || u.Port() == "443")
}

const sourceColumns = `feed_id, enabled, url, auth_kind, secret_ciphertext, interval_seconds, revision, updated_at`

func scanVehicleSource(row pgx.Row) (*VehicleSource, error) {
	var s VehicleSource
	err := row.Scan(&s.FeedID, &s.Enabled, &s.URL, &s.AuthKind, &s.SecretCiphertext, &s.IntervalSeconds, &s.Revision, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	s.HasSecret = len(s.SecretCiphertext) > 0
	return &s, nil
}

func (m *Module) VehicleSource(ctx context.Context, feedID string) (*VehicleSource, error) {
	if !ids.Valid(feedID) {
		return nil, ErrNotFound
	}
	return scanVehicleSource(m.pool.QueryRow(ctx, `SELECT `+sourceColumns+` FROM feeds.vehicle_sources WHERE feed_id=$1`, feedID))
}

func (m *Module) EnabledVehicleSources(ctx context.Context) ([]VehicleSource, error) {
	rows, err := m.pool.Query(ctx, `SELECT `+sourceColumns+` FROM feeds.vehicle_sources WHERE enabled ORDER BY feed_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sources []VehicleSource
	for rows.Next() {
		s, err := scanVehicleSource(rows)
		if err != nil {
			return nil, err
		}
		sources = append(sources, *s)
	}
	return sources, rows.Err()
}

// PrepareVehicleSource validates and encrypts a draft for a probe or save without writing it.
func (m *Module) PrepareVehicleSource(ctx context.Context, change VehicleSourceChange, expectedRevision string) (*VehicleSource, error) {
	s := change.VehicleSourceSettings
	if !ids.Valid(s.FeedID) || !IsAcceptableVehicleSourceURL(s.URL) ||
		(s.IntervalSeconds != 15 && s.IntervalSeconds != 30 && s.IntervalSeconds != 60) ||
		(s.AuthKind != AuthNone && s.AuthKind != AuthBearer && s.AuthKind != AuthAPIKey) {
		return nil, ErrInvalidVehicleSource
	}
	s.FeedID = ids.Normal(s.FeedID)
	if s.Enabled && ResolvesToNonPublic(ctx, s.URL) {
		return nil, ErrInvalidVehicleSource
	}
	var retained []byte
	if expectedRevision != "" {
		current, err := m.VehicleSource(ctx, s.FeedID)
		if errors.Is(err, ErrNotFound) || (err == nil && current.Revision != ids.Normal(expectedRevision)) {
			return nil, ErrVehicleSourceConflict
		}
		if err != nil {
			return nil, err
		}
		if current.URL == s.URL && current.AuthKind == s.AuthKind {
			retained = current.SecretCiphertext
		}
	}
	var ciphertext []byte
	if s.AuthKind != AuthNone {
		if change.Secret == "" && len(retained) == 0 {
			return nil, ErrVehicleSecretRequired
		}
		// Operators must be able to disable a source even when the key file is lost.
		if !s.Enabled && change.Secret == "" {
			ciphertext = retained
		} else {
			if m.VehicleSecrets == nil {
				return nil, ErrVehicleSecretUnavailable
			}
			var err error
			ciphertext, err = m.VehicleSecrets.Protect(s, change.Secret, retained)
			if err != nil {
				return nil, err
			}
		}
	}
	return &VehicleSource{VehicleSourceSettings: s, SecretCiphertext: ciphertext, HasSecret: len(ciphertext) > 0}, nil
}

// An empty revision only creates. A stale update cannot recreate a deleted source.
func (m *Module) SaveVehicleSource(ctx context.Context, change VehicleSourceChange, expectedRevision string) (*VehicleSource, error) {
	s, err := m.PrepareVehicleSource(ctx, change, expectedRevision)
	if err != nil {
		return nil, err
	}
	args := []any{s.FeedID, s.Enabled, s.URL, s.AuthKind, s.SecretCiphertext, s.IntervalSeconds, ids.New()}
	query := `INSERT INTO feeds.vehicle_sources
		(feed_id, enabled, url, auth_kind, secret_ciphertext, interval_seconds, revision)
		VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (feed_id) DO NOTHING`
	if expectedRevision != "" {
		query = `UPDATE feeds.vehicle_sources SET enabled=$2, url=$3, auth_kind=$4,
			secret_ciphertext=$5, interval_seconds=$6, revision=$7, updated_at=now()
			WHERE feed_id=$1 AND revision=$8`
		args = append(args, expectedRevision)
	}
	saved, err := scanVehicleSource(m.pool.QueryRow(ctx, query+` RETURNING `+sourceColumns, args...))
	if errors.Is(err, ErrNotFound) {
		return nil, ErrVehicleSourceConflict
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23503" {
		return nil, ErrNotFound
	}
	return saved, err
}

func (m *Module) DeleteVehicleSource(ctx context.Context, feedID, expectedRevision string) error {
	if !ids.Valid(feedID) {
		return ErrNotFound
	}
	if !ids.Valid(expectedRevision) {
		return ErrVehicleSourceConflict
	}
	err := m.exec(ctx, `DELETE FROM feeds.vehicle_sources WHERE feed_id=$1 AND revision=$2`, feedID, expectedRevision)
	if errors.Is(err, ErrNotFound) {
		return ErrVehicleSourceConflict
	}
	return err
}
