package rest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/budget"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/pyjson"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
)

const (
	HLContexts = 10 * time.Second
	HLFunding  = time.Hour
)

const hlContextsKey = "hyperliquid:contexts"

const Attempts = 4

type cached struct {
	at   time.Duration
	body any
}

type Client struct {
	HTTP      *http.Client
	UserAgent string
	Gate      *budget.Gate

	clock clock.Clock

	mu    sync.Mutex
	cache map[string]cached
	locks map[string]chan struct{}
}

func NewClient(userAgent string, gate *budget.Gate, clk clock.Clock) *Client {
	return &Client{
		HTTP: &http.Client{Timeout: 30 * time.Second}, UserAgent: userAgent, Gate: gate, clock: clk,
		cache: map[string]cached{}, locks: map[string]chan struct{}{},
	}
}

func (c *Client) Do(ctx context.Context, method, rawURL string, params map[string]string, body map[string]any, priority int) (any, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	key, ttl, lockKey := "", time.Duration(0), ""
	if host == "api.hyperliquid.xyz" {
		switch body["type"] {
		case "metaAndAssetCtxs":
			key, ttl, lockKey = hlContextsKey, HLContexts, hlContextsKey
		case "fundingHistory":
			period := pytime.ISO(c.clock.Now())[:13]
			key = "hyperliquid:funding:" + pyjson.SHA256(map[string]any{"request": body, "settlement_period": period})
			ttl, lockKey = HLFunding, "hyperliquid:funding:"+pyval.Str(body["coin"])
		}
	}
	c.expire()
	if key == "" {
		return c.once(ctx, method, u, host, params, body, priority)
	}
	lock := c.lock(lockKey)
	select {
	case lock <- struct{}{}:
		defer func() { <-lock }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	c.mu.Lock()
	entry, ok := c.cache[key]
	c.mu.Unlock()
	if ok && c.clock.Mono()-entry.at < ttl {
		return copyValue(entry.body), nil
	}
	value, err := c.once(ctx, method, u, host, params, body, priority)
	if err != nil {
		return nil, err
	}
	observed := pytime.ISO(c.clock.Now())
	rows := value
	if body["type"] == "metaAndAssetCtxs" {
		pair := pyval.List(value)
		if len(pair) < 2 {
			return nil, fmt.Errorf("%s: metaAndAssetCtxs is not [meta, contexts]", host)
		}
		rows = pair[1]
	}
	list, isList := rows.([]any)
	if !isList {
		return nil, fmt.Errorf("%s: %s response is not a list", host, pyval.Str(body["type"]))
	}
	for _, row := range list {
		m, isMap := row.(map[string]any)
		if !isMap {
			return nil, fmt.Errorf("%s: %s row is not an object", host, pyval.Str(body["type"]))
		}
		m["_capture_observed_at"] = observed
	}
	c.mu.Lock()
	c.cache[key] = cached{c.clock.Mono(), value}
	c.mu.Unlock()
	return copyValue(value), nil
}

func (c *Client) lock(key string) chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	l := c.locks[key]
	if l == nil {
		l = make(chan struct{}, 1)
		c.locks[key] = l
	}
	return l
}

func (c *Client) expire() {
	now := c.clock.Mono()
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, entry := range c.cache {
		ttl := HLFunding
		if key == hlContextsKey {
			ttl = HLContexts
		}
		if now-entry.at >= ttl {
			delete(c.cache, key)
		}
	}
}

func (c *Client) once(ctx context.Context, method string, u *url.URL, host string, params map[string]string, body map[string]any, priority int) (any, error) {
	for attempt := 0; attempt < Attempts; attempt++ {
		if err := c.Gate.Admit(ctx, host, u.Path, params, body, priority); err != nil {
			return nil, err
		}
		release, err := c.Gate.Enter(ctx, host, priority)
		if err != nil {
			return nil, err
		}
		status, header, data, err := c.send(ctx, method, u, params, body)
		if err != nil {
			release()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("%s: %s", host, errorName(err))
		}
		retry, err := c.Gate.Observe(ctx, host, status, header)
		release()
		if err != nil {
			return nil, err
		}
		if retry {
			continue
		}
		if status >= 400 {

			return nil, fmt.Errorf("%s: HTTP %d %s", host, status, prefix(string(data), 200))
		}
		value, err := pyval.Decode(data)
		if err != nil {
			return nil, fmt.Errorf("%s: invalid JSON response: %v", host, err)
		}
		return value, nil
	}
	return nil, fmt.Errorf("%s: rate limited after bounded retries", host)
}

func (c *Client) send(ctx context.Context, method string, u *url.URL, params map[string]string, body map[string]any) (int, http.Header, []byte, error) {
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
			return 0, nil, nil, err
		}
		payload = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), payload)
	if err != nil {
		return 0, nil, nil, err
	}
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, nil, err
	}
	return resp.StatusCode, resp.Header, data, nil
}

func errorName(err error) string {
	var op *net.OpError
	dial := errors.As(err, &op) && op.Op == "dial"
	var timeout interface{ Timeout() bool }
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()) {
		if dial {
			return "ConnectTimeout"
		}
		return "ReadTimeout"
	}
	if dial {
		return "ConnectError"
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return "RemoteProtocolError"
	}
	return "ReadError"
}

func prefix(text string, n int) string {
	runes := []rune(text)
	if len(runes) > n {
		runes = runes[:n]
	}
	return string(runes)
}

func copyValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[k] = copyValue(item)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = copyValue(item)
		}
		return out
	}
	return v
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
