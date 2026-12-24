package flow

import (
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const hours4 = 4 * time.Hour

var days30 = cutoff.Add(-30 * model.Day)

func perp(venue string) model.Instrument {
	return model.Instrument{InstrumentID: venue + ":perp:T", Venue: venue, Market: model.MarketPerp}
}

func captured(from, through any, ids ...string) record.Record {
	since, until := record.Record{}, record.Record{}
	for _, id := range ids {
		since[id], until[id] = from, through
	}
	return record.Record{"collections": record.Record{"liquidations": record.Record{"coverage_start": since, "observed_through": until}}}
}

func derived(t *testing.T, in Input, window string) model.Derivatives {
	t.Helper()
	in.Params = defaults(t)
	d, err := in.DerivativesTruth(window, cutoff.Add(-hours4), cutoff)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func observed(instrumentID string) model.OIEndpoint {
	return model.OIEndpoint{
		Window: model.W4H, InstrumentID: instrumentID, StartObservedAt: model.Ptr(cutoff.Add(-hours4)), EndObservedAt: &cutoff,
		NativeStart: model.Ptr(100.0), NativeEnd: model.Ptr(108.0), USDStart: model.Ptr(1000.0), USDEnd: model.Ptr(1080.0),
	}
}

func usual(instrumentID string) model.OIHistory {
	last := cutoff.Add(-hours4)
	return model.OIHistory{
		Window: model.W4H, InstrumentID: instrumentID, FirstObservation: &days30, LastObservation: &last,
		NativeLow: model.Ptr(-0.03), NativeHigh: model.Ptr(0.035), NativeFirstEnd: &days30, NativeLastEnd: &last,
		USDLow: model.Ptr(-0.04), USDHigh: model.Ptr(0.05), USDFirstEnd: &days30, USDLastEnd: &last,
	}
}

func decomposed(n0, n1, p0, p1 string) model.OIDecomposition {
	d := model.Decompose(pydec.MustParse(n0), pydec.MustParse(n1), pydec.MustParse(p0), pydec.MustParse(p1))
	return model.OIDecomposition{Position: &d.Position, Markup: &d.Markup, Interaction: &d.Interaction, PositionShare: d.PositionShare}
}

func TestPort_test_oi_formula_vectors(t *testing.T) {
	yes, no := true, false
	d := decomposed("100", "108.18", "1", "1.0705")
	amount(t, "position", d.Position, "8.18")
	amount(t, "markup", d.Markup, "7.05")
	amount(t, "interaction", d.Interaction, "0.57669")
	near(t, "position share", d.PositionShare, 0.5175, 0.0005)
	holds(t, "class", oiClass(&yes, &yes, d), model.OIRealNative)
	d = decomposed("100", "100.5", "1", "1.1")
	holds(t, "class", oiClass(&no, &yes, d), model.OIPriceMarkup)
	holds(t, "class within both ranges", oiClass(&no, &no, d), model.OIMixed)
	absent(t, "class without a native range", oiClass(nil, &yes, d))
	absent(t, "class without a USD range", oiClass(&no, nil, d))
}

func TestPort_test_position_majority_rule_uses_exact_dollar_terms_not_rounded_display_share(t *testing.T) {
	yes := true
	for position, want := range map[string]string{"0.5000000000000000000000000000000000000001": model.OIRealNative, "0.5": model.OIMixed} {
		d := model.OIDecomposition{
			Position: model.Ptr(pydec.MustParse(position)), Markup: model.Ptr(pydec.MustParse("0.5")),
			Interaction: model.Ptr(model.Zero()), PositionShare: model.Ptr(0.5),
		}
		holds(t, position, oiClass(&yes, &yes, d), want)
	}
}

func TestPort_test_a_change_beyond_the_history_range_is_classified_with_its_decomposition(t *testing.T) {
	s := OIStats(defaults(t), observed("A"), usual("A"), hours4)
	near(t, "native change", s.NativeChange, 0.08, 1e-12)
	near(t, "USD change", s.USDChange, 0.08, 1e-12)
	holds(t, "native position", s.NativeVersusNormal, model.Above)
	holds(t, "USD beyond", s.USDBeyond, true)
	near(t, "position share", s.Decomposition.PositionShare, 1, 1e-12)
	holds(t, "class", s.Class, model.OIRealNative)
	same(t, "ready", s.ClassificationReady, true)
	same(t, "requested", s.RequestedWindowS, 14400)
	same(t, "observed", s.ObservedWindowS, 14400)
}

func TestPort_test_a_missing_usd_value_leaves_the_decomposition_and_the_class_unavailable(t *testing.T) {
	e := observed("A")
	e.USDStart, e.USDEnd = nil, nil
	s := OIStats(defaults(t), e, usual("A"), hours4)
	near(t, "native change", s.NativeChange, 0.08, 1e-12)
	absent(t, "USD change", s.USDChange)
	holds(t, "reason", s.USDReason, model.Incomplete)
	same(t, "decomposition", s.Decomposition.Reason, model.Incomplete)
	absent(t, "class", s.Class)
	same(t, "ready", s.ClassificationReady, false)
}

func TestPort_test_the_own_mark_of_the_end_observation_prices_a_zero_native_end(t *testing.T) {
	e := observed("A")
	e.NativeEnd, e.USDEnd, e.EndMark = model.Ptr(0.0), model.Ptr(0.0), model.Ptr(11.0)
	s := OIStats(defaults(t), e, usual("A"), hours4)
	holds(t, "native change", s.NativeChange, -1)
	amount(t, "position", s.Decomposition.Position, "-1000")
}

func TestPort_test_an_endpoint_without_a_positive_start_and_a_native_end_has_no_stats(t *testing.T) {
	for name, change := range map[string]func(*model.OIEndpoint){
		"zero start":        func(e *model.OIEndpoint) { e.NativeStart = model.Ptr(0.0) },
		"no start":          func(e *model.OIEndpoint) { e.NativeStart = nil },
		"negative end":      func(e *model.OIEndpoint) { e.NativeEnd = model.Ptr(-1.0) },
		"no end":            func(e *model.OIEndpoint) { e.NativeEnd = nil },
		"no time of start":  func(e *model.OIEndpoint) { e.StartObservedAt = nil },
		"no time of an end": func(e *model.OIEndpoint) { e.EndObservedAt = nil },
	} {
		e := observed("A")
		change(&e)
		if OIStats(defaults(t), e, usual("A"), hours4) != nil {
			t.Errorf("%s: got stats", name)
		}
	}
}

func TestPort_test_a_history_must_reach_back_the_minimum_days_and_its_window_ends_must_span_them(t *testing.T) {
	short := usual("A")
	short.FirstObservation = model.Ptr(cutoff.Add(-7*model.Day + time.Hour))
	if native, usd := OINormalRanges(defaults(t), short, hours4); native != nil || usd != nil {
		t.Error("a short history gave a range")
	}
	narrow := usual("A")
	narrow.NativeFirstEnd, narrow.NativeLastEnd = model.Ptr(cutoff.Add(-3*model.Day)), model.Ptr(cutoff.Add(-3*model.Day+2*time.Hour))
	if native, usd := OINormalRanges(defaults(t), narrow, hours4); native != nil || usd == nil || *usd != (model.Range{Low: -0.04, High: 0.05}) {
		t.Errorf("narrow window ends: %v %v", native, usd)
	}
	enough := usual("A")
	enough.NativeFirstEnd = model.Ptr(cutoff.Add(-7 * model.Day))
	if native, _ := OINormalRanges(defaults(t), enough, hours4); native == nil || *native != (model.Range{Low: -0.03, High: 0.035}) {
		t.Errorf("window ends that span the days: %v", native)
	}
}

func TestPort_test_the_composite_carries_the_venues_of_its_cohort_in_the_order_of_the_token(t *testing.T) {
	composite := observed(model.Composite)
	composite.Cohort = "binance:perp:T,okx:perp:T"
	in := Input{Params: defaults(t), Evidence: model.Evidence{OI: model.OIEvidence{Endpoints: []model.OIEndpoint{composite}}}}
	sync := in.SynchronizedOI(model.W4H, hours4, []model.Instrument{perp("okx"), perp("bybit"), perp("binance")})
	if sync == nil || !slices.Equal(sync.Venues, []string{"okx", "binance"}) {
		t.Errorf("composite: %v", sync)
	}
	if in.SynchronizedOI(model.W24H, hours4, nil) != nil {
		t.Error("a window without a record has a composite")
	}
}

func TestPort_test_an_instrument_without_a_record_has_an_incomplete_venue_and_no_composite(t *testing.T) {
	d := derived(t, Input{Snapshot: model.Snapshot{Instruments: []model.Instrument{perp("binance"), perp("binance")}}}, model.W4H)
	if d.Synchronized != nil {
		t.Error("got a composite")
	}
	same(t, "venues", len(d.PerVenue), 1)
	same(t, "reason", d.PerVenue[0].Reason, model.Incomplete)
	absent(t, "basis", d.PerVenue[0].BasisBps)
}

func TestPort_test_t6_funding_normalization_no_market_average(t *testing.T) {
	in := Input{Snapshot: model.Snapshot{Instruments: []model.Instrument{perp("X"), perp("Y"), perp("Z")}}}
	for i, rate := range []float64{0.0001, 0.0001, 0.00016} {
		in.Evidence.Funding.Venues = append(in.Evidence.Funding.Venues, model.FundingVenue{
			Window: model.Event, InstrumentID: in.Snapshot.Instruments[i].InstrumentID, SettledEq: &rate,
		})
	}
	d := derived(t, in, model.Event)
	for i, want := range []string{"0.0001", "0.0001", "0.00016"} {
		amount(t, "8h rate", d.PerVenue[i].Funding8h, want)
		same(t, "kind", d.PerVenue[i].Funding8hKind, model.FundingSettled)
	}
	amount(t, "dispersion", d.FundingDispersion8h, "0.00006")
}

func TestPort_test_raw_funding_dispersion_fragmentation_needs_independent_complete_path(t *testing.T) {
	last := cutoff.Add(-hours4)
	input := func() Input {
		in := Input{Params: defaults(t), Snapshot: model.Snapshot{Instruments: []model.Instrument{perp("P"), perp("Q")}}}
		in.Evidence.Funding.Dispersion = []model.FundingDispersion{
			{Window: model.Event, HistoryFirst: &days30, HistoryLast: &last, NormalLow: model.Ptr(0.0), NormalHigh: model.Ptr(0.0)},
		}
		for id, rate := range map[string]float64{"P:perp:T": 0.0001, "Q:perp:T": 0.01} {
			in.Evidence.Funding.Venues = append(in.Evidence.Funding.Venues, model.FundingVenue{Window: model.Event, InstrumentID: id, EstimateEq: &rate})
			in.Evidence.Funding.Confirmations = append(in.Evidence.Funding.Confirmations, model.FundingConfirmation{InstrumentID: id, Rate8h: &rate})
			in.Evidence.Flow.Perp = append(in.Evidence.Flow.Perp, model.FlowWindow{Window: model.W15M, Venue: id, BoundaryOK: true})
		}
		return in
	}
	for name, c := range map[string]struct {
		change func(*Input)
		want   bool
	}{
		"confirmed":        {func(*Input) {}, true},
		"one confirmation": {func(in *Input) { in.Evidence.Funding.Confirmations = in.Evidence.Funding.Confirmations[:1] }, false},
		"no confirmed spread": {func(in *Input) {
			in.Evidence.Funding.Confirmations[0].Rate8h = in.Evidence.Funding.Confirmations[1].Rate8h
		}, false},
		"incomplete flow": {func(in *Input) { in.Evidence.Flow.Perp[0].Incomplete = 1 }, false},
		"no flow":         {func(in *Input) { in.Evidence.Flow.Perp = nil }, false},
	} {
		in := input()
		c.change(&in)
		path, normal := paths(t, in, model.Event, nil, derived(t, in, model.Event))
		holds(t, name+" beyond", normal.Beyond, true)
		same(t, name, path.FundingPathValidated, c.want)
	}
}

func TestPort_test_actual_truth_keeps_liquidation_sides_independent_when_fx_missing(t *testing.T) {
	instrument := perp("binance")
	instrument.LiqCoverage = model.LiquidationsComplete
	for _, long := range []bool{true, false} {
		row := model.LiquidationWindow{
			Window: model.W4H, InstrumentID: instrument.InstrumentID, Observations: 3,
			LongCount: 2, LongUSD: model.Ptr(300.0), LongUSDMissing: 1, LongNative: model.Ptr(5.0),
			ShortCount: 1, ShortUSD: model.Ptr(700.0), ShortNative: model.Ptr(7.0),
		}
		if !long {
			row.LongCount, row.ShortCount = row.ShortCount, row.LongCount
			row.LongUSD, row.ShortUSD = row.ShortUSD, row.LongUSD
			row.LongUSDMissing, row.ShortUSDMissing = row.ShortUSDMissing, row.LongUSDMissing
			row.LongNative, row.ShortNative = row.ShortNative, row.LongNative
		}
		in := Input{Snapshot: model.Snapshot{
			Instruments: []model.Instrument{instrument}, CaptureMetadata: captured(cutoff.Add(-hours4), "2026-10-16T12:00:00Z", instrument.InstrumentID),
		}}
		in.Evidence.Funding.Liquidations = []model.LiquidationWindow{row}
		d := derived(t, in, model.W4H)
		v, totals := d.PerVenue[0], d.Liquidations
		type side struct {
			usd, native, total *model.Dec
			reason, totalled   *string
		}
		missing := side{v.LiqLongUSD, v.LiqLongNative, totals.Complete.Long, v.LiqLongUSDReason, totals.CompleteReasons.Long}
		other := side{v.LiqShortUSD, v.LiqShortNative, totals.Complete.Short, v.LiqShortUSDReason, totals.CompleteReasons.Short}
		if !long {
			missing, other = other, missing
		}
		same(t, "coverage", v.LiqCoverage, model.LiquidationsComplete)
		absent(t, "missing USD", missing.usd)
		holds(t, "missing reason", missing.reason, model.Incomplete)
		amount(t, "missing native", missing.native, "5")
		absent(t, "missing total", missing.total)
		holds(t, "missing total reason", missing.totalled, model.Incomplete)
		amount(t, "other USD", other.usd, "700")
		absent(t, "other reason", other.reason)
		amount(t, "other total", other.total, "700")
	}
}

func TestPort_test_complete_liquidation_total_requires_whole_window_capture_not_recent_connection(t *testing.T) {
	run := func(from time.Time, rows ...model.LiquidationWindow) model.Derivatives {
		in := Input{Snapshot: model.Snapshot{
			Instruments: []model.Instrument{perp("bybit")}, CaptureMetadata: captured(from.Format(time.RFC3339), cutoff.Format(time.RFC3339), "bybit:perp:T"),
		}}
		in.Evidence.Funding.Liquidations = rows
		return derived(t, in, model.Event)
	}
	start := cutoff.Add(-hours4)
	short := model.LiquidationWindow{Window: model.Event, InstrumentID: "bybit:perp:T", Observations: 1, ShortCount: 1, ShortUSD: model.Ptr(100.0)}
	partial := run(cutoff.Add(-5*time.Minute), short)
	same(t, "source coverage", partial.PerVenue[0].LiqSourceCoverage, model.LiquidationsComplete)
	same(t, "coverage", partial.PerVenue[0].LiqCoverage, model.LiquidationsUnknown)
	absent(t, "partial total", partial.Liquidations.Complete.Short)
	complete := run(start, short)
	same(t, "coverage", complete.PerVenue[0].LiqCoverage, model.LiquidationsComplete)
	amount(t, "complete total", complete.Liquidations.Complete.Short, "100")
	empty := run(start)
	amount(t, "empty long", empty.Liquidations.Complete.Long, "0")
	amount(t, "empty short", empty.Liquidations.Complete.Short, "0")
	late := run(start.Add(time.Second))
	absent(t, "late long", late.Liquidations.Complete.Long)
	absent(t, "late short", late.Liquidations.Complete.Short)
}

func TestDerivativesTruth_reports_a_broken_watermark(t *testing.T) {
	for _, metadata := range []record.Record{
		captured("soon", "2026-10-16T12:00:00Z", "bybit:perp:T"), captured("2026-10-01T00:00:00Z", "later", "bybit:perp:T"),
	} {
		in := Input{Params: defaults(t), Snapshot: model.Snapshot{Instruments: []model.Instrument{perp("bybit")}, CaptureMetadata: metadata}}
		if _, err := in.DerivativesTruth(model.W4H, cutoff.Add(-hours4), cutoff); err == nil {
			t.Error("a broken watermark was accepted")
		}
	}
	blank := Input{Snapshot: model.Snapshot{Instruments: []model.Instrument{perp("bybit")}, CaptureMetadata: captured("", "", "bybit:perp:T")}}
	same(t, "blank watermark", derived(t, blank, model.W4H).PerVenue[0].LiqCapture.Complete, false)
}

func TestPort_test_missing_oi_does_not_drop_independent_funding_and_liquidation_observations(t *testing.T) {
	id, before := "binance:perp:T", cutoff.Add(-hours4)
	in := Input{Snapshot: model.Snapshot{Instruments: []model.Instrument{perp("binance")}}}
	in.Evidence.Funding.Venues = []model.FundingVenue{{
		Window: model.W4H, InstrumentID: id, SettledRate: model.Ptr(model.Zero()), SettledEq: model.Ptr(0.0), StartAt: &before,
	}}
	in.Evidence.Funding.Liquidations = []model.LiquidationWindow{{
		Window: model.W4H, InstrumentID: id, Observations: 1, ShortCount: 1, ShortUSD: model.Ptr(700.01), ShortNative: model.Ptr(7.0),
	}}
	d := derived(t, in, model.W4H)
	if d.Synchronized != nil {
		t.Error("got a composite")
	}
	v := d.PerVenue[0]
	if v.OIChange != nil || v.OIUnavailable == nil {
		t.Fatal("got a change of open interest")
	}
	same(t, "reason", v.Reason, model.Incomplete)
	amount(t, "settled rate", v.FundingSettled, "0")
	same(t, "start of funding", v.FundingStartAt.Value.Equal(before), true)
	amount(t, "short USD", v.LiqShortUSD, "700.01")
	amount(t, "short native", v.LiqShortNative, "7")
	same(t, "short count", v.LiqShortCount, 1)
}

func TestPort_test_incremental_share(t *testing.T) {
	run := func(spotNow, spotBefore, perpNow, perpBefore *float64) model.Derivatives {
		return derived(t, Input{Evidence: model.Evidence{Volume: model.VolumeEvidence{
			Instruments: []string{"A:perp:T", "A:spot:T"},
			Windows: []model.WindowVolume{
				{Window: model.W4H, InstrumentID: "A:spot:T", CurrentUSD: spotNow, PreviousUSD: spotBefore},
				{Window: model.W4H, InstrumentID: "A:perp:T", CurrentUSD: perpNow, PreviousUSD: perpBefore},
			},
		}}}, model.W4H)
	}
	usd := func(v float64) *float64 { return &v }
	grown := run(usd(1000), usd(400), usd(300), usd(100))
	near(t, "spot", grown.IncrementalShare.Spot, 0.75, 1e-12)
	near(t, "perp", grown.IncrementalShare.Perp, 0.25, 1e-12)
	same(t, "increment", grown.IncrementalShare.IncrementUSD, model.MarketIncrement{Spot: 600, Perp: 200})
	same(t, "complete", grown.IncrementalCoverage.Spot.Complete, true)
	shrank := run(usd(1000), usd(400), usd(100), usd(400))
	holds(t, "shrunk perp", shrank.IncrementalShare.Perp, 0)
	holds(t, "remaining spot", shrank.IncrementalShare.Spot, 1)
	if run(usd(5), usd(5), usd(5), usd(9)).IncrementalShare != nil {
		t.Error("no growth has a share")
	}
	unknown := run(usd(1000), nil, usd(300), usd(100))
	if unknown.IncrementalShare != nil {
		t.Error("an unknown volume has a share")
	}
	same(t, "spot complete", unknown.IncrementalCoverage.Spot.Complete, false)
	holds(t, "spot reason", unknown.IncrementalCoverage.Spot.Reason, model.Incomplete)
	same(t, "perp complete", unknown.IncrementalCoverage.Perp.Complete, true)
}

func TestPort_test_raw_large_ticket_minority_and_rising_sell_share(t *testing.T) {
	rows := func(small float64, soldBefore float64) []model.FlowWindow {
		var found []model.FlowWindow
		for _, venue := range []string{"A", "B"} {
			now := measured(traded{venue, 2, 0, 1})
			now.BuyUSD, now.SellUSD, now.LargeBuy, now.LargeSell = 300+small, 100+small, 300, 100
			before := now
			before.Previous, before.LargeSell = true, soldBefore
			found = append(found, now, before)
		}
		return found
	}
	profile := func(flows []model.FlowWindow) *model.SizeProfile {
		in := Input{Params: defaults(t), Evidence: model.Evidence{Flow: model.FlowEvidence{Spot: flows}}}
		for _, venue := range []string{"A", "B"} {
			in.Snapshot.Semantics = append(in.Snapshot.Semantics, model.Semantic{Venue: venue, TradeAggregation: "TAKER"})
		}
		graph, err := in.SpotWindows(cutoff.Add(-hours4), cutoff)
		if err != nil {
			t.Fatal(err)
		}
		spot, _ := graph.Spots.Get(model.W4H)
		return spot.SizeProfile
	}
	p := profile(rows(0, 50))
	holds(t, "buy majority", p.LargeBuyMajority, true)
	holds(t, "buy share", p.LargeBuyShare, 0.75)
	holds(t, "minority", p.LargeMinority, false)
	holds(t, "rising", p.SellShareRising, true)
	p = profile(rows(1000, 200))
	holds(t, "minority", p.LargeMinority, true)
	holds(t, "rising", p.SellShareRising, false)
	unpriced := rows(0, 50)
	unpriced[1].Missing = model.MissingSizeBuckets
	p = profile(unpriced)
	amount(t, "large sells", &p.LargeSellNotional, "200")
	absent(t, "rising without a rate before the window", p.SellShareRising)
}
