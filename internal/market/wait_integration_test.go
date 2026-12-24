//go:build integration

package market

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type busyClock struct {
	*clock.Fake
	slept  int
	during func(slept int)
}

func (c *busyClock) Sleep(ctx context.Context, d time.Duration) error {
	c.slept++
	if c.during != nil {
		c.during(c.slept)
	}
	return c.Fake.Sleep(ctx, d)
}

func waiting(t *testing.T, h *harness) (*busyClock, time.Time) {
	t.Helper()
	busy, anchor := &busyClock{Fake: h.clock}, moment(-1)
	h.Service.clock = busy
	addEvents(t, h.store, event{ID: "E", KnownAt: anchor})
	h.escalate(t, "E", anchor, uni)
	return busy, anchor
}

func TestPort_capture_wait_is_bounded_and_late_completion_supersedes_timeout(t *testing.T) {
	h, ctx := liveHarness(t), testkit.Context(t)
	busy, anchor := waiting(t, h)
	result, err := h.Wait(ctx, "E", uni, anchor, 900*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if result["status"] != incomplete || result["reason"] != waitExpired || result["bounded_wait_s"] != 0.9 || busy.slept != 4 {
		t.Fatal(result, busy.slept)
	}
	view := func() record.Record {
		t.Helper()
		snapshot, err := h.Snapshot(ctx, "E", uni, contracts.Moment{Cutoff: h.clock.Now()}, &contracts.Anchor{At: anchor, Kind: "T0", Exact: true})
		if err != nil {
			t.Fatal(err)
		}
		return record.Map(snapshot, "capture_status")
	}
	if status := view(); status["status"] != incomplete || status["reason"] != waitExpired || status["bounded_wait_s"] != 0.9 {
		t.Fatal(status)
	}
	busy.slept, busy.during = 0, func(slept int) {
		if slept == 2 {
			setBackfill(t, h.store, "E", uni, rows.BackfillComplete, nil, pointer(testkit.Now()))
		}
	}
	if result, err = h.Wait(ctx, "E", uni, anchor, time.Minute); err != nil {
		t.Fatal(err)
	}
	if result["status"] != "COMPLETE" || result["reason"] != nil || result["bounded_wait_s"] != 0.5 {
		t.Fatal(result)
	}
	if status := view(); status["status"] != "COMPLETE" || status["reason"] != nil || status["bounded_wait_s"] != 0.5 {
		t.Fatal(status)
	}
	h.clock.Advance(25 * time.Hour)
	h.minute(t)
	if len(h.waits) != 0 {
		t.Fatal(h.waits)
	}
}

func TestWaitAsksForTheExactAnchor(t *testing.T) {
	h, ctx := offlineCapture(t, smallDocuments()), testkit.Context(t)
	busy, anchor := waiting(t, h)
	for _, asked := range []struct {
		token  string
		anchor time.Time
	}{{uni, anchor.Add(time.Second)}, {btc, anchor}} {
		result, err := h.Wait(ctx, "E", asked.token, asked.anchor, time.Minute)
		if err != nil || result["status"] != notRequested || result["reason"] != "NO_DURABLE_CAPTURE_REQUEST_FOR_EXACT_ANCHOR" ||
			result["anchor"] != timeprec.ISO(asked.anchor) || busy.slept != 0 {
			t.Fatal(result, err)
		}
	}
	stopped, stop := context.WithCancel(ctx)
	busy.during = func(int) { stop() }
	if _, err := h.Wait(stopped, "E", uni, anchor, time.Minute); err == nil {
		t.Fatal("a stopped wait answered")
	}
}

func TestReplayNeitherWaitsNorAsksCapture(t *testing.T) {
	h := newHarness(t, testkit.Postgres(t), testkit.ClickHouse(t), generationOf(t, settings(true), smallDocuments()))
	busy, anchor := waiting(t, h)
	ctx := testkit.Context(t)
	result, err := h.Wait(ctx, "E", uni, anchor, time.Hour)
	if err != nil || result["reason"] != waitExpired || result["bounded_wait_s"] != 0.0 || busy.slept != 0 {
		t.Fatal(result, err)
	}
	snapshot, err := h.Snapshot(ctx, "E", uni, contracts.Moment{Cutoff: testkit.Now()}, nil)
	if err != nil || record.Path(snapshot, "capture_metadata", "tier") != hot {
		t.Fatal(err)
	}
	if err := h.Repair(ctx, uni, moment(-1), moment(0), time.Second); err != nil || h.Steps() != nil || h.server.asked != 0 {
		t.Fatal(err, h.server.asked)
	}
}

func TestSnapshotNamesTheHotEventsOfTheCutoff(t *testing.T) {
	h := liveHarness(t)
	addEvents(t, h.store, event{ID: "A", KnownAt: moment(-9)}, event{ID: "B", KnownAt: moment(-9)}, event{ID: "C", KnownAt: moment(-9)})
	addOrder(t, h.store, order{EventID: "A", TokenID: uni, ActiveFrom: moment(-5)}, moment(-5))
	addOrder(t, h.store, order{EventID: "B", TokenID: uni, ActiveFrom: moment(-8), ExpiresAt: pointer(moment(-4))}, moment(-8))
	addOrder(t, h.store, order{EventID: "C", TokenID: uni, ActiveFrom: moment(-1)}, moment(-1))
	for _, want := range []struct {
		cutoff, since float64
		events        []string
	}{{0, -8, []string{"A", "C"}}, {-2, -8, []string{"A"}}, {-4.5, -8, []string{"A", "B"}}} {
		snapshot, err := h.Snapshot(testkit.Context(t), "A", uni, contracts.Moment{Cutoff: moment(want.cutoff)}, nil)
		if err != nil {
			t.Fatal(err)
		}
		metadata := record.Map(snapshot, "capture_metadata")
		if got := strings.Join(metadata["hot_events"].([]string), ","); got != strings.Join(want.events, ",") ||
			metadata["tier_effective_at"] != timeprec.ISO(moment(want.since)) || metadata["tier_basis"] != tierBasis {
			t.Fatal(want, metadata)
		}
	}
}

func TestCoverage(t *testing.T) {
	h, ctx, now := liveHarness(t), testkit.Context(t), testkit.Now()
	const perp, spot = "binance:perp:UNI", "binance:spot:UNI"
	bar := func(instrument string, at time.Time, complete bool) marketdata.Row {
		one := dec(t, "1")
		return marketdata.FlowBar{
			Instrument:  marketdata.Instrument{InstrumentID: instrument, TokenID: uni, Venue: "binance"},
			MinuteStart: at, BuyQty: one, SellQty: one, SumSqQty: one, Complete: complete,
		}
	}
	insert(t, h.series, now, bar(perp, moment(-1), false), bar(perp, moment(-2), false), bar(perp, moment(-0.5), true),
		bar(perp, moment(-25), false), bar(spot, moment(-1), true), bar(spot, moment(0), false))
	addEvents(t, h.store, event{ID: "E", KnownAt: moment(-1)})
	h.escalate(t, "E", moment(-1), uni)
	h.server.streams = []captureapi.StreamState{
		{InstrumentID: perp, Stream: "WS", State: "CONNECTED", UpdatedAt: now, ConnectedSince: pointer(moment(-1)), LastTradeTS: pointer(moment(-1))},
		{InstrumentID: spot, Stream: "WS", State: "CONNECTED", UpdatedAt: now.Add(-31 * time.Second), ConnectedSince: pointer(moment(-1)), LastTradeTS: pointer(moment(-3))},
	}
	read := func() (record.Record, map[string]record.Record) {
		t.Helper()
		found, err := h.Coverage(ctx)
		if err != nil {
			t.Fatal(err)
		}
		listed := map[string]record.Record{}
		for _, item := range record.List(found, "instruments") {
			row := item.(record.Record)
			listed[record.Str(row, "instrument_id")] = row
		}
		return found, listed
	}
	found, listed := read()
	if row := listed[perp]; row["tier"] != hot || row["stream_connected"] != true || row["last_trade_ts"] != timeprec.ISO(moment(-1)) ||
		row["gap_count"] != int64(2) || row["latest_gap"] != timeprec.ISO(moment(-1)) || row["metadata_status"] != liveVerified {
		t.Fatal(row)
	}
	if row := listed[spot]; row["stream_connected"] != false || row["last_trade_ts"] != timeprec.ISO(moment(-3)) || row["gap_count"] != 0 || row["latest_gap"] != nil {
		t.Fatal(row)
	}
	if row := listed["kraken:spot:CRV"]; row["tier"] != base || row["metadata_status"] != "UNVERIFIED" || row["stream_connected"] != false {
		t.Fatal(row)
	}
	matrix, statuses := record.List(found, "matrix"), map[string]string{}
	for _, item := range matrix {
		row := item.(record.Record)
		statuses[record.Str(row, "token_id")+" "+record.Str(row, "venue")+" "+record.Str(row, "market_type")] = record.Str(row, "status")
	}
	if len(matrix) != 27 || statuses[uni+" binance PERP_LINEAR"] != liveVerified || statuses[crv+" kraken SPOT"] != "CONFIGURED_UNTESTED" ||
		statuses[btc+" okx SPOT"] != "NO_REGISTRY_INSTRUMENT" {
		t.Fatal(len(matrix), statuses)
	}
	h.server.gone = true
	for id, row := range second(read()) {
		if row["stream_connected"] != nil || row["last_trade_ts"] != nil {
			t.Fatal(id, row)
		}
	}
}

func second[A, B any](_ A, b B) B { return b }

func TestSnapshotsRefuseAnUnknownCutoff(t *testing.T) {
	h, ctx := liveHarness(t), testkit.Context(t)
	if _, err := h.Snapshot(ctx, "E", uni, contracts.Moment{}, nil); err == nil || err.Error() != "Snapshot requires a cutoff value" {
		t.Fatal(err)
	}
	if _, err := h.ConditionSnapshot(ctx, "E", uni, contracts.Moment{}, nil, nil); err == nil || err.Error() != "Condition snapshot requires a cutoff value" {
		t.Fatal(err)
	}
}

func TestAWaitDoesNotTakeTheResultOfAnotherAnchor(t *testing.T) {
	h, ctx := offlineCapture(t, smallDocuments()), testkit.Context(t)
	busy, anchor := waiting(t, h)
	busy.during = func(slept int) {
		if slept == 1 {
			h.escalate(t, "E", moment(-0.5), uni)
			setBackfill(t, h.store, "E", uni, rows.BackfillComplete, nil, pointer(testkit.Now()))
		}
	}
	result, err := h.Wait(ctx, "E", uni, anchor, time.Second)
	if err != nil || result["status"] != incomplete || result["reason"] != waitExpired || result["bounded_wait_s"] != 1.0 {
		t.Fatal(result, err)
	}
}
