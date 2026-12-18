package vehiclepull

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/austeralabs/transitloom/internal/feeds"
)

// FetchError contains only information safe to pass to the panel.
type FetchError struct {
	Code    string
	RetryAt time.Time
}

func (e *FetchError) Error() string { return e.Code }

type Client struct {
	credentials *Credentials
	http        *http.Client
}

func NewClient(credentials *Credentials) *Client {
	return &Client{credentials: credentials, http: &http.Client{
		Transport: &http.Transport{
			DialContext:            feeds.PublicOnlyDialer.DialContext,
			MaxResponseHeaderBytes: 64 << 10,
			IdleConnTimeout:        90 * time.Second,
			DisableCompression:     true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func retryAfter(raw string, now time.Time) time.Time {
	if n, err := strconv.ParseUint(raw, 10, 32); err == nil && n > 0 {
		return now.Add(time.Duration(n) * time.Second)
	}
	if at, err := http.ParseTime(raw); err == nil && at.After(now) {
		return at
	}
	return time.Time{}
}

func httpFailure(resp *http.Response) *FetchError {
	fail := &FetchError{Code: "httpError"}
	switch status := resp.StatusCode; {
	case status >= 300 && status < 400:
		fail.Code = "redirect"
	case status == 401:
		fail.Code = "unauthorized"
	case status == 403:
		fail.Code = "forbidden"
	case status == 429:
		fail.Code = "rateLimited"
	case status >= 500:
		fail.Code = "serverError"
	}
	if resp.StatusCode == 429 || resp.StatusCode == 503 {
		fail.RetryAt = retryAfter(resp.Header.Get("Retry-After"), time.Now())
	}
	return fail
}

func connectionError(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return &FetchError{Code: "timeout"}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return &FetchError{Code: "network"}
}

// Fetch is the only outbound path for both probes and scheduled requests.
func (c *Client) Fetch(ctx context.Context, source feeds.VehicleSource) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := c.credentials.NewRequest(ctx, source)
	if errors.Is(err, feeds.ErrVehicleSecretUnavailable) {
		return nil, &FetchError{Code: "credentialUnavailable"}
	}
	if err != nil || feeds.ResolvesToNonPublic(ctx, source.URL) {
		return nil, &FetchError{Code: "invalidSource"}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, connectionError(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, httpFailure(resp)
	}
	kind, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || kind != "application/json" {
		return nil, &FetchError{Code: "contentType"}
	}

	var reader io.Reader = resp.Body
	switch strings.ToLower(resp.Header.Get("Content-Encoding")) {
	case "", "identity":
		if resp.ContentLength > MaxSnapshotBytes {
			return nil, &FetchError{Code: "tooLarge"}
		}
	case "gzip":
		z, err := gzip.NewReader(reader)
		if err != nil {
			if ctx.Err() != nil {
				return nil, connectionError(ctx, err)
			}
			return nil, &FetchError{Code: "invalidResponse"}
		}
		defer z.Close()
		reader = z
	default:
		return nil, &FetchError{Code: "invalidResponse"}
	}
	body, err := io.ReadAll(io.LimitReader(reader, MaxSnapshotBytes+1))
	if err != nil || ctx.Err() != nil {
		return nil, connectionError(ctx, err)
	}
	if len(body) > MaxSnapshotBytes {
		return nil, &FetchError{Code: "tooLarge"}
	}
	return body, nil
}
