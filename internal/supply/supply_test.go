package supply

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/ratebudget"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func registry(tokens ...any) record.Record {
	return record.Record{
		"registry":           record.Record{"tokens": tokens},
		"exchange_addresses": record.Record{"wallet_lists": []any{}},
	}
}

func webOf(t *testing.T, handler http.HandlerFunc) *web {
	t.Helper()
	c := testkit.Clock()
	return newWeb(c, ratebudget.New(c), "agent", testkit.Transport(t, handler))
}

func status(code int, header string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if header != "" {
			w.Header().Set("Retry-After", header)
		}
		w.WriteHeader(code)
	}
}

func TestRequestsToOneHostStartApart(t *testing.T) {
	w := webOf(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "agent" {
			t.Error("the user agent is missing")
		}
		_, _ = w.Write([]byte("[]"))
	})
	for host, spacing := range map[string]time.Duration{etherscanHost: 350 * time.Millisecond, "api.llama.fi": 80 * time.Millisecond} {
		began := w.clock.Mono()
		for range 3 {
			if _, err := w.get(t.Context(), "https://"+host+"/x", nil, nil); err != nil {
				t.Fatal(err)
			}
		}
		if spent := w.clock.Mono() - began; spent != 2*spacing {
			t.Errorf("%s: %s", host, spent)
		}
	}
}

func TestPort_test_an_http_retry_after_429_is_charged_before_it_is_sent(t *testing.T) {
	sent := 0
	w := webOf(t, func(w http.ResponseWriter, r *http.Request) {
		sent++
		status(429, "1")(w, r)
	})
	later := &deferredError{budgetExhausted, time.Second}
	_, err := w.get(t.Context(), etherscanURL, nil, func(context.Context) error { return later })
	if !errors.Is(err, later) || sent != 1 {
		t.Fatalf("%v after %d requests", err, sent)
	}
}

func TestRateLimitsPauseTheHostAndEndAfterFourAttempts(t *testing.T) {
	for header, pause := range map[string]time.Duration{"": 60 * time.Second, "0": time.Second, "7": 7 * time.Second, "900": 60 * time.Second, "soon": 60 * time.Second} {
		sent := 0
		w := webOf(t, func(w http.ResponseWriter, r *http.Request) {
			sent++
			status(429, header)(w, r)
		})
		began := w.clock.Mono()
		_, err := w.get(t.Context(), "https://api.llama.fi/x", nil, nil)
		if err == nil || err.Error() != "api.llama.fi: rate limited after bounded retries" || sent != 4 {
			t.Errorf("%q: %v after %d requests", header, err, sent)
		}
		if spent := w.clock.Mono() - began; spent != 3*(pause+otherSpacing) {
			t.Errorf("%q: waited %s", header, spent)
		}
		wait, _ := w.budgets.TryAcquire(t.Context(), ratebudget.Bucket{Key: "k", Capacity: 1, Window: 3600}, ratebudget.Options{Host: "api.llama.fi"})
		if wait != pause {
			t.Errorf("%q: the shared budget is closed for %s", header, wait)
		}
	}
}

func TestABanStopsAtOnceAndClosesTheHostForItsWholeTime(t *testing.T) {
	w := webOf(t, status(418, "900"))
	_, err := w.get(t.Context(), "https://api.llama.fi/x", nil, nil)
	if err == nil || err.Error() != "api.llama.fi: HTTP 418 banned for 900s" {
		t.Fatal(err)
	}
	wait, _ := w.budgets.TryAcquire(t.Context(), ratebudget.Bucket{Key: "k", Capacity: 1, Window: 3600}, ratebudget.Options{Host: "api.llama.fi"})
	if wait != 900*time.Second {
		t.Fatal(wait)
	}
}

func TestExchangeHostsAreRefused(t *testing.T) {
	w := webOf(t, func(http.ResponseWriter, *http.Request) { t.Error("a request was sent") })
	_, err := w.get(t.Context(), "https://api.binance.com/api/v3/time", nil, nil)
	if fault.KindOf(err) != "RuntimeError" || err.Error() != "exchange REST belongs to tank-capture (capture/README.md)" {
		t.Fatal(err)
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	w := webOf(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.test/", http.StatusFound)
	})
	if _, err := w.get(t.Context(), "https://api.llama.fi/x", nil, nil); err == nil || fault.KindOf(err) != "JSONDecodeError" {
		t.Fatal(err)
	}
}

