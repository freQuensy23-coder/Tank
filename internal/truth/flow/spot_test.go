package flow

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

var cutoff = time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)

func defaults(t *testing.T) model.Params {
	t.Helper()
	p, err := model.NewParams(nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func same[T comparable](t *testing.T, name string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %v, want %v", name, got, want)
	}
}

func holds[T comparable](t *testing.T, name string, got *T, want T) {
	t.Helper()
	if got == nil {
		t.Errorf("%s: got nothing, want %v", name, want)
		return
	}
	same(t, name, *got, want)
}

func absent[T any](t *testing.T, name string, got *T) {
	t.Helper()
	if got != nil {
		t.Errorf("%s: got %v, want nothing", name, *got)
	}
}

func near(t *testing.T, name string, got *float64, want, tolerance float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > tolerance {
		t.Errorf("%s: got %v, want %v", name, got, want)
	}
}

func amount(t *testing.T, name string, got *model.Dec, want string) {
	t.Helper()
	if got == nil || got.Cmp(pydec.MustParse(want)) != 0 {
		t.Errorf("%s: got %v, want %s", name, got, want)
	}
}

type traded struct {
	venue               string
	volume, cvd, square float64
}

func measured(v traded) model.FlowWindow {
	return model.FlowWindow{
		Window: model.W4H, Venue: v.venue, Expected: 1, Minutes: 1, BoundaryOK: true,
		Buy: (v.volume + v.cvd) / 2, Sell: (v.volume - v.cvd) / 2, SumSq: v.square,
	}
}

func unmeasured(venue string) model.FlowWindow {
	return model.FlowWindow{Window: model.W4H, Venue: venue, Expected: 1, BoundaryOK: true}
}

func spotOf(t *testing.T, tickers map[string]*model.Dec, rows ...model.FlowWindow) model.Spot {
	t.Helper()
	spot, err := SpotTruth(defaults(t), rows, tickers, cutoff.Add(-time.Minute), cutoff)
	if err != nil {
		t.Fatal(err)
	}
	return spot
}

func flowCase(t *testing.T, venues ...traded) model.Spot {
	t.Helper()
	rows := make([]model.FlowWindow, len(venues))
	for i, v := range venues {
		rows[i] = measured(v)
	}
	return spotOf(t, nil, rows...)
}

func daily(volumes map[string]string) map[string]*model.Dec {
	found := map[string]*model.Dec{}
	for venue, volume := range volumes {
		found[venue] = model.Ptr(pydec.MustParse(volume))
	}
	return found
}

func TestSpotTruth_covered_share(t *testing.T) {
	flowing := func(venue string, volume float64) model.FlowWindow { return measured(traded{venue, volume, 0, 1}) }
	no, yes := false, true
	for _, c := range []struct {
		name     string
		rows     []model.FlowWindow
		tickers  map[string]string
		covered  *float64
		majority *bool
		class    string
	}{
		{"no venue at all", nil, nil, nil, nil, model.SpotInsufficient},
		{"nothing excluded", []model.FlowWindow{flowing("A", 2), flowing("B", 1)}, nil, model.Ptr(1.0), &yes, model.SpotBroad},
		{"zero volume beside a traded excluded venue", []model.FlowWindow{flowing("A", 0), flowing("B", 0), unmeasured("C")}, map[string]string{"C": "1440"}, model.Ptr(0.0), &no, model.SpotInsufficient},
		{"only excluded venues", []model.FlowWindow{unmeasured("C")}, map[string]string{"C": "1440"}, model.Ptr(0.0), &no, model.SpotInsufficient},
		{"only an excluded venue that did not trade", []model.FlowWindow{unmeasured("C")}, map[string]string{"C": "0"}, nil, nil, model.SpotInsufficient},
		{"excluded venue without a ticker", []model.FlowWindow{flowing("A", 2), flowing("B", 1), unmeasured("C")}, nil, nil, nil, model.SpotInsufficient},
		{"one of two excluded venues without a ticker", []model.FlowWindow{flowing("A", 2), flowing("B", 1), unmeasured("C"), unmeasured("D")}, map[string]string{"C": "1440"}, nil, nil, model.SpotInsufficient},
		{"three quarters", []model.FlowWindow{flowing("A", 2), flowing("B", 1), unmeasured("C")}, map[string]string{"C": "1440"}, model.Ptr(0.75), &yes, model.SpotBroad},
		{"two estimates are added", []model.FlowWindow{flowing("A", 4), flowing("B", 2), unmeasured("C"), unmeasured("D")}, map[string]string{"C": "1440", "D": "4320"}, model.Ptr(0.6), &yes, model.SpotBroad},
		{"exactly one half", []model.FlowWindow{flowing("A", 2), flowing("B", 1), unmeasured("C")}, map[string]string{"C": "4320"}, model.Ptr(0.5), &no, model.SpotInsufficient},
		{"a hair above one half", []model.FlowWindow{flowing("A", 2), flowing("B", 1), unmeasured("C")}, map[string]string{"C": "4319.999999999999999999999999999"}, model.Ptr(0.5), &yes, model.SpotBroad},
		{"one venue is too few", []model.FlowWindow{flowing("A", 3), unmeasured("C")}, map[string]string{"C": "1440"}, model.Ptr(0.75), &yes, model.SpotInsufficient},
	} {
		t.Run(c.name, func(t *testing.T) {
			spot := spotOf(t, daily(c.tickers), c.rows...)
			if c.covered == nil {
				absent(t, "covered share", spot.Coverage.CoveredShare)
				absent(t, "covered majority", spot.Coverage.ExactMajority)
			} else {
				holds(t, "covered share", spot.Coverage.CoveredShare, *c.covered)
				holds(t, "covered majority", spot.Coverage.ExactMajority, *c.majority)
				holds(t, "exact majority", spot.ExactMajority.Covered, *c.majority)
			}
			same(t, "classification", spot.Classification, c.class)
		})
	}
}

func TestPort_test_t3_broad_sell_small_venues_buying(t *testing.T) {
	s := flowCase(t, traded{"A", 600, -40, 1}, traded{"B", 250, -10, 1}, traded{"C", 100, 5, 1}, traded{"D", 25, 6, 1}, traded{"E", 25, 3, 1})
	amount(t, "cvd", s.CompositeMax.CVD, "-36")
	holds(t, "direction", s.Direction, model.DirectionSell)
	near(t, "buy share", s.CompositeMax.BuyShare, 0.482, 1e-12)
	holds(t, "positive share", s.Breadth.PositiveShare, 0.6)
	holds(t, "negative share", s.Breadth.NegativeShare, 0.4)
	holds(t, "weighted sell", s.WeightedBreadth.Sell, 0.85)
	holds(t, "top venue", s.Concentration.TopVolumeVenue, "A")
	near(t, "top contribution", s.Concentration.TopContribution, 0.8, 0.005)
	holds(t, "others", s.Concentration.OthersDirection, 0.625)
	same(t, "classification", s.Classification, model.SpotBroad)
}

func TestPort_test_t4_single_venue_spike(t *testing.T) {
	s := flowCase(t, traded{"A", 300, 60, 1}, traded{"B", 300, -2, 4}, traded{"C", 300, 1, 4}, traded{"D", 100, 0, 4})
	amount(t, "cvd", s.CompositeMax.CVD, "59")
	holds(t, "direction", s.Direction, model.DirectionBuy)
	near(t, "top contribution", s.Concentration.TopContribution, 0.98, 0.005)
	holds(t, "others", s.Concentration.OthersDirection, 0)
	same(t, "classification", s.Classification, model.SpotConcentrated)
}

func TestPort_test_decimal_significance_does_not_round_a_subthreshold_flow_into_buy(t *testing.T) {
	below := flowCase(t, traded{"A", 1, 1, 0.25000000000000006}, traded{"B", 1, 1, 0.25000000000000006})
	same(t, "neutral venues", below.Breadth.Neutral, 2)
	exact := flowCase(t, traded{"A", 1, 1, 0.25}, traded{"B", 1, 1, 0.25})
	same(t, "buying venues", exact.Breadth.Positive, 2)
}

func TestPort_test_exact_capital_majority_drives_distribution_without_rounded_display_rule(t *testing.T) {
	selling := func(buy, sell float64) model.Spot {
		row := func(venue string, buy, sell float64) model.FlowWindow {
			return model.FlowWindow{Venue: venue, BoundaryOK: true, Buy: buy, Sell: sell, SumSq: 1e-24}
		}
		return spotOf(t, nil, row("A", buy, sell), row("B", 0.15, 0.35), row("C", 0.275, 0.225), row("D", 0.275, 0.225))
	}
	tiny, half := selling(0.1500000000005, 0.3500000000005), selling(0.15, 0.35)
	near(t, "tiny sell share", tiny.WeightedBreadth.Sell, 0.5, 1e-6)
	holds(t, "half sell share", half.WeightedBreadth.Sell, 0.5)
	holds(t, "tiny majority", tiny.ExactMajority.Sell, true)
	holds(t, "half majority", half.ExactMajority.Sell, false)
	same(t, "tiny", tiny.Classification, model.SpotBroad)
	same(t, "half", half.Classification, model.SpotDivergent)
}

func TestSpotTruth_large_and_tiny_quantities_keep_every_digit(t *testing.T) {
	row := measured(traded{"A", 0, 0, 1})
	row.Buy, row.Sell = 1e20, 1e-20
	s := spotOf(t, nil, row)
	amount(t, "volume", s.CompositeMax.Volume, "100000000000000000000.00000000000000000001")
	amount(t, "cvd", s.CompositeMax.CVD, "99999999999999999999.99999999999999999999")
}

func TestPort_test_fractional_window_boundary_trades_need_continuity_proof_and_are_exact(t *testing.T) {
	start, end := cutoff.Add(17*time.Second), cutoff.Add(2*time.Minute+17*time.Second)
	rows := func(proven bool) []model.FlowWindow {
		var found []model.FlowWindow
		for _, venue := range []string{"A", "B"} {
			found = append(found, model.FlowWindow{
				Venue: venue, Expected: 1, Minutes: 1, BoundaryOK: proven, Buy: 8, Sell: 3, SumSq: 39,
				LeftPieces: []string{`{"buy_qty":"5","n_buy":1,"n_sell":0}`}, RightPieces: []string{`{"sell_qty":"2","n_buy":0,"n_sell":1}`},
			})
		}
		return found
	}
	unknown, err := SpotTruth(defaults(t), rows(false), nil, start, end)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "complete", unknown.Coverage.Complete, 0)
	absent(t, "cvd", unknown.CompositeMax.CVD)
	same(t, "excluded", len(unknown.Coverage.Excluded), 2)
	for _, e := range unknown.Coverage.Excluded {
		same(t, "detail", e.Detail, "BOUNDARY_AGGREGATE_UNAVAILABLE")
	}
	known, err := SpotTruth(defaults(t), rows(true), nil, start, end)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "complete", known.Coverage.Complete, 2)
	amount(t, "cvd", known.CompositeMax.CVD, "10")
	amount(t, "volume", known.CompositeMax.Volume, "22")
	for _, v := range known.Venues {
		same(t, "segments", len(v.BoundarySegments), 2)
		same(t, "trades", v.BoundarySegments[0].TradeCount, 1)
	}
}

