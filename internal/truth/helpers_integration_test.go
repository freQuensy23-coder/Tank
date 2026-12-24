//go:build integration

package truth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/market"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	uni         = "uniswap:UNI"
	btc         = "bitcoin:BTC"
	uniBinance  = "binance:spot:UNIUSDT"
	uniCoinbase = "coinbase:spot:UNI-USD"
	uniPerp     = "binance:perp_linear:UNIUSDT"
	btcBinance  = "binance:spot:BTCUSDT"
	eventID     = "EVT-1"
)

var (
	seriesTable = regexp.MustCompile(`mkt_test_\w+\.(\w+)`)
	venues      = []string{uniBinance, uniCoinbase}
)

type probe struct {
	mu     sync.Mutex
	proxy  http.Handler
	asked  []string
	before func(query string) error
}

func (p *probe) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	query := string(body)
	p.mu.Lock()
	for _, found := range seriesTable.FindAllStringSubmatch(query, -1) {
		p.asked = append(p.asked, found[1])
	}
	if !strings.HasPrefix(strings.TrimSpace(query), "WITH") && !strings.HasPrefix(strings.TrimSpace(query), "SELECT") {
		p.asked = append(p.asked, "NOT A READ")
	}
	hook := p.before
	p.mu.Unlock()
	if hook != nil {
		if err := hook(query); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, err.Error())
			return
		}
	}
	r.Body, r.ContentLength = io.NopCloser(strings.NewReader(query)), int64(len(query))
	p.proxy.ServeHTTP(w, r)
}

func (p *probe) tables() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	found := slices.Clone(p.asked)
	p.asked = nil
	slices.Sort(found)
	return slices.Compact(found)
}

func (p *probe) hook(before func(string) error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.before = before
}

func probed(t *testing.T, direct *clickhouse.Client) (*clickhouse.Client, *probe) {
	t.Helper()
	target, err := url.Parse(os.Getenv("CLICKHOUSE_TEST_URL"))
	if err != nil {
		t.Fatal("the ClickHouse test address is not valid")
	}
	user := target.User.Username()
	password, _ := target.User.Password()
	target.User = nil
	forward := httputil.NewSingleHostReverseProxy(target)
	forward.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) { w.WriteHeader(http.StatusBadGateway) }
	p := &probe{proxy: forward}
	client, err := clickhouse.New(testkit.Server(t, p).URL, &user, &password, direct.Database())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client, p
}

type quietCapture struct {
	mu       sync.Mutex
	repaired [][2]time.Time
	during   func()
}

func (c *quietCapture) Streams(context.Context) ([]captureapi.StreamState, bool) { return nil, true }

func (c *quietCapture) Fetch(context.Context, captureapi.FetchRequest) (captureapi.FetchResponse, error) {
	return captureapi.FetchResponse{}, errors.New("nothing is fetched here")
}

func (c *quietCapture) Repair(_ context.Context, _ string, start, end time.Time, _ time.Duration) (map[string]captureapi.Repaired, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.repaired = append(c.repaired, [2]time.Time{start, end})
	if c.during != nil {
		c.during()
	}
	return nil, nil
}

type world struct {
	*Service
	t       *testing.T
	store   *store.Store
	series  *clickhouse.Client
	probe   *probe
	capture *quietCapture
	clock   *clock.Fake
	log     strings.Builder
}

func listed(id, token, venue, kind string) record.Record {
	return record.Record{
		"instrument_id": id, "token_id": token, "venue": venue, "market_type": kind, "quote_asset": "USD",
		"contract_multiplier": "1", "metadata_status": "LIVE_VERIFIED", "active": true,
	}
}

