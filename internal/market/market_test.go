package market

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const uniswap = "uniswap:UNI"

func offline(t *testing.T) *harness {
	t.Helper()
	return newHarness(t, offlineStore(), offlineSeries(t), generationOf(t, settings(false), smallDocuments()))
}

func ago(d time.Duration) *time.Time {
	at := testkit.Now().Add(-d)
	return &at
}

func TestNewNeedsEveryDependency(t *testing.T) {
	if _, err := New(Deps{}); err == nil || !strings.HasPrefix(err.Error(), "market: ") {
		t.Fatal(err)
	}
}

func (h *harness) liquidationsNow(t *testing.T, cutoff time.Time) record.Record {
	t.Helper()
	live, _ := h.streams(testkit.Context(t))
	return h.registry.liquidations(live, uniswap, cutoff)
}

func TestAQuietStreamIsConnectedAndAStaleOneIsNot(t *testing.T) {
	const binance, okx = "binance:perp:UNI", "okx:perp:UNI"
	h, now := offline(t), testkit.Now()
	quiet := captureapi.StreamState{InstrumentID: binance, Stream: "WS", State: "CONNECTED", UpdatedAt: now.Add(-30 * time.Second),
		ConnectedSince: ago(time.Hour), LastMessageAt: ago(50 * time.Minute), WatermarkTS: ago(50 * time.Minute)}
	stale := quiet
	stale.InstrumentID, stale.UpdatedAt = okx, now.Add(-31*time.Second)
	h.server.streams = []captureapi.StreamState{quiet, stale, {InstrumentID: "nobody:perp:X", Stream: "WS", State: "CONNECTED", UpdatedAt: now}}
	found := h.liquidationsNow(t, now)
	states, observed := record.Map(found, "coverage_status_by_instrument"), record.Map(found, "observed_through")
	if states[binance] != stateLive || states[okx] != stateDown || len(states) != 2 {
		t.Fatal(states)
	}
	if len(observed) != 1 || observed[binance] != timeprec.ISO(now.Add(-50*time.Minute)) {
		t.Fatal(observed)
	}
	h.server.gone = true
	found = h.liquidationsNow(t, now)
	states, observed = record.Map(found, "coverage_status_by_instrument"), record.Map(found, "observed_through")
	if states[binance] != stateDown || states[okx] != stateDown || len(observed) != 0 {
		t.Fatal(found)
	}
}

func TestRepairNeverFailsTheCaller(t *testing.T) {
	h, now := offline(t), testkit.Now()
	repair := func(ctx context.Context) error {
		return h.Repair(ctx, uniswap, now.Add(-time.Hour), now, 5*time.Second)
	}
	if err := repair(testkit.Context(t)); err != nil || h.logs.Len() != 0 || len(h.server.repaired) != 1 {
		t.Fatal(err, h.logs.String())
	}
	if asked := h.server.repaired[0]; asked.TokenID != uniswap || asked.BudgetMS != 5000 || !asked.End.Equal(now) {
		t.Fatalf("%+v", asked)
	}
	h.server.refusal = captureapi.ReasonBudgetExhausted
	if err := repair(testkit.Context(t)); err != nil {
		t.Fatal(err)
	}
	h.server.refusal, h.server.gone = "", true
	if err := repair(testkit.Context(t)); err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{captureapi.ReasonBudgetExhausted, captureapi.ReasonNoAnswer} {
		if !strings.Contains(h.logs.String(), "window repair for "+uniswap+": "+reason) {
			t.Fatal(h.logs.String())
		}
	}
	stopped, stop := context.WithCancel(testkit.Context(t))
	stop()
	if err := repair(stopped); err == nil {
		t.Fatal("a stopped caller was told that the repair ended")
	}
}

func TestPort_bucketed_oi_cadence_is_bounded_by_its_source(t *testing.T) {
	h := offline(t)
	metadata := h.registry.captureMetadata(h.gen, uniswap, testkit.Now(), tier{name: hot}, h.registry.streams(nil))
	interest := record.Path(metadata, "collections", "oi").(record.Record)
	if interest["cadence_s"] != 60.0 || record.Map(interest, "cadence_s_by_metric")[bybitOI] != 300.0 ||
		record.Map(interest, "cadence_basis_by_metric")[bybitOI] != bucketBasis {
		t.Fatal(interest)
	}
}

func TestPort_ticker_freshness_uses_the_ticker_poll_cadence_of_the_capture_tier(t *testing.T) {
	documents := smallDocuments()
	documents["thresholds"] = record.Record{"base_kline_interval_s": 60, "hot_ticker_interval_s": 120, "base_ticker_interval_s": 300}
	h := newHarness(t, offlineStore(), offlineSeries(t), generationOf(t, config.Settings{}, documents))
	for name, want := range map[string]float64{hot: 120, base: 300} {
		metadata := h.registry.captureMetadata(h.gen, uniswap, testkit.Now(), tier{name: name}, h.registry.streams(nil))
		if got := record.Path(metadata, "collections", "tickers", "cadence_s"); got != want {
			t.Fatal(name, got)
		}
	}
}

func TestPort_full_registry_loads(t *testing.T) {
	h := newHarness(t, offlineStore(), offlineSeries(t), testkit.Generation(t))
	inputs, spot := h.registry.inputs(uniswap)
	if len(record.List(inputs, "sector_baskets")) == 0 || len(record.List(inputs, "tokens")) != len(h.registry.tokens) || len(spot) == 0 {
		t.Fatal(len(spot), len(h.registry.tokens))
	}
	record.List(inputs, "tokens")[0].(record.Record)["symbol"] = "changed"
	if record.Str(h.registry.tokens[0], "symbol") == "changed" {
		t.Fatal("a snapshot shares its rows with the registry")
	}
}
