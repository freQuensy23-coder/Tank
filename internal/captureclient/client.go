package captureclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
)

const (
	serviceHost = "tank-capture"
	servicePort = "8791"

	connectTime   = time.Second
	fetchTime     = 48 * time.Second
	repairDefault = 30 * time.Second
	repairGrace   = 2 * time.Second
	streamsTime   = 2 * time.Second

	answerLimit = 256 << 20
	connected   = "CONNECTED"
	stale       = "STALE"
)

type Resolver interface {
	LookupHost(ctx context.Context, host string) ([]string, error)
}

type Deps struct {
	Host      string
	Port      string
	Resolver  Resolver
	Transport http.RoundTripper
}

type Client struct {
	host, port string
	resolver   Resolver
	http       *http.Client

	mu   sync.Mutex
	last string
}

var _ contracts.Capture = (*Client)(nil)

func New(d Deps) (*Client, error) {
	c := &Client{host: d.Host, port: d.Port, resolver: d.Resolver}
	if c.host == "" {
		c.host = serviceHost
	}
	if c.port == "" {
		c.port = servicePort
	}
	if c.resolver == nil {
		c.resolver = net.DefaultResolver
	}
	c.http = httpx.NewClient(httpx.Options{Connect: connectTime, Transport: d.Transport})
	return c, nil
}

func (c *Client) Fetch(ctx context.Context, r captureapi.FetchRequest) (captureapi.FetchResponse, error) {
	r.Method = strings.ToUpper(r.Method)
	if r.Method == "" {
		r.Method = http.MethodGet
	}
	if target, err := url.Parse(r.URL); err != nil || target.Scheme != "https" {
		return captureapi.FetchResponse{}, fetchError(captureapi.Failure{Reason: captureapi.ReasonHostNotAllowed})
	}
	headers := make(map[string]string, len(r.Headers))
	for name, value := range r.Headers {
		if lower := strings.ToLower(name); lower != "if-none-match" && lower != "if-modified-since" {
			headers[name] = value
		}
	}
	r.Headers = headers
	var out captureapi.FetchResponse
	if err := c.call(ctx, fetchTime, http.MethodPost, "/fetch", r, &out); err != nil {
		var failure *failed
		if !errors.As(err, &failure) {
			return captureapi.FetchResponse{}, err
		}
		return captureapi.FetchResponse{}, fetchError(failure.Failure)
	}
	return out, nil
}

func fetchError(f captureapi.Failure) error {
	text := "tank-capture fetch: " + f.Reason
	switch f.Reason {
	case captureapi.ReasonRateLimited:
		return &contracts.RateLimitedError{Text: text, After: time.Duration(f.RetryAfter * float64(time.Second))}
	case captureapi.ReasonBudgetExhausted, captureapi.ReasonNoAnswer:
		return fault.Wrap(fault.ReadTimeout, nil, "%s", text)
	}
	return fault.Wrap(fault.TransportError, nil, "%s", text)
}

func (c *Client) Repair(ctx context.Context, tokenID string, start, end time.Time, budget time.Duration) (map[string]captureapi.Repaired, error) {
	if budget <= 0 {
		budget = repairDefault
	}
	request := captureapi.RepairRequest{
		TokenID: tokenID, Start: start.UTC().Truncate(time.Minute), End: end.UTC(), BudgetMS: budget.Milliseconds(),
	}
	var out captureapi.RepairResponse
	if err := c.call(ctx, budget+repairGrace, http.MethodPost, "/repair", request, &out); err != nil {
		var failure *failed
		if errors.As(err, &failure) {
			return nil, fault.Runtime("%s", failure.Reason)
		}
		return nil, err
	}
	return out.Instruments, nil
}

func (c *Client) Streams(ctx context.Context) (streams []captureapi.StreamState, answered bool) {
	var out captureapi.StreamsResponse
	if err := c.call(ctx, streamsTime, http.MethodGet, "/streams", nil, &out); err != nil {
		return nil, false
	}
	for i := range out.Streams {
		stream := &out.Streams[i]
		if stream.State == connected && out.Now.Sub(stream.UpdatedAt) > captureapi.StreamStaleAfter {
			stream.State = stale
		}
	}
	return out.Streams, true
}

type failed struct {
	captureapi.Failure
	elsewhere bool
}

func (f *failed) Error() string     { return f.Reason }
func (f *failed) ErrorKind() string { return string(fault.TransportError) }

func noAnswer(elsewhere bool) *failed {
	return &failed{Failure: captureapi.Failure{Reason: captureapi.ReasonNoAnswer}, elsewhere: elsewhere}
}

func (c *Client) call(ctx context.Context, most time.Duration, method, path string, in, out any) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	timed, cancel := context.WithTimeout(ctx, most)
	defer cancel()
	failure := noAnswer(true)
	for _, address := range c.addresses(timed) {
		found := c.ask(timed, address, method, path, body, out)
		if found == nil {
			c.remember(address)
			return nil
		}
		if !found.elsewhere {
			c.remember(address)
			failure = found
			break
		}
		c.forget(address)
		if found.Reason != captureapi.ReasonNoAnswer {
			failure = found
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return failure
}

func (c *Client) ask(ctx context.Context, address, method, path string, body []byte, out any) *failed {
	target := url.URL{Scheme: "http", Host: net.JoinHostPort(address, c.port), Path: path}
	request, err := http.NewRequestWithContext(ctx, method, target.String(), bytes.NewReader(body))
	if err != nil {
		return noAnswer(true)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.http.Do(request)
	if err != nil {
		return noAnswer(httpx.NotSent(err) || path == "/streams")
	}
	data, err := httpx.ReadLimited(response, answerLimit)
	switch {
	case errors.Is(err, httpx.ErrTooLarge):
		return &failed{Failure: captureapi.Failure{Reason: captureapi.ReasonTooLarge}}
	case err != nil:
		return noAnswer(path == "/streams")
	case response.StatusCode == http.StatusOK && json.Unmarshal(data, out) == nil:
		return nil
	}
	var refused captureapi.Failure
	if json.Unmarshal(data, &refused) != nil || refused.Reason == "" {
		return noAnswer(response.StatusCode == http.StatusServiceUnavailable)
	}
	return &failed{Failure: refused, elsewhere: refused.Reason == captureapi.ReasonNotLeader}
}

func (c *Client) addresses(ctx context.Context) []string {
	c.mu.Lock()
	last := c.last
	c.mu.Unlock()
	found, err := c.resolver.LookupHost(ctx, c.host)
	if err != nil {
		if last == "" {
			return nil
		}
		return []string{last}
	}
	if i := slices.Index(found, last); i > 0 {
		found = slices.Concat([]string{last}, found[:i], found[i+1:])
	}
	return found
}

func (c *Client) remember(address string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last = address
}

func (c *Client) forget(address string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last == address {
		c.last = ""
	}
}