func TestDailySeriesKeepEightDaysOrTheirNewestPoint(t *testing.T) {
	now := testkit.Now()
	at := func(days ...int) []any {
		chart := []any{}
		for _, day := range days {
			chart = append(chart, []any{now.AddDate(0, 0, -day).Unix(), "1"})
		}
		return chart
	}
	for _, tc := range []struct{ given, want []any }{
		{at(30, 9, 8, 1, 0), at(8, 1, 0)},
		{at(30, 12, 20), at(12)},
		{at(), at()},
	} {
		metric := record.Record{"totalDataChart": tc.given}
		cutChart(metric, now)
		if !record.Equal(metric["totalDataChart"], any(tc.want)) {
			t.Errorf("%v became %v", tc.given, metric["totalDataChart"])
		}
	}
}

func TestStoredSeriesReachEightDaysBack(t *testing.T) {
	h := newHarness(t, registry(), "", map[string][]any{
		"https://stablecoins.llama.fi/stablecoincharts/Ethereum": {jsonInt("200"),
			`[{"date":1,"totalCirculatingUSD":{"a":1}},{"date":1797984000,"totalCirculatingUSD":{"a":2}}]`},
	})
	if err := h.readChainLiquidity(t.Context(), record.Record{"token_id": "t", "chains": []any{"Ethereum"}}); err != nil {
		t.Fatal(err)
	}
	series := record.List(h.saved[0].Payload, "series")
	if len(series) != 1 || record.Str(series[0].(record.Record), "supply_usd") != "2" || h.saved[0].Reason != nil {
		t.Fatalf("%+v", h.saved)
	}
}

func TestChainsWithoutDefiLlamaStablecoinDatasetRecordExplicitReasonWithoutFetching(t *testing.T) {
	h := newHarness(t, registry(), "", nil)
	if err := h.readChainLiquidity(t.Context(), record.Record{"token_id": "bitcoin:BTC", "defillama_chain_name": "Bitcoin"}); err != nil {
		t.Fatal(err)
	}
	if len(h.web.asked) != 0 || len(h.saved) != 1 || h.saved[0].Chain != "Bitcoin" || h.saved[0].Reason == nil || *h.saved[0].Reason != "NO_PUBLISHED_STABLECOIN_DATASET" {
		t.Fatalf("asked=%v saved=%+v", h.web.asked, h.saved)
	}
}

func TestUnlocksKeepTheWholeScheduleWithPastDates(t *testing.T) {
	h := newHarness(t, registry(), "", map[string][]any{
		"https://defillama-datasets.llama.fi/emissions/slug": {jsonInt("200"),
			`{"documentedData":{"data":[{"label":"Team","data":[{"timestamp":0,"unlocked":0},{"timestamp":86400,"unlocked":5},{"timestamp":4102444800,"unlocked":7}]}]}}`},
	})
	if err := h.readUnlocks(t.Context(), record.Record{"token_id": "t", "unlock_slug": "slug"}); err != nil {
		t.Fatal(err)
	}
	unlocks := record.List(h.saved[0].Payload, "unlocks")
	if len(unlocks) != 2 || unlocks[0].(record.Record)["date"] != "1970-01-02T00:00:00Z" || unlocks[1].(record.Record)["qty"] != "2" {
		t.Fatalf("%v", unlocks)
	}
}

func TestDecimalsOfAContractAreAskedOnceAndLeaveTheRegistryAlone(t *testing.T) {
	row := record.Record{"chain": "Ethereum", "chain_id": jsonInt("1"), "address": "0x1"}
	h := newHarness(t, registry(), "KEY", map[string][]any{
		"https://api.etherscan.io/v2/api?action=eth_call&chainid=1&data=0x313ce567&module=proxy&tag=latest&to=0x1": {jsonInt("200"), `{"result":"0x06"}`},
	})
	for range 2 {
		if err := h.readInventory(t.Context(), record.Record{"token_id": "t", "contracts": []any{row}}); err != nil {
			t.Fatal(err)
		}
	}
	if len(h.web.asked) != 1 || row["decimals"] != nil {
		t.Fatalf("%v %v", h.web.asked, row)
	}
}

