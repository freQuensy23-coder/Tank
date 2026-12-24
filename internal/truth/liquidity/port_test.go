package liquidity

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const unusable = -1

type exit struct {
	name   string
	minute int
	none   bool
}

func after(name string, minute int) exit { return exit{name: name, minute: minute} }

func idOf(name string) string {
	if name == "A" || name == "B" {
		return name + ":spot:T"
	}
	return name + ":perp_linear:T"
}

func sequenceOf(exits []exit, names ...string) (string, []model.FirstExit) {
	var instruments []model.Instrument
	for _, name := range names {
		market := model.MarketPerp
		if strings.Contains(idOf(name), ":spot:") {
			market = model.MarketSpot
		}
		instruments = append(instruments, model.Instrument{InstrumentID: idOf(name), TokenID: "T", Venue: name, Market: market})
	}
	var bars []model.LeadLagBars
	for _, e := range exits {
		row := model.LeadLagBars{InstrumentID: idOf(e.name), Bars: 10, Usable: e.minute != unusable}
		if row.Usable && !e.none {
			row.FirstExitAt = model.Ptr(end.Add(time.Duration(e.minute) * time.Minute))
		}
		bars = append(bars, row)
	}
	return Sequence(instruments, bars)
}

func first(venue, market string, minute int) model.FirstExit {
	return model.FirstExit{Venue: venue, Market: market, First: end.Add(time.Duration(minute) * time.Minute)}
}

func TestPort_test_the_market_whose_first_bar_left_the_range_a_minute_or_more_earlier_leads(t *testing.T) {
	mover, order := sequenceOf([]exit{after("A", 0), after("B", 3), after("P", 2), after("Q", 5)}, "A", "B", "P", "Q")
	want := []model.FirstExit{first("A", "SPOT", 0), first("B", "SPOT", 3), first("P", "PERP", 2), first("Q", "PERP", 5)}
	if mover != "SPOT" || !slices.Equal(order, want) {
		t.Errorf("%s %v", mover, order)
	}
	for _, c := range []struct {
		exits []exit
		want  string
	}{
		{[]exit{after("A", 4), after("B", 6), after("P", 2), after("Q", 5)}, "PERP"},
		{[]exit{after("A", 3), after("P", 3)}, "SIMULTANEOUS"},
		{[]exit{after("A", 0), after("P", 1)}, "SPOT"},
		{[]exit{after("A", 1), after("P", 0)}, "PERP"},
	} {
		if mover, _ := sequenceOf(c.exits, "A", "B", "P", "Q"); mover != c.want {
			t.Errorf("%v: %s, want %s", c.exits, mover, c.want)
		}
	}
}

func TestPort_test_lead_lag_is_unknown_when_a_series_is_unusable_or_a_market_has_no_bars_or_nothing_left_the_range(t *testing.T) {
	for _, c := range []struct {
		exits []exit
		names []string
		want  []model.FirstExit
	}{
		{
			[]exit{after("A", 0), after("B", unusable), after("P", 2)},
			[]string{"A", "B", "P"},
			[]model.FirstExit{first("A", "SPOT", 0), first("P", "PERP", 2)},
		},
		{[]exit{{name: "A", none: true}, {name: "P", none: true}}, []string{"A", "P"}, nil},
		{[]exit{after("A", 0), after("B", 2)}, []string{"A", "B"}, []model.FirstExit{first("A", "SPOT", 0), first("B", "SPOT", 2)}},
		{nil, []string{"A", "P"}, nil},
	} {
		if mover, order := sequenceOf(c.exits, c.names...); mover != model.MoverUnknown || !slices.Equal(order, c.want) {
			t.Errorf("%v: %s %v", c.exits, mover, order)
		}
	}
}

func TestPort_test_lead_lag_reads_only_the_instruments_of_the_registry(t *testing.T) {
	mover, order := sequenceOf([]exit{after("A", 0), after("P", 5)}, "A")
	if mover != model.MoverUnknown || !slices.Equal(order, []model.FirstExit{first("A", "SPOT", 0)}) {
		t.Errorf("%s %v", mover, order)
	}
}
