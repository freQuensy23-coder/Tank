package supply

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/ratebudget"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	requestTime      = 30 * time.Second
	attempts         = 4
	etherscanSpacing = 350 * time.Millisecond
	otherSpacing     = 80 * time.Millisecond
	longestPause     = 60.0
	shownText        = 200
	exchangeOwner    = "exchange REST belongs to tank-capture (capture/README.md)"
)

type web struct {
	clock   clock.Clock
	budgets *ratebudget.Budgets
	http    *http.Client
	next    map[string]time.Duration
}

func newWeb(c clock.Clock, budgets *ratebudget.Budgets, userAgent string, transport http.RoundTripper) *web {
	return &web{clock: c, budgets: budgets, next: map[string]time.Duration{}, http: httpx.NewClient(httpx.Options{
		Connect: requestTime, ResponseHeader: requestTime, Read: requestTime, UserAgent: userAgent, Transport: transport,
		HTTP1Only: true, UseProxyEnv: true,
	})}
}

func (w *web) get(ctx context.Context, address string, params url.Values, admitRetry func(context.Context) error) (any, error) {
	target, err := url.Parse(address)
	if err != nil {
		return nil, fault.Wrap(fault.RuntimeError, httpx.StripURL(err), "invalid address of a supply source")
	}
	host := target.Hostname()
	if httpx.IsExchangeHost(host) {
		return nil, fault.Runtime(exchangeOwner)
	}
	if params != nil {
		target.RawQuery = params.Encode()
	}
	for attempt := range attempts {
		if attempt > 0 && admitRetry != nil {
			if err := admitRetry(ctx); err != nil {
				return nil, err
			}
		}
		if err := w.pace(ctx, host); err != nil {
			return nil, err
		}
		status, header, body, err := w.send(ctx, target.String())
		if stopped := ctx.Err(); stopped != nil {
			return nil, stopped
		}
		if err != nil {
			return nil, fault.Runtime("%s: %s", host, fault.KindOf(httpx.Classify(err)))
		}
		if status == http.StatusTeapot || status == http.StatusTooManyRequests {
			if err := w.pause(host, status, header); err != nil {
				return nil, err
			}
			continue
		}
		if status >= http.StatusBadRequest {
			text := []rune(strings.ToValidUTF8(string(body), "\ufffd"))
			return nil, fault.Runtime("%s: HTTP %d %s", host, status, string(text[:min(len(text), shownText)]))
		}
		return decode(body)
	}
	return nil, fault.Runtime("%s: rate limited after bounded retries", host)
}

func (w *web) send(ctx context.Context, address string) (int, http.Header, []byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	response, err := w.http.Do(request)
	if err != nil {
		return 0, nil, nil, err
	}
	body, err := httpx.ReadLimited(response, math.MaxInt64)
	return response.StatusCode, response.Header, body, err
}

func (w *web) pace(ctx context.Context, host string) error {
	if err := w.clock.Sleep(ctx, w.next[host]-w.clock.Mono()); err != nil {
		return err
	}
	w.next[host] = w.clock.Mono() + spacing(host)
	return nil
}

func spacing(host string) time.Duration {
	if host == etherscanHost {
		return etherscanSpacing
	}
	return otherSpacing
}

func (w *web) pause(host string, status int, header http.Header) error {
	asked := longestPause
	if value, err := strconv.ParseFloat(strings.TrimSpace(header.Get("Retry-After")), 64); err == nil && !math.IsNaN(value) {
		asked = value
	}
	bounded := seconds(min(max(asked, 1), longestPause))
	w.next[host] = max(w.next[host], w.clock.Mono()+bounded+spacing(host))
	closed := bounded
	if status == http.StatusTeapot {
		closed = seconds(min(max(asked, 1), dayWindow*365))
	}
	w.budgets.Block(host, w.clock.Now().Add(closed), fmt.Sprintf("HTTP %d", status))
	if status == http.StatusTeapot {
		return fault.Runtime("%s: HTTP 418 banned for %.0fs", host, asked)
	}
	return nil
}

func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

func decode(body []byte) (any, error) {
	if !json.Valid(body) {
		return record.Decode(body)
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return exact(value)
}

func exact(value any) (any, error) {
	var err error
	switch x := value.(type) {
	case json.Number:
		if strings.ContainsAny(string(x), ".eE") {
			return num.FromAny(string(x))
		}
	case []any:
		for i := range x {
			if x[i], err = exact(x[i]); err != nil {
				return nil, err
			}
		}
	case map[string]any:
		for key := range x {
			if x[key], err = exact(x[key]); err != nil {
				return nil, err
			}
		}
	}
	return value, nil
}
