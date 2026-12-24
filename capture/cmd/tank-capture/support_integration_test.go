//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/capture/internal/capture"
	"github.com/freQuensy23-coder/Tank/capture/internal/config"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/captureclient"
	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	token      = "test:TEST"
	instrument = "coinbase:spot:TEST-USD"
	symbol     = "TEST-USD"
	printEvery = 20
	pageLimit  = 1000
)

type exchange struct {
	t      *testing.T
	web    *http.ServeMux
	feed   string
	mu     sync.Mutex
	paths  []string
	onPage func(ctx context.Context)
}

func newExchange(t *testing.T) *exchange {
	e := &exchange{t: t, web: http.NewServeMux()}
	e.web.HandleFunc("/products/"+symbol+"/trades", e.trades)
	e.web.HandleFunc("/products/"+symbol+"/candles", e.candles)
	e.web.HandleFunc("/anything", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("hello")) })
	e.feed = "ws" + strings.TrimPrefix(testkit.Server(t, http.HandlerFunc(e.socket)).URL, "http")
	return e
}

func (e *exchange) trades(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	hook := e.onPage
	e.mu.Unlock()
	if hook != nil {
		hook(r.Context())
	}
	next := clock.System{}.Now().Unix()/printEvery + 1
	if after := r.URL.Query().Get("after"); after != "" {
		next, _ = strconv.ParseInt(after, 10, 64)
	}
	page := []map[string]any{}
	for id := next - 1; id > next-1-pageLimit; id-- {
		page = append(page, map[string]any{
			"trade_id": id, "time": pytime.ISO(time.Unix(id*printEvery, 0).UTC()), "price": "10.5", "size": "2", "side": "sell",
		})
	}
	_ = json.NewEncoder(w).Encode(page)
}

func (e *exchange) candles(w http.ResponseWriter, r *http.Request) {
	start, _ := pytime.Parse(r.URL.Query().Get("start"))
	end, _ := pytime.Parse(r.URL.Query().Get("end"))
	page := [][]any{}
	for at := start.Truncate(time.Minute); !at.After(end) && len(page) < 300; at = at.Add(time.Minute) {
		page = append([][]any{{at.Unix(), 10.5, 10.5, 10.5, 10.5, 6}}, page...)
	}
	_ = json.NewEncoder(w).Encode(page)
}

func (e *exchange) socket(w http.ResponseWriter, r *http.Request) {
	conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
	}
}

func (e *exchange) slowPages(hook func(ctx context.Context)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.onPage = hook
}

type world struct {
	t        *testing.T
	database string
	store    *store.Store
	market   *clickhouse.Client
	exchange *exchange
	port     string
	hosts    []string
	opened   int
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, database: testkit.PostgresURL(t), market: testkit.ClickHouse(t), exchange: newExchange(t), port: "0"}
	opened, err := store.Open(testkit.Context(t), store.Config{URL: w.database})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(opened.Close)
	w.store = opened
	return w
}

func (w *world) LookupHost(context.Context, string) ([]string, error) { return w.hosts, nil }

func (w *world) client() *captureclient.Client {
	client, err := captureclient.New(captureclient.Deps{Port: w.port, Resolver: w})
	if err != nil {
		w.t.Fatal(err)
	}
	return client
}

type lockedBuffer struct {
	mu   sync.Mutex
	data bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data.String()
}