func TestEtherscanFreePlanUnsupportedChainShortCircuitsRemainingWalletsAndPasses(t *testing.T) {
	docs := record.Record{
		"registry": record.Record{"tokens": []any{}},
		"exchange_addresses": record.Record{
			"wallet_lists": []any{
				record.Record{"venue": "binance", "commit": "c1", "addresses": []any{"0xaaa", "0xbbb", "0xccc"}},
				record.Record{"venue": "okx", "commit": "c2", "addresses": []any{"0xddd", "0xeee"}},
			},
		},
	}
	baseContract := record.Record{"chain": "Base", "chain_id": jsonInt("8453"), "address": "0x1", "decimals": jsonInt("18")}
	otherBase := record.Record{"chain": "Base", "chain_id": jsonInt("8453"), "address": "0x2", "decimals": jsonInt("18")}
	denied := `{"status":"0","message":"NOTOK","result":"Free API access is not supported for this chain. Please upgrade your api plan for full chain coverage."}`
	h := newHarness(t, docs, "KEY", map[string][]any{
		"https://api.etherscan.io/v2/api?action=tokenbalance&address=0xaaa&chainid=8453&contractaddress=0x1&module=account&tag=latest": {jsonInt("200"), denied},
	})
	if err := h.readInventory(t.Context(), record.Record{"token_id": "aerodrome:AERO", "contracts": []any{baseContract}}); err != nil {
		t.Fatal(err)
	}
	if len(h.web.asked) != 1 {
		t.Fatalf("expected 1 probe call on first pass, got %d: %v", len(h.web.asked), h.web.asked)
	}
	if err := h.readInventory(t.Context(), record.Record{"token_id": "layerzero:ZRO", "contracts": []any{otherBase}}); err != nil {
		t.Fatal(err)
	}
	if len(h.web.asked) != 1 {
		t.Fatalf("expected 0 calls for cached unsupported chain, got %d: %v", len(h.web.asked), h.web.asked)
	}
	if !h.unsupportedChains["8453"] {
		t.Fatalf("expected chain 8453 cached as unsupported")
	}
}

func TestPort_test_etherscan_daily_limit_stops_calls_until_utc_midnight(t *testing.T) {
	c := testkit.Clock()
	c.Advance(23*time.Hour + 59*time.Minute)
	b := &etherscanBudget{clock: c, budgets: ratebudget.New(c)}
	var later *deferredError
	if err := b.providerLimitReached(); !errors.As(err, &later) || later.reason != dailyLimitReached || later.retry != time.Minute {
		t.Fatal(err)
	}
	if err := b.spend(t.Context(), true); !errors.As(err, &later) {
		t.Fatal(err)
	}
	c.Advance(time.Minute)
	if err := b.admit(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestARefreshLargerThanTheHourlyShareIsAnError(t *testing.T) {
	c := testkit.Clock()
	b := &etherscanBudget{clock: c, budgets: ratebudget.New(c), configured: 24, perDay: 24}
	if err := b.reserve(t.Context(), 2); err == nil || err.Error() != "ETHERSCAN_REFRESH_EXCEEDS_HOURLY_BUDGET" || fault.KindOf(err) != "SemanticError" {
		t.Fatal(err)
	}
}

func TestReplayReadsNothing(t *testing.T) {
	h := newHarness(t, registry(), "", nil)
	h.replay = true
	if err := h.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestACancelledPassRecordsNothing(t *testing.T) {
	h := newHarness(t, registry(record.Record{"token_id": "t", "unlock_slug": "slug"}), "", nil)
	ctx, cancel := context.WithCancel(t.Context())
	h.steps = []step{{rows.SupplyUnlocks, func(context.Context, record.Record) error {
		cancel()
		return errors.New("stopped")
	}}}
	if err := h.pass(ctx, nil); !errors.Is(err, context.Canceled) || len(h.saved) != 0 || len(h.refreshed) != 0 {
		t.Fatalf("%v %v", err, h.saved)
	}
}

func TestAFailedPassIsLoggedAndThePanicStaysInside(t *testing.T) {
	h := newHarness(t, registry(), "", nil)
	h.store = nil
	if err := h.guarded(t.Context()); fault.KindOf(err) != "Panic" {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	h.clockStops(cancel)
	if err := h.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if !strings.Contains(h.logs.String(), "supply capture failed: Panic") {
		t.Fatal(h.logs.String())
	}
}

type stopping struct {
	still
	stop context.CancelFunc
}

func (s stopping) Sleep(ctx context.Context, d time.Duration) error {
	if d == loopSleep {
		s.stop()
	}
	return s.still.Sleep(ctx, d)
}

func (h *harness) clockStops(stop context.CancelFunc) {
	h.Reader.clock = stopping{still{h.clock}, stop}
}

func TestPowersOfTenFollowThePrecision(t *testing.T) {
	for power, want := range map[int]string{0: "1", 6: "1000000", 100: "1." + strings.Repeat("0", 99) + "E+100"} {
		got, err := tenTo(power)
		if err != nil || got.String() != want {
			t.Errorf("%d: %s %v", power, got, err)
		}
	}
	if got, err := scaled("7", 255); err != nil || got.Cmp(pydec.MustParse("7E-255")) != 0 {
		t.Errorf("%s %v", got, err)
	}
}