func TestSpotTruth_reports_a_broken_boundary_piece(t *testing.T) {
	row := model.FlowWindow{Venue: "A", BoundaryOK: true, LeftPieces: []string{"{"}}
	start := cutoff.Add(17 * time.Second)
	if _, err := SpotTruth(defaults(t), []model.FlowWindow{row}, nil, start, cutoff.Add(time.Minute)); err == nil {
		t.Error("a broken piece was accepted")
	}
	row.Window = model.W4H
	for _, previous := range []bool{false, true} {
		row.Previous = previous
		sound := []model.FlowWindow{measured(traded{"A", 2, 0, 1}), measured(traded{"B", 2, 0, 1})}
		in := Input{Params: defaults(t), Evidence: model.Evidence{Flow: model.FlowEvidence{Spot: append(everyWindow(sound), row)}}}
		if _, err := in.SpotWindows(start.Add(-4*time.Hour), start); err == nil {
			t.Errorf("a broken piece was accepted, previous %v", previous)
		}
	}
}

func everyWindow(rows []model.FlowWindow) []model.FlowWindow {
	var found []model.FlowWindow
	for _, window := range []string{model.W15M, model.W1H, model.W4H, model.W24H, model.Event} {
		for _, row := range rows {
			row.Window = window
			found = append(found, row)
		}
	}
	return found
}

