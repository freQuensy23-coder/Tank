package render

import (
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/truth/condition"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
	"github.com/freQuensy23-coder/Tank/internal/truth/relative"
)

var noon = time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)

func scope(window string, length time.Duration, token string, moved relative.Window) Scope {
	return Scope{
		WindowState: condition.WindowState{Window: model.Window{Name: window, Length: length}, Start: noon.Add(-length)},
		End:         noon, TokenID: token, MoveClass: condition.Unknown,
		Relative: relative.Relative{Windows: model.Ordered[relative.Window]{}.Set(window, moved)},
	}
}

func dec(t *testing.T, text string) *model.Dec {
	t.Helper()
	parsed, err := pydec.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	return &parsed
}

func textOf(t *testing.T, s Scope, metric string) string {
	t.Helper()
	facts, err := Facts(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range facts {
		if f.Metric == metric {
			return f.Text
		}
	}
	t.Fatalf("no fact %s", metric)
	return ""
}

func begins(t *testing.T, got, want string) {
	t.Helper()
	if !strings.HasPrefix(got, want) {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}

func TestPort_test_decisive_facts_print_ranges_as_percents_and_singular_venues(t *testing.T) {
	s := scope(model.W15M, 15*time.Minute, "t:T", relative.Window{
		Return: model.Ptr(0.0051), Measure: model.Ptr("R_BTC_ADJ"), NormalRange: &relative.Bounds{-0.0040379591952467205, 0.00423267670536415},
	})
	s.Relative.ReferenceVenue = model.Ptr("binance:spot:T")
	s.Relative.ReferenceCoverage = model.Ordered[relative.ReferenceCoverage]{}.Set("binance:spot:T", relative.ReferenceCoverage{Complete: true})
	s.Spot = model.Spot{Direction: model.Ptr("BUY"), Classification: "INSUFFICIENT_DATA", Coverage: model.SpotCoverage{Complete: 1}}
	s.Spot.CompositeMax.CVD = dec(t, "1")
	price := textOf(t, s, "relative.r_btc_adj")
	begins(t, price, "W15M BTC-adjusted price move +0.51%; normal range -0.40% to +0.42%.")
	if !strings.Contains(price, "1 complete trailing-24h reference venue]") {
		t.Fatal(price)
	}
	if flow := textOf(t, s, "spot.cvd"); !strings.Contains(flow, "; 1 complete venue.") {
		t.Fatal(flow)
	}
}

func TestPort_test_spot_flow_fact_prints_cvd_signed_rounded_with_token_ticker(t *testing.T) {
	flow := func(cvd, token string) string {
		s := scope(model.W4H, 4*time.Hour, token, relative.Window{})
		s.Spot = model.Spot{Direction: model.Ptr("BUY"), Classification: "CONCENTRATED", Coverage: model.SpotCoverage{Complete: 4}}
		s.Spot.CompositeMax.CVD = dec(t, cvd)
		return textOf(t, s, "spot.cvd")
	}
	begins(t, flow("506057.71628000", "aerodrome-finance:AERO"), "W4H spot flow BUY: CVD +506,057.72 AERO, CONCENTRATED; 4 complete venues.")
	begins(t, flow("-91144.20000000", "bitcoin:BTC"), "W4H spot flow BUY: CVD -91,144.20 BTC,")
	begins(t, flow("-0.003410000", "bitcoin:BTC"), "W4H spot flow BUY: CVD -0.00341 BTC,")
}

func TestPort_test_oi_fact_reports_venue_decomposition_when_synchronized_class_unavailable(t *testing.T) {
	missing := model.OIDecomposition{Reason: "INCOMPLETE", Detail: "SYNCHRONIZED_MARK_OR_QUOTE_RATE_UNAVAILABLE"}
	s := scope(model.W4H, 4*time.Hour, "t:T", relative.Window{})
	joint := &model.OIChange{
		Venues: []string{"binance", "bybit"}, NativeChange: model.Ptr(0.0817617184994776), NativeVersusNormal: model.Ptr("ABOVE"), Decomposition: missing,
	}
	s.Derivatives = model.Derivatives{Synchronized: joint, PerVenue: []model.VenueDerivatives{
		{Venue: "binance", InstrumentID: "binance:perp_linear:TUSDT", OIChange: &model.OIChange{
			Class: model.Ptr("REAL_NATIVE"), NativeChange: model.Ptr(0.10368876317629552),
			Decomposition: model.OIDecomposition{
				PositionShare: model.Ptr(0.5734307024859249), Markup: dec(t, "6530100.97923516"), Position: dec(t, "9688529.5111"),
			},
		}},
		{Venue: "bybit", InstrumentID: "bybit:perp_linear:TUSDT", OIChange: &model.OIChange{NativeChange: model.Ptr(0.0338), Decomposition: missing}},
	}}
	begins(t, textOf(t, s, "derivatives.oi_native_chg_pct"), "W4H synchronized native OI +8.18%, ABOVE; class unavailable (SYNCHRONIZED_MARK_OR_QUOTE_RATE_UNAVAILABLE); "+
		"by venue: binance REAL_NATIVE (native +10.37%, position share 57.3%, price-markup component +6,530,101 USD).")
	joint.Class = model.Ptr("MIXED")
	begins(t, textOf(t, s, "derivatives.oi_native_chg_pct"), "W4H synchronized native OI +8.18%, ABOVE; class MIXED.")
}
