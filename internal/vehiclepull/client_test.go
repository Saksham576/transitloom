package vehiclepull

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/austeralabs/transitloom/internal/feeds"
	"github.com/austeralabs/transitloom/internal/platform/ids"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func publicSource() feeds.VehicleSource {
	s := settings()
	s.AuthKind = feeds.AuthNone
	return feeds.VehicleSource{VehicleSourceSettings: s, Revision: ids.New()}
}

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json; charset=utf-8"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestSourceClient(t *testing.T) {
	source := publicSource()
	c := NewClient(&Credentials{})
	var compressed bytes.Buffer
	w := gzip.NewWriter(&compressed)
	w.Write(bytes.Repeat([]byte{' '}, MaxSnapshotBytes+1))
	w.Close()
	for _, tc := range []struct {
		name   string
		status int
		code   string
	}{
		{"success", 200, ""}, {"private", 200, "invalidSource"}, {"redirect", 302, "redirect"},
		{"unauthorized", 401, "unauthorized"}, {"forbidden", 403, "forbidden"}, {"quota", 429, "rateLimited"},
		{"server", 503, "serverError"}, {"other", 404, "httpError"}, {"no content", 204, "httpError"},
		{"mime", 200, "contentType"}, {"compressed", 200, "tooLarge"}, {"large", 200, "tooLarge"},
		{"corrupt", 200, "invalidResponse"}, {"network", 0, "network"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := source
			if tc.name == "private" {
				s.URL = "https://127.0.0.1/vehicles"
			}
			calls := 0
			c.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls > 1 || tc.name == "private" || r.Header.Get("Accept") != "application/json" {
					t.Fatal("unsafe request")
				}
				if tc.name == "network" {
					return nil, errors.New("secret " + r.URL.String())
				}
				res := response(tc.status, `{"vehicles":[]}`)
				switch tc.name {
				case "redirect":
					res.Header.Set("Location", "https://203.0.113.8/elsewhere")
				case "quota":
					res.Header.Set("Retry-After", "600")
				case "mime":
					res.Header.Set("Content-Type", "text/html")
				case "large":
					res.Body = io.NopCloser(strings.NewReader(strings.Repeat("x", MaxSnapshotBytes+1)))
				case "compressed", "corrupt":
					res.Header.Set("Content-Encoding", "gzip")
					if tc.name == "compressed" {
						res.Body = io.NopCloser(bytes.NewReader(compressed.Bytes()))
					}
				}
				return res, nil
			})
			start := time.Now()
			data, err := c.Fetch(t.Context(), s)
			if tc.code == "" {
				if err != nil || string(data) != `{"vehicles":[]}` {
					t.Fatalf("fetch failed: %v", err)
				}
				return
			}
			var fail *FetchError
			if data != nil || !errors.As(err, &fail) || fail.Code != tc.code || err.Error() != tc.code {
				t.Fatalf("want safe %q, got %v", tc.code, err)
			}
			if tc.name == "quota" && fail.RetryAt.Before(start.Add(600*time.Second)) {
				t.Fatal("lost retry time")
			}
		})
	}
}

func TestSourceTimeout(t *testing.T) {
	s := publicSource()
	synctest.Test(t, func(t *testing.T) {
		c := NewClient(&Credentials{})
		c.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		start := time.Now()
		_, err := c.Fetch(t.Context(), s)
		if err == nil || err.Error() != "timeout" || time.Since(start) != 10*time.Second {
			t.Fatalf("duration %s, err %v", time.Since(start), err)
		}
	})
}

func TestRetryAfter(t *testing.T) {
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	for raw, d := range map[string]time.Duration{"60": time.Minute, "Fri, 18 Dec 2026 10:02:00 GMT": 2 * time.Minute, "-5": 0, "bad": 0, "9999999999999999999999": 0, "Thu, 17 Dec 2026 10:00:00 GMT": 0} {
		got := retryAfter(raw, at)
		if d == 0 && !got.IsZero() || d > 0 && !got.Equal(at.Add(d)) {
			t.Errorf("retry %q: %v", raw, got)
		}
	}
}