type instance struct {
	host   string
	log    *lockedBuffer
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

func (w *world) start() *instance {
	w.t.Helper()
	w.opened++
	host := net.IPv4(127, 0, 0, byte(w.opened)).String()
	listener, err := net.Listen("tcp", net.JoinHostPort(host, w.port))
	if err != nil {
		w.t.Fatal(err)
	}
	_, w.port, _ = net.SplitHostPort(listener.Addr().String())
	w.hosts = append(w.hosts, host)
	inst := &venue.Instrument{ID: instrument, TokenID: token, Venue: "coinbase", MarketType: "SPOT", Symbol: symbol, QuoteAsset: "USD", ContractMultiplier: "1", Active: true}
	ctx, cancel := context.WithCancel(testkit.Context(w.t))
	i := &instance{host: host, log: &lockedBuffer{}, cancel: cancel, done: make(chan struct{})}
	reach := dial("test")
	p := process{
		config: &config.Config{
			Settings:    config.Settings{DatabaseURL: w.database, UserAgent: "test", ConfigVersion: "c", CodeVersion: "v"},
			Instruments: map[string]*venue.Instrument{inst.ID: inst}, Order: []string{inst.ID},
		},
		market: w.market, listener: listener, profile: "127.0.0.1:0", transport: testkit.Transport(w.t, w.exchange.web),
		dial:  func(ctx context.Context, _ string) (capture.Conn, error) { return reach(ctx, w.exchange.feed) },
		clock: clock.System{}, log: slog.New(slog.NewJSONHandler(i.log, nil)),
		abort: func() { w.t.Error("the shutdown took too long") },
	}
	go func() {
		defer close(i.done)
		i.err = p.serve(ctx)
	}()
	w.t.Cleanup(func() {
		i.cancel()
		<-i.done
		if w.t.Failed() {
			w.t.Logf("%s:\n%s", host, i.log)
		}
	})
	return i
}

func (i *instance) stop() error {
	i.cancel()
	<-i.done
	return i.err
}

func (w *world) get(host, path string) int {
	response, err := http.Get("http://" + net.JoinHostPort(host, w.port) + path)
	if err != nil {
		return 0
	}
	_ = response.Body.Close()
	return response.StatusCode
}

func (w *world) eventually(within time.Duration, ok func() bool) {
	w.t.Helper()
	testkit.Eventually(w.t, within, ok)
}

func (w *world) leads(i *instance) {
	w.t.Helper()
	w.eventually(20*time.Second, func() bool { return w.get(i.host, "/healthz") == http.StatusOK })
}

func (w *world) execute(sql string, args pgx.NamedArgs) {
	w.t.Helper()
	if _, err := w.store.Exec(testkit.Context(w.t), sql, args); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) order(event string, anchor time.Time, status string) {
	w.t.Helper()
	at := pgx.NamedArgs{"event": event, "anchor": anchor, "status": status, "token": token}
	w.execute(`INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, known_at, last_news_at, class)
VALUES (@event, 'x', 'OPEN', 'x', false, 'HIGH', @anchor::timestamptz, @anchor::timestamptz, 'LOW')`, at)
	w.execute(`INSERT INTO tank.capture_targets (event_id, token_id, priority, active_from, expires_at, anchor, backfill_status)
VALUES (@event, @token, 1, @anchor::timestamptz, NULL, @anchor::timestamptz, @status)`, at)
}

type result struct{ Status, Reason string }

func (w *world) result(event string) result {
	w.t.Helper()
	found, _, err := store.One[struct {
		Status string `db:"backfill_status"`
		Reason string `db:"reason"`
	}](testkit.Context(w.t), w.store, "SELECT backfill_status, coalesce(backfill_reason, '') AS reason FROM tank.capture_targets WHERE event_id = @event", pgx.NamedArgs{"event": event})
	if err != nil {
		w.t.Fatal(err)
	}
	return result(found)
}

func (w *world) completeBars(start, end time.Time) int {
	w.t.Helper()
	found, err := w.market.Rows(testkit.Context(w.t), `SELECT toString(count()) AS n FROM mkt.flow_bars_1m FINAL
WHERE instrument_id = {i:String} AND complete AND minute_start >= fromUnixTimestamp({a:Int64}) AND minute_start < fromUnixTimestamp({b:Int64})`,
		clickhouse.Params{"i": instrument, "a": strconv.FormatInt(start.Unix(), 10), "b": strconv.FormatInt(end.Unix(), 10)})
	if err != nil {
		w.t.Fatal(err)
	}
	n, err := strconv.Atoi(record.Str(found[0], "n"))
	if err != nil {
		w.t.Fatal(err)
	}
	return n
}
