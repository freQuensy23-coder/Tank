package rest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/budget"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
)

const FetchLimit = 32 << 20

const maxRedirects = 10

var (
	ErrTooLarge       = errors.New("RESPONSE_TOO_LARGE")
	ErrHostNotAllowed = errors.New("FETCH_HOST_NOT_ALLOWED")
)

func Allowed(u *url.URL) bool { return u.Scheme == "https" && httpx.IsExchangeHost(u.Hostname()) }

func exchangeHops(next *http.Request, passed []*http.Request) error {
	if !Allowed(next.URL) {
		return ErrHostNotAllowed
	}
	if len(passed) >= maxRedirects {
		return errors.New("stopped after 10 redirects")
	}
	return nil
}

type Fetched struct {
	Status      int
	ContentType string
	Location    string
	Body        []byte
}

type manualRedirectsKey struct{}

func WithManualRedirects(ctx context.Context) context.Context {
	return context.WithValue(ctx, manualRedirectsKey{}, true)
}

func ManualRedirects(ctx context.Context) bool {
	manual, _ := ctx.Value(manualRedirectsKey{}).(bool)
	return manual
}

func (c *Client) Fetch(ctx context.Context, method, rawURL string, params, headers map[string]string, body any, priority int) (*Fetched, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if !Allowed(u) {
		return nil, ErrHostNotAllowed
	}
	host := strings.ToLower(u.Hostname())
	var payload map[string]any
	if m, ok := body.(map[string]any); ok {
		payload = m
	}
	var limited *RateLimitedError
	for attempt := 0; attempt < Attempts; attempt++ {
		if err := c.Gate.AdmitBuckets(ctx, host, budget.FetchConstraints(host, u.Path, params, payload), priority); err != nil {
			return nil, limited.or(err)
		}
		release, err := c.Gate.Enter(ctx, host, priority)
		if err != nil {
			return nil, limited.or(err)
		}
		got, err := c.raw(ctx, method, u, params, headers, body)
		if err != nil {
			release()
			if ctx.Err() != nil {
				return nil, limited.or(ctx.Err())
			}
			if errors.Is(err, ErrTooLarge) || errors.Is(err, ErrHostNotAllowed) {
				return nil, err
			}
			return nil, fmt.Errorf("%s: %s", host, errorName(err))
		}
		if got.Status == http.StatusTooManyRequests {
			limited = &RateLimitedError{Host: host, RetryAfter: c.retryAfter(got.header)}
		}
		retry, err := c.Gate.Observe(ctx, host, got.Status, got.header)
		release()
		if err != nil {
			return nil, err
		}
		if retry {
			continue
		}
		return &got.Fetched, nil
	}
	limited.Cause = fmt.Errorf("%s: rate limited after bounded retries", host)
	return nil, limited
}

type RateLimitedError struct {
	Host       string
	RetryAfter time.Duration
	Cause      error
}

func (e *RateLimitedError) Error() string { return e.Cause.Error() }

func (e *RateLimitedError) Unwrap() error { return e.Cause }

func (e *RateLimitedError) or(err error) error {
	if e == nil {
		return err
	}
	e.Cause = err
	return e
}

type rawResponse struct {
	Fetched
	header http.Header
}

func (c *Client) raw(ctx context.Context, method string, u *url.URL, params, headers map[string]string, body any) (*rawResponse, error) {
	target := *u
	if len(params) > 0 {
		query := target.Query()
		for k, v := range params {
			query.Set(k, v)
		}
		target.RawQuery = query.Encode()
	}
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), payload)
	if err != nil {
		return nil, err
	}
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := *c.HTTP
	client.CheckRedirect = exchangeHops
	if ManualRedirects(ctx) {
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	data, err := io.ReadAll(io.LimitReader(resp.Body, FetchLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > FetchLimit {
		return nil, ErrTooLarge
	}
	fetched := Fetched{resp.StatusCode, resp.Header.Get("Content-Type"), resp.Header.Get("Location"), data}
	return &rawResponse{fetched, resp.Header}, nil
}

func (c *Client) retryAfter(header http.Header) time.Duration {
	wait, _ := httpx.RetryAfter(header, c.clock.Now())
	return max(wait, 0)
}
