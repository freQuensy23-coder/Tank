package statements

import (
	"strings"
	"testing"

	"golang.org/x/sync/errgroup"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

func TestAStatementTakesExactlyItsParameters(t *testing.T) {
	_, _, err := marketStatement("ticker_volumes", values{"cutoff": 1})
	want := "ticker_volumes takes ['assembled', 'cutoff', 'iids', 'near_s'], not ['cutoff']"
	if err == nil || err.Error() != want || fault.KindOf(err) != "TypeError" {
		t.Errorf("%v", err)
	}
	_, err = supply[model.SupplyPool](testkit.Context(t), nil, "supply_lending", values{"token_id": "T"})
	want = "supply_lending takes ['cutoff', 'token_id'], not ['token_id']"
	if err == nil || err.Error() != want {
		t.Errorf("%v", err)
	}
}

func TestResultRowsAreDecodedStrictly(t *testing.T) {
	d := newDecoder[model.LeadLagBars]("lead_lag")
	for line, want := range map[string]string{
		`{"instrument_id":"A","bars":1,"usable":1}`:                        "lead_lag: columns ['bars', 'instrument_id', 'usable'] are not the fields ['bars', 'first_exit_at', 'instrument_id', 'usable']",
		`{"instrument_id":null,"bars":1,"usable":1,"first_exit_at":null}`:  "lead_lag.instrument_id is NULL",
		`{"instrument_id":"A","bars":1.5,"usable":1,"first_exit_at":null}`: "lead_lag.bars cannot be 1.5",
		`{"instrument_id":"A","bars":1,"usable":3,"first_exit_at":null}`:   "lead_lag.usable cannot be 3",
		`{"instrument_id":"A","bars":1,"usable":1,"first_exit_at":"soon"}`: "lead_lag.first_exit_at cannot be \"soon\"",
	} {
		if _, err := d.row([]byte(line)); err == nil || err.Error() != want {
			t.Errorf("%s: %v", line, err)
		}
	}
	row, err := d.row([]byte(`{"instrument_id":"A","bars":1,"usable":1,"first_exit_at":"2026-12-20 12:00:00.500000"}`))
	if err != nil || !row.Usable || row.FirstExitAt.Nanosecond() != 5e8 {
		t.Errorf("%+v %v", row, err)
	}
}

func TestEveryStatementFileIsUsed(t *testing.T) {
	texts := statementTexts(t)
	if len(texts) != 24 {
		t.Errorf("%d statements, want 24", len(texts))
	}
	for text, name := range texts {
		if strings.Contains(text, "ts_exact") || strings.Contains(text, "mkt.") == strings.Contains(text, "tank.supply_obs") {
			t.Errorf("%s reads the wrong tables", name)
		}
	}
}

func TestAnUnknownDepthBandIsRefused(t *testing.T) {
	p, err := model.NewParams(map[string]any{"depth_band_pct": 3.0})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (Request{Params: p}).books(nil); err == nil || err.Error() != "Invalid threshold for the market calculation: depth_band_pct" {
		t.Errorf("%v", err)
	}
}

func TestAPanicBecomesAnError(t *testing.T) {
	var group errgroup.Group
	var target int
	run(&group, &target, func() (int, error) { panic("broken") })
	if err := group.Wait(); err == nil || !strings.HasPrefix(err.Error(), "panic in a market statement: broken") {
		t.Errorf("%v", err)
	}
}

func TestATokenWithoutInstrumentsAsksNothing(t *testing.T) {
	market := &fakeMarket{answer: func(sent) []any { return nil }}
	r, ctx := reader(t, market), testkit.Context(t)
	windows := model.FixedWindows()
	_, volume := r.Volume(ctx, Request{}, windows)
	_, oi := r.OI(ctx, Request{}, OIOptions{Windows: windows, History: true})
	_, funding := r.Funding(ctx, Request{}, FundingOptions{Windows: windows, State: true})
	_, flow := r.Flow(ctx, Request{}, FlowOptions{Windows: windows, Flips: windows})
	_, liquidity := r.Liquidity(ctx, Request{}, LiquidityOptions{Windows: windows, State: true})
	_, series := r.Series(ctx, Request{}, SeriesOptions{Tickers: true, Health: true, LeadLag: true})
	for _, err := range []error{volume, oi, funding, flow, liquidity, series} {
		if err != nil {
			t.Error(err)
		}
	}
	if len(market.calls) != 0 {
		t.Errorf("sent %v", market.calls)
	}
}
