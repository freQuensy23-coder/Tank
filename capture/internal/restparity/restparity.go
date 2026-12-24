package restparity

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/capture"
	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/parity"
	"github.com/freQuensy23-coder/Tank/capture/internal/rest"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/budget"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
)

type Exchange struct {
	Method string            `json:"method"`
	URL    string            `json:"url"`
	Params map[string]string `json:"params"`
	JSON   map[string]any    `json:"json"`
	Status int               `json:"status"`
	Body   string            `json:"body"`
}

type Payload struct {
	RecordedAt  string     `json:"recorded_at"`
	Fixture     string     `json:"fixture"`
	Instruments []any      `json:"instruments"`
	Exchanges   []Exchange `json:"exchanges"`
}

func Load(path string) (*Payload, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = f.Close()
	}()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(gz)
	if err != nil {
		return nil, err
	}
	var p Payload
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&p); err != nil {
		return nil, err
	}
	return &p, nil
}

var timeParams = map[string]bool{"startTime": true, "endTime": true, "start": true, "end": true, "since": true, "after": true, "before": true}

func Match(method, url string, params map[string]string, body map[string]any) string {
	var keys []string
	for k := range params {
		if !timeParams[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	parts := []string{strings.ToUpper(method), url}
	for _, k := range keys {
		parts = append(parts, k+"="+params[k])
	}
	if body != nil {
		parts = append(parts, fmt.Sprint(body["type"]), fmt.Sprint(body["coin"]))
		if req, ok := body["req"].(map[string]any); ok {
			parts = append(parts, fmt.Sprint(req["coin"]))
		}
	}
	return strings.Join(parts, " ")
}

type transport struct {
	mu     sync.Mutex
	byKey  map[string][]Exchange
	served map[string]int
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	params := map[string]string{}
	for k, v := range req.URL.Query() {
		params[k] = v[0]
	}
	var body map[string]any
	if req.Body != nil {
		data, _ := io.ReadAll(req.Body)
		if len(data) > 0 {
			_ = json.Unmarshal(data, &body)
		}
	}
	u := *req.URL
	u.RawQuery = ""
	key := Match(req.Method, u.String(), params, body)
	t.mu.Lock()
	options := t.byKey[key]
	n := t.served[key]
	t.served[key] = n + 1
	t.mu.Unlock()
	if len(options) == 0 {
		return nil, fmt.Errorf("no recorded response for %s", key)
	}
	ex := options[min(n, len(options)-1)]
	return &http.Response{
		StatusCode: ex.Status, Body: io.NopCloser(strings.NewReader(ex.Body)), Header: http.Header{},
		Request: req,
	}, nil
}

type collected struct {
	mu   sync.Mutex
	rows []marketdata.Row
	gaps [][]any
}

func (c *collected) Sink(row marketdata.Row) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rows = append(c.rows, row)
}

func (c *collected) Flush(context.Context) error { return nil }

func (c *collected) Enabled(context.Context, slog.Level) bool { return true }
func (c *collected) WithAttrs([]slog.Attr) slog.Handler       { return c }
func (c *collected) WithGroup(string) slog.Handler            { return c }

func (c *collected) Handle(_ context.Context, record slog.Record) error {
	line := map[string]string{}
	record.Attrs(func(attr slog.Attr) bool {
		line[attr.Key] = attr.Value.String()
		return true
	})
	if line["kind"] == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gaps = append(c.gaps, []any{line["instrument"], line["kind"], cmp.Or(line["reason"], line["class"])})
	return nil
}

func recorded(exchanges []Exchange) *http.Client {
	answers := &transport{byKey: map[string][]Exchange{}, served: map[string]int{}}
	for _, ex := range exchanges {
		key := Match(ex.Method, ex.URL, ex.Params, ex.JSON)
		answers.byKey[key] = append(answers.byKey[key], ex)
	}
	return &http.Client{Transport: answers}
}

func Run(ctx context.Context, p *Payload) (*parity.Output, error) {
	instruments := parity.Instruments(map[string]any{"instruments": p.Instruments, "recorded_at": p.RecordedAt})
	if len(instruments) == 0 {
		return nil, errors.New("fixture without instruments")
	}
	now := pytime.MustParse(p.RecordedAt)
	clk := clock.NewFake(now)
	gate := budget.NewGate(budget.NewMemoryLedger(nil), "parity")
	gate.Interval = func(string) time.Duration { return 0 }
	client := rest.NewClient("TankV0/1.0 (parity)", gate, clk)
	client.HTTP = recorded(p.Exchanges)
	venues := capture.RESTVenues(client)
	found := &collected{}
	byID := map[string]*venue.Instrument{}
	var order []string
	for _, inst := range instruments {
		byID[inst.ID] = inst
		order = append(order, inst.ID)
	}
	service := capture.New(capture.Options{Instruments: byID, Order: order, Log: slog.New(found)}, nil, nil, found, venues, nil, clk)
	out := &parity.Output{Watermarks: map[string]any{}, Trades: []map[string]any{}, Bars: []marketdata.FlowBar{}, Errors: [][]any{}}
	for _, inst := range instruments {
		service.PollOnce(ctx, inst.ID)
		page, _, err := venues.Venue(inst, 0).Trades(ctx, nil, nil, nil)
		if err != nil {
			continue
		}
		fx := normalize.NewFX()
		for _, raw := range page {
			t, err := normalize.NormalizeTrade(inst, raw, now, "REST", fx)
			if err != nil {
				return nil, fmt.Errorf("%s trade: %w", inst.ID, err)
			}
			out.Trades = append(out.Trades, t.Record())
		}
	}
	out.Rows, out.Errors = found.rows, append(out.Errors, found.gaps...)
	return out, nil
}