func TestTickerVolumes_takes_the_latest_ticker_of_a_venue(t *testing.T) {
	one, two := pydec.FromInt(1), pydec.FromInt(2)
	found := TickerVolumes([]model.TickerVolume{
		{InstrumentID: "A:spot:T", ObservedAt: cutoff, VolumeNative: &two},
		{InstrumentID: "A:spot:U", ObservedAt: cutoff.Add(-time.Minute), VolumeNative: &one},
		{InstrumentID: "B:spot:T", ObservedAt: cutoff},
	})
	amount(t, "A", found["A"], "2")
	absent(t, "B", found["B"])
}

func TestPrimaryWindow(t *testing.T) {
	for _, c := range []struct {
		anchored bool
		length   time.Duration
		want     string
	}{
		{true, 15 * time.Minute, model.Event}, {true, 24 * time.Hour, model.Event}, {true, 15*time.Minute - time.Second, model.W4H},
		{true, 24*time.Hour + time.Second, model.W4H}, {false, time.Hour, model.W4H},
	} {
		same(t, c.length.String(), PrimaryWindow(c.anchored, cutoff.Add(-c.length), cutoff), c.want)
	}
}

func held(volumes map[string]string) model.Spot {
	spot := model.Spot{}
	total := model.Zero()
	for venue, volume := range volumes {
		v := model.FlowVenue{Venue: venue, VolumeNative: pydec.MustParse(volume), CVD: model.Zero(), SumSqQty: pydec.FromInt(1)}
		spot.Venues, total = append(spot.Venues, v), pydec.Add(total, v.VolumeNative, venueDigits)
	}
	slices.SortFunc(spot.Venues, func(a, b model.FlowVenue) int {
		if a.Venue < b.Venue {
			return -1
		}
		return 1
	})
	spot.CompositeMax.Volume = &total
	return spot
}

