package vehiclepull

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"io"
	"net/http"
	"os"

	"github.com/austeralabs/transitloom/internal/feeds"
	"github.com/austeralabs/transitloom/internal/platform/ids"
)

// Credentials holds the installation key. Its zero value supports public sources.
type Credentials struct {
	aead cipher.AEAD
}

func LoadCredentials(path string) (*Credentials, error) {
	c := &Credentials{}
	if path == "" {
		return c, nil
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() || info.Size() != 32 {
		return c, feeds.ErrVehicleSecretUnavailable
	}
	f, err := os.Open(path)
	if err != nil {
		return c, feeds.ErrVehicleSecretUnavailable
	}
	defer f.Close()
	key, err := io.ReadAll(io.LimitReader(f, 33))
	defer clear(key)
	if err != nil || len(key) != 32 {
		return c, feeds.ErrVehicleSecretUnavailable
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return c, feeds.ErrVehicleSecretUnavailable
	}
	c.aead, err = cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return c, feeds.ErrVehicleSecretUnavailable
	}
	return c, nil
}

// The URL cannot contain a NUL byte. Keep the exact path in the authenticated data.
func binding(s feeds.VehicleSourceSettings) []byte {
	return []byte("vehicle-source-v1\x00" + ids.Normal(s.FeedID) + "\x00" + s.URL + "\x00" + s.AuthKind)
}

func validCredential(secret []byte) bool {
	if len(secret) == 0 || len(secret) > 8192 {
		return false
	}
	for _, b := range secret {
		if b < 0x21 || b > 0x7e {
			return false
		}
	}
	return true
}

// Protect encrypts a replacement or authenticates an existing credential before reuse.
func (c *Credentials) Protect(s feeds.VehicleSourceSettings, secret string, retained []byte) ([]byte, error) {
	if !ids.Valid(s.FeedID) || !feeds.IsAcceptableVehicleSourceURL(s.URL) || (s.AuthKind != feeds.AuthBearer && s.AuthKind != feeds.AuthAPIKey) {
		return nil, feeds.ErrInvalidVehicleSource
	}
	if c == nil || c.aead == nil {
		return nil, feeds.ErrVehicleSecretUnavailable
	}
	if secret == "" {
		if len(retained) == 0 {
			return nil, feeds.ErrVehicleSecretRequired
		}
		plain, err := c.open(s, retained)
		clear(plain)
		if err != nil {
			return nil, err
		}
		return retained, nil
	}
	plain := []byte(secret)
	defer clear(plain)
	if !validCredential(plain) {
		return nil, feeds.ErrInvalidVehicleSource
	}
	return c.aead.Seal(nil, nil, plain, binding(s)), nil
}

func (c *Credentials) open(s feeds.VehicleSourceSettings, ciphertext []byte) ([]byte, error) {
	if c == nil || c.aead == nil {
		return nil, feeds.ErrVehicleSecretUnavailable
	}
	plain, err := c.aead.Open(nil, nil, ciphertext, binding(s))
	if err != nil || !validCredential(plain) {
		clear(plain)
		return nil, feeds.ErrVehicleSecretUnavailable
	}
	return plain, nil
}

// NewRequest builds the GET for this exact source. The caller must use a public-only transport without redirects.
func (c *Credentials) NewRequest(ctx context.Context, source feeds.VehicleSource) (*http.Request, error) {
	if !ids.Valid(source.FeedID) || !feeds.IsAcceptableVehicleSourceURL(source.URL) {
		return nil, feeds.ErrInvalidVehicleSource
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source.URL, nil)
	if err != nil {
		return nil, feeds.ErrInvalidVehicleSource
	}
	switch source.AuthKind {
	case feeds.AuthNone:
		if len(source.SecretCiphertext) != 0 {
			return nil, feeds.ErrInvalidVehicleSource
		}
	case feeds.AuthBearer, feeds.AuthAPIKey:
		secret, err := c.open(source.VehicleSourceSettings, source.SecretCiphertext)
		if err != nil {
			return nil, err
		}
		defer clear(secret)
		if source.AuthKind == feeds.AuthBearer {
			req.Header.Set("Authorization", "Bearer "+string(secret))
		} else {
			req.Header.Set("X-API-Key", string(secret))
		}
	default:
		return nil, feeds.ErrInvalidVehicleSource
	}
	return req, nil
}