func files(t *testing.T, thresholds record.Record) map[string][]byte {
	t.Helper()
	read := func(name string) []byte {
		text, err := os.ReadFile(filepath.Join(testkit.RepoRoot(t), "config", name))
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	registry, err := json.Marshal(record.Record{
		"tokens": []any{
			record.Record{"token_id": btc, "symbol": "BTC", "sector": "BENCHMARK"},
			record.Record{"token_id": uni, "symbol": "UNI", "sector": "DEX_EXECUTION"},
		},
		"instruments": []any{
			listed(btcBinance, btc, "binance", "SPOT"), listed(uniBinance, uni, "binance", "SPOT"),
			listed(uniCoinbase, uni, "coinbase", "SPOT"), listed(uniPerp, uni, "binance", "PERP_LINEAR"),
		},
		"sector_baskets": []any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := read("thresholds.yaml")
	if thresholds != nil {
		if text, err = json.Marshal(thresholds); err != nil {
			t.Fatal(err)
		}
	}
	return map[string][]byte{"registry.yaml": registry, "semantics.yaml": read("semantics.yaml"), "thresholds.yaml": text}
}

func newWorld(t *testing.T, settings config.Settings, thresholds record.Record) *world {
	t.Helper()
	gen, err := config.NewTestGeneration(settings, files(t, thresholds), "config", "build-7")
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, store: testkit.Postgres(t), series: testkit.ClickHouse(t), capture: &quietCapture{}, clock: testkit.Clock()}
	series, p := probed(t, w.series)
	w.probe = p
	log := slog.New(slog.NewTextHandler(&w.log, nil))
	inputs, err := market.New(market.Deps{Store: w.store, ClickHouse: series, Gen: gen, Clock: w.clock, Log: log, Capture: w.capture})
	if err != nil {
		t.Fatal(err)
	}
	w.Service, err = New(Deps{Store: w.store, ClickHouse: series, Gen: gen, Clock: w.clock, IDs: clock.NewSeqIDs(), Log: log, Market: inputs})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	return w
}

func (w *world) inTx(run func(ctx context.Context, tx store.Tx) error) {
	w.t.Helper()
	if err := w.store.InTx(testkit.Context(w.t), run); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) event(public time.Time, edges ...record.Record) {
	w.t.Helper()
	exact := rows.PrecisionExact
	e := rows.Event{PublicAt: &public, PublicPrecision: &exact, KnownAt: public.Add(time.Minute)}
	if len(edges) > 0 {
		e.Beneficiaries = &rows.Beneficiaries{MappedAt: public.Format(time.RFC3339), Edges: edges}
	}
	w.insert(e)
}

func (w *world) insert(e rows.Event) {
	w.t.Helper()
	e.EventID, e.Statement, e.TokenIDs, e.Lifecycle = eventID, "Uniswap turns the fee switch on", []string{uni}, rows.LifecycleOpen
	e.Stage, e.Certainty, e.LastNewsAt = "PROPOSAL", "HIGH", e.KnownAt
	w.inTx(func(ctx context.Context, tx store.Tx) error { return eventsdb.Insert(ctx, tx, e) })
}

func (w *world) order(anchor time.Time) capturedb.TargetKey {
	w.t.Helper()
	w.inTx(func(ctx context.Context, tx store.Tx) error {
		return capturedb.SaveTarget(ctx, tx, rows.Target{EventID: eventID, TokenID: uni, Priority: 1, Anchor: anchor}, testkit.Now())
	})
	return capturedb.TargetKey{EventID: eventID, TokenID: uni, Anchor: anchor}
}

func (w *world) claim(key capturedb.TargetKey) {
	w.t.Helper()
	if claimed, err := capturedb.ClaimBackfill(testkit.Context(w.t), w.store, key); err != nil || !claimed {
		w.t.Fatalf("%v %v", claimed, err)
	}
}

func (w *world) finish(ctx context.Context, key capturedb.TargetKey) error {
	recorded, err := capturedb.FinishBackfill(ctx, w.store, key, rows.BackfillComplete, "")
	if err == nil && !recorded {
		err = errors.New("the end of the backfill was not recorded")
	}
	return err
}

func (w *world) captured(anchor time.Time) capturedb.TargetKey {
	w.t.Helper()
	key := w.order(anchor)
	w.claim(key)
	if err := w.finish(testkit.Context(w.t), key); err != nil {
		w.t.Fatal(err)
	}
	return key
}

func (w *world) count(table string) int64 {
	w.t.Helper()
	n, _, err := store.One[int64](testkit.Context(w.t), w.store, "SELECT count(*) FROM "+table, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	return n
}

func (w *world) databaseTime() time.Time {
	w.t.Helper()
	now, _, err := store.One[time.Time](testkit.Context(w.t), w.store, databaseTime, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	return now
}

func (w *world) put(recordedAt time.Time, listed ...marketdata.Row) {
	w.t.Helper()
	if err := marketdb.Insert(testkit.Context(w.t), w.series, w.series.Database(), listed[0].Table(), listed, recordedAt, 1); err != nil {
		w.t.Fatal(err)
	}
}

func dec(value float64) pydec.Dec {
	parsed, err := pydec.Parse(strconv.FormatFloat(value, 'f', 8, 64))
	if err != nil {
		panic(err)
	}
	return parsed
}

func some[T any](value T) *T { return &value }

func instrument(id string) marketdata.Instrument {
	venue, _, _ := strings.Cut(id, ":")
	token := uni
	if id == btcBinance {
		token = btc
	}
	return marketdata.Instrument{InstrumentID: id, TokenID: token, Venue: venue}
}

func candle(id string, opened time.Time, price, volume float64) marketdata.Row {
	return marketdata.Kline{
		Instrument: instrument(id), OpenTime: opened, O: dec(price), H: dec(price), L: dec(price), C: dec(price),
		VolumeNative: dec(volume), VolumeUSD: some(dec(volume * price)), QuoteUSDRate: some(dec(1)), Complete: true,
	}
}

func bar(id string, minute time.Time, buy, sell, price float64) marketdata.Row {
	end := minute.Add(time.Minute)
	trade := fmt.Sprintf(`{"trade_id":"%d","price":"%g","ts":"%s"}`, minute.Unix(), price, end.Add(-time.Microsecond).Format("2006-01-02T15:04:05.000000Z"))
	return marketdata.FlowBar{
		Instrument: instrument(id), MinuteStart: minute, BuyQty: dec(buy), SellQty: dec(sell), BuyUSD: some(dec(buy * price)), SellUSD: some(dec(sell * price)),
		NBuy: 200, NSell: 50, SumSqQty: dec(1), H: some(dec(price)), L: some(dec(price)), C: some(dec(price)), SizeBuckets: some("{}"),
		LastTrade: &trade, ReferencePoints: some(fmt.Sprintf(`[{"boundary":"%s","complete":true,"last_trade":%s}]`, end.Format("2006-01-02T15:04:05.000000Z"), trade)),
		Complete: true,
	}
}

func book(id string, at time.Time) marketdata.Row {
	return marketdata.Book{
		Instrument: instrument(id), ExchangeTS: at, Mid: dec(101.1), SpreadBps: dec(1),
		Depth:           some(`{"bid":{"p1":{"usd":"100000000","native":"1000000"}},"ask":{"p1":{"usd":"100000000","native":"1000000"}}}`),
		RangeCoveredPct: some(`{"bid":2,"ask":2}`), QuoteUSDRate: some(dec(1)), IntegrityOK: true, SecondPathConfirmed: true,
	}
}

func (w *world) fill(cutoff, anchor time.Time) {
	w.t.Helper()
	var candles, bars, books, readings []marketdata.Row
	for minute := cutoff.Add(-9 * 24 * time.Hour); minute.Before(cutoff); minute = minute.Add(time.Minute) {
		price := 100 * (1 + 0.02*math.Sin(minute.Add(time.Minute).Sub(anchor).Hours()/6))
		buy, sell := 75.0, 75.0
		if !minute.Before(anchor) {
			price, buy, sell = 100*(1+0.011*float64(minute.Add(time.Minute).Sub(anchor))/float64(cutoff.Sub(anchor))), 100, 50
		}
		for _, id := range venues {
			candles = append(candles, candle(id, minute, price, buy+sell))
			if !minute.Before(cutoff.Add(-25 * time.Hour)) {
				bars = append(bars, bar(id, minute, buy, sell, price))
			}
		}
		candles = append(candles, candle(uniPerp, minute, price, 100), candle(btcBinance, minute, 100, 1000))
	}
	for at := cutoff.Add(-25 * time.Hour); !at.After(cutoff); at = at.Add(5 * time.Minute) {
		for _, id := range venues {
			books = append(books, book(id, at))
		}
	}
	for at := cutoff.Add(-9 * 24 * time.Hour); !at.After(cutoff); at = at.Add(5 * time.Minute) {
		readings = append(readings,
			marketdata.Reading{Instrument: instrument(uniPerp), Metric: marketdata.OI, TS: at, Source: "rest:/fapi/v1/openInterest", Value: dec(1000), ValueUSD: some(dec(100000))},
			marketdata.Reading{Instrument: instrument(uniPerp), Metric: marketdata.Mark, TS: at, Source: "rest:/fapi/v1/premiumIndex", Value: dec(100)})
	}
	for at := cutoff.Add(-9 * 24 * time.Hour); !at.After(cutoff); at = at.Add(8 * time.Hour) {
		readings = append(readings, marketdata.Reading{
			Instrument: instrument(uniPerp), Metric: marketdata.FundingSettled, TS: at, Source: "rest:/fapi/v1/fundingRate",
			Value: dec(0.0001), IntervalH: some(dec(8)), FundingTime: some(at),
		})
	}
	for _, rows := range [][]marketdata.Row{candles, bars, books, readings} {
		w.put(cutoff, rows...)
	}
}