func compared(t *testing.T, current, day map[string]string) (model.CohortComparison, bool) {
	t.Helper()
	spots := model.Ordered[model.Spot]{}.Set(model.W1H, held(current)).Set(model.W24H, held(day)).Set(model.W15M, held(map[string]string{"A": "1"}))
	compareCohorts(defaults(t), spots)
	comparison, _ := spots[0].Value.CohortComparisons.Get(model.W24H)
	consistent, _ := spots[0].Value.CohortConsistent.Get(model.W24H)
	return comparison, consistent
}

func TestPort_test_t5_pairwise_constant_cohort(t *testing.T) {
	comparison, consistent := compared(t,
		map[string]string{"binance": "500", "okx": "200", "kraken": "50", "bybit": "250"},
		map[string]string{"binance": "500", "okx": "200", "coinbase": "250", "kraken": "50"})
	if !slices.Equal(comparison.Cohort, []string{"binance", "kraken", "okx"}) {
		t.Errorf("cohort: %v", comparison.Cohort)
	}
	holds(t, "share", comparison.ShareOfMax, 0.75)
	same(t, "consistent", consistent, true)
}

func TestPort_test_cohort_majority_uses_exact_volume_not_rounded_share(t *testing.T) {
	for volume, want := range map[string]bool{"0.5000000000000000000000000000000000000001": true, "0.5": false} {
		comparison, consistent := compared(t, map[string]string{"A": volume, "B": "0.5", "C": "1"}, map[string]string{"A": "1", "B": "1"})
		holds(t, "share", comparison.ShareOfMax, 0.5)
		holds(t, "majority", comparison.ShareMajority, want)
		same(t, "consistent", consistent, want)
	}
}

