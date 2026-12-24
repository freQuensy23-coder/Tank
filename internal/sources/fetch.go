package sources

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	requestTimeout = 20 * time.Second
	mostRedirects  = 20
	fetchAttempts  = 4
	firstDelay     = 2 * time.Second
	longestSleep   = time.Minute
	longestPause   = 24 * time.Hour
	hexDigits      = "0123456789abcdefABCDEF"
)

type document struct {
	payload                           []byte
	sha, url, etag, modified, content string
	status                            int
	at                                time.Time
	unchanged                         bool
}

type pausedError struct {
	cause error
	after time.Duration
}

func (e *pausedError) Error() string             { return e.cause.Error() }
func (e *pausedError) Unwrap() error             { return e.cause }
func (e *pausedError) RetryAfter() time.Duration { return e.after }

func decimal(n int) string { return strconv.Itoa(n) }

func (s *Service) fetch(
	ctx context.Context, r request, sourceID string, started func(ctx context.Context) error,
) (*document, error) {
	delay := firstDelay
	for attempt := 1; ; attempt++ {
		if err := s.limits.acquire(ctx, r); err != nil {
			return nil, err
		}
		if started != nil {
			if err := started(ctx); err != nil {
				return nil, err
			}
		}
		found, err := s.send(ctx, r, sourceID)
		if err == nil {
			return found, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var status *httpx.StatusError
		if !httpx.IsHTTPError(err) || errors.As(err, &status) && status.Status == http.StatusNotFound {
			return nil, err
		}
		pause := s.askedPause(err)
		if attempt == fetchAttempts || pause > longestSleep {
			if pause > 0 {
				return nil, &pausedError{cause: err, after: min(pause, longestPause)}
			}
			return nil, err
		}
		if err := s.Clock.Sleep(ctx, max(delay, pause)); err != nil {
			return nil, err
		}
		delay *= 2
	}
}

func (s *Service) askedPause(err error) time.Duration {
	var status *httpx.StatusError
	if errors.As(err, &status) {
		pause, _ := httpx.RetryAfter(status.Header, s.Clock.Now())
		return pause
	}
	var retryable fault.Retryable
	if errors.As(err, &retryable) {
		return retryable.RetryAfter()
	}
	return 0
}

func (s *Service) send(ctx context.Context, r request, sourceID string) (*document, error) {
	resp, payload, err := s.exchange(ctx, r, sourceID)
	if err != nil {
		return nil, err
	}
	found := &document{
		payload: payload, sha: record.SHA256Bytes(payload), url: r.url, status: resp.StatusCode,
		etag: resp.Header.Get("ETag"), modified: resp.Header.Get("Last-Modified"),
		content: resp.Header.Get("Content-Type"), at: s.Clock.Now(),
	}
	if resp.Request != nil && resp.Request.URL != nil {
		found.url = resp.Request.URL.String()
	}
	switch {
	case resp.StatusCode == http.StatusNotModified:
		found.unchanged = true
	case resp.StatusCode/100 != http.StatusOK/100:
		return found, httpx.NewStatusError(resp, payload)
	}
	return found, nil
}

func (s *Service) exchange(ctx context.Context, r request, sourceID string) (*http.Response, []byte, error) {
	if httpx.IsExchangeHost(hostOf(r.url)) {
		return s.captured(ctx, r, sourceID)
	}
	body, err := r.json()
	if err != nil {
		return nil, nil, err
	}
	return s.direct(ctx, r, body)
}

func (s *Service) direct(ctx context.Context, r request, body []byte) (*http.Response, []byte, error) {
	kind := ""
	switch {
	case body != nil:
		kind = "application/json"
	case r.posts() && r.form != "":
		body, kind = []byte(r.form), "application/x-www-form-urlencoded"
	}
	req, err := http.NewRequestWithContext(ctx, r.method, wireAddress(r.url), bytes.NewReader(body))
	if err != nil {
		return nil, nil, fault.Wrap(fault.UnsupportedProtocol, nil, "Invalid URL")
	}
	if kind != "" {
		req.Header.Set("Content-Type", kind)
	}
	for name, value := range r.headers {
		req.Header.Set(name, value)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, nil, httpx.Classify(err)
	}
	payload, err := httpx.ReadLimited(resp, math.MaxInt64)
	if err != nil {
		return nil, nil, httpx.Classify(err)
	}
	return resp, payload, nil
}

func (s *Service) captured(ctx context.Context, r request, sourceID string) (*http.Response, []byte, error) {
	body, err := r.json()
	if err != nil {
		return nil, nil, err
	}
	answer, err := s.Capture.Fetch(ctx, captureapi.FetchRequest{
		Method: r.method, URL: r.url, SourceID: sourceID, Headers: r.headers, Body: body,
	})
	if err != nil {
		return nil, nil, err
	}
	payload := answer.BodyB64
	if payload == nil {
		payload = []byte(answer.Body)
	}
	req, err := http.NewRequestWithContext(ctx, r.method, wireAddress(r.url), nil)
	if err != nil {
		return nil, nil, fault.Wrap(fault.UnsupportedProtocol, nil, "Invalid URL")
	}
	resp := &http.Response{StatusCode: answer.StatusCode, Header: http.Header{}, Request: req}
	if answer.ContentType != "" {
		resp.Header.Set("Content-Type", answer.ContentType)
	}
	if answer.Location != nil {
		resp.Header.Set("Location", *answer.Location)
	}
	return resp, payload, nil
}

func wireAddress(raw string) string {
	start := strings.Index(raw, "://")
	if start < 0 {
		return raw
	}
	start += len("://")
	if end := strings.IndexAny(raw[start:], "/?#"); end >= 0 {
		start += end
	} else {
		return raw
	}
	var out strings.Builder
	out.WriteString(raw[:start])
	for i := start; i < len(raw); i++ {
		c := raw[i]
		stray := c == '%' && (i+2 >= len(raw) || !strings.Contains(hexDigits, raw[i+1:i+2]) || !strings.Contains(hexDigits, raw[i+2:i+3]))
		if c <= ' ' || c >= 0x7f || strings.IndexByte("\"<>", c) >= 0 || stray {
			fmt.Fprintf(&out, "%%%02X", c)
		} else {
			out.WriteByte(c)
		}
	}
	return out.String()
}