func TestTopSignFlips(t *testing.T) {
	spot := model.Spot{Window: model.Event, Top: model.TopVenues{Venues: []string{"A"}}}
	flips := func(signs ...float64) []model.FlowFlip {
		found := []model.FlowFlip{{Window: model.W1H, Venue: "A"}}
		for k, sign := range signs {
			found = append(found, model.FlowFlip{Window: model.Event, K: int64(k), Venue: "A", BoundaryOK: true, Buy: 10 + 9*sign, Sell: 10 - 9*sign, SumSq: 1})
		}
		return found
	}
	holds(t, "alternating", TopSignFlips(defaults(t), flips(1, -1, 1), spot), true)
	holds(t, "one change", TopSignFlips(defaults(t), flips(1, 0, -1), spot), false)
	absent(t, "two steps", TopSignFlips(defaults(t), flips(1, -1), spot))
	broken := flips(1, -1, 1)
	broken[1].Incomplete = 1
	absent(t, "incomplete step", TopSignFlips(defaults(t), broken, spot))
}

func TestPort_test_raw_alternating_top_venue_signs_do_not_invent_second_path(t *testing.T) {
	var rows []model.FlowWindow
	var flips []model.FlowFlip
	for k := range int64(3) {
		for _, venue := range []string{"A", "B"} {
			buy, sell := 300.0, 15.0
			if (k == 1) == (venue == "A") {
				buy, sell = sell, buy
			}
			flips = append(flips, model.FlowFlip{Window: model.Event, K: k, Venue: venue, BoundaryOK: true, Buy: buy, Sell: sell, SumSq: 15})
		}
		flips = append(flips, model.FlowFlip{Window: model.Event, K: k, Venue: "C", BoundaryOK: true, Sell: 210, SumSq: 15})
	}
	for _, row := range []model.FlowWindow{{Venue: "A", Buy: 615, Sell: 330}, {Venue: "B", Buy: 330, Sell: 615}, {Venue: "C", Sell: 630}} {
		row.BoundaryOK, row.SumSq = true, 45
		rows = append(rows, row)
	}
	spot := spotOf(t, nil, rows...)
	spot.Window = model.Event
	same(t, "classification", spot.Classification, model.SpotDivergent)
	holds(t, "direction", spot.Direction, model.DirectionSell)
	same(t, "top venues", spot.Top.N, 2)
	holds(t, "flips", TopSignFlips(defaults(t), flips, spot), true)
	flips[0].Incomplete = 1
	absent(t, "flips with an incomplete step", TopSignFlips(defaults(t), flips, spot))
}

func TestPort_test_t9_disconnected_minutes_are_incomplete_and_exclude_the_venue(t *testing.T) {
	rows := []model.FlowWindow{
		{Venue: "A", Expected: 60, Minutes: 60, Incomplete: 4, BoundaryOK: true, Buy: 3360, Sell: 2240, SumSq: 56},
		{Venue: "B", Expected: 60, Minutes: 60, BoundaryOK: true, Buy: 2880, Sell: 1920, SumSq: 60},
		{Venue: "C", Expected: 60, Minutes: 60, BoundaryOK: true, Buy: 2160, Sell: 1440, SumSq: 60},
	}
	s := spotOf(t, nil, rows...)
	same(t, "excluded", len(s.Coverage.Excluded), 1)
	same(t, "excluded venue", s.Coverage.Excluded[0].Venue, "A")
	same(t, "reason", s.Coverage.Excluded[0].Reason, model.Incomplete)
	if !slices.Equal(s.VenueNames(), []string{"B", "C"}) {
		t.Errorf("venues: %v", s.VenueNames())
	}
	amount(t, "volume", s.CompositeMax.Volume, "8400")
}

func TestSpotTruth_without_rows_has_lists_and_no_nulls(t *testing.T) {
	s := spotOf(t, nil)
	if s.Venues == nil || s.Coverage.Excluded == nil || s.Top.Venues == nil || s.CompositeMax.Venues == nil {
		t.Error("an empty list is missing")
	}
}
