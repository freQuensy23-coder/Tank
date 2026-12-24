package render

import (
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/truth/condition"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
	"github.com/freQuensy23-coder/Tank/internal/truth/quality"
	"github.com/freQuensy23-coder/Tank/internal/truth/relative"
)

const (
	mostFacts = 3

	flowBars      = "mkt.flow_bars_1m"
	openInterest  = "mkt.oi_obs"
	klines        = "mkt.klines_1m"
	books         = "mkt.book_summaries"
	fundingRates  = "mkt.funding_obs"
	supplyContext = "mkt.supply_context"

	decimalReturn = "DECIMAL_RETURN"
	yes           = "BOOLEAN"

	fragmentationText = "Venue price gap exceeded both spreads for 15 minutes and was confirmed by independent public REST books."
)

type Scope struct {
	condition.WindowState
	End       time.Time
	TokenID   string
	Spot      model.Spot
	Relative  relative.Relative
	MoveClass string
}

type Fact struct {
	Metric   string    `json:"metric"`
	Value    any       `json:"value"`
	Unit     string    `json:"unit"`
	Window   string    `json:"window"`
	Start    time.Time `json:"start"`
	Cutoff   time.Time `json:"cutoff"`
	Text     string    `json:"text"`
	Evidence []any     `json:"evidence"`
	Coverage any       `json:"coverage"`
}

func (s Scope) fact(metric string, value any, unit, text string, coverage any, evidence []any) Fact {
	return Fact{
		Metric: metric, Value: value, Unit: unit, Window: s.Name, Start: s.Start, Cutoff: s.End, Text: text,
		Evidence: append([]any{}, evidence...), Coverage: coverage,
	}
}

func (s Scope) proof(collection, field string, sources []string) []any {
	list := make([]any, len(sources))
	for i, source := range sources {
		list[i] = record.Object{
			{Key: "collection", Value: collection}, {Key: field, Value: source}, {Key: "start", Value: s.Start}, {Key: "cutoff", Value: s.End},
		}
	}
	return list
}

func Facts(s Scope) ([]Fact, error) {
	var facts []Fact
	for _, found := range []*Fact{s.flow(), s.interest(), s.price()} {
		if found != nil {
			facts = append(facts, *found)
		}
	}
	if found := s.leading(); found != nil {
		facts = append([]Fact{*found}, facts...)
	}
	switch s.MoveClass {
	case condition.ShortSqueeze, condition.PerpLedChase, condition.FakeOI:
		slices.SortStableFunc(facts, func(a, b Fact) int { return kind(a) - kind(b) })
	}
	facts = facts[:min(len(facts), mostFacts)]
	for i := range facts {
		text, err := CanonicalText(facts[i])
		if err != nil {
			return nil, err
		}
		facts[i].Text = text
	}
	return facts, nil
}

func kind(f Fact) int {
	switch {
	case strings.HasPrefix(f.Metric, "derivatives"):
		return 0
	case strings.HasPrefix(f.Metric, "relative"):
		return 1
	}
	return 2
}

func (s Scope) leading() *Fact {
	switch s.MoveClass {
	case condition.LiquidityVacuum, condition.SellSideAbsorption, condition.SpotAbsorption:
		return s.depth()
	case condition.MarketFragmentation:
		return s.fragmentation()
	case condition.ShortSqueeze:
		return s.funding()
	case condition.Distribution:
		return s.inventory()
	}
	return nil
}

func or(text *string, otherwise string) string {
	if text == nil || *text == "" {
		return otherwise
	}
	return *text
}

func signedNative(amount model.Dec, tokenID string) string {
	spec := "+.3g"
	if model.Abs(amount).Cmp(pydec.FromInt(1)) >= 0 {
		spec = "+,.2f"
	}
	return amountText(amount, spec) + " " + tokenID[strings.LastIndex(tokenID, ":")+1:]
}

func amountText(d model.Dec, spec string) string {
	text, _ := num.Format(d, spec)
	return text
}

func ratioText(f float64, spec string) string {
	text, _ := num.FormatFloat(f, spec)
	return text
}

func (s Scope) flow() *Fact {
	cvd := s.Spot.CompositeMax.CVD
	if cvd == nil {
		return nil
	}
	text := s.Name + " spot flow " + or(s.Spot.Direction, "unknown") + ": CVD " + signedNative(*cvd, s.TokenID) + ", " +
		s.Spot.Classification + "; " + counted(int64(s.Spot.Coverage.Complete), "complete venue") + "."
	f := s.fact("spot.cvd", *cvd, "NATIVE_TOKEN", text, s.Spot.Coverage, s.proof(flowBars, "venue", s.Spot.CompositeMax.Venues))
	return &f
}

func (s Scope) interest() *Fact {
	c := s.Derivatives.Synchronized
	if c == nil || c.NativeChange == nil {
		return nil
	}
	var perps []string
	for _, v := range s.Derivatives.PerVenue {
		if slices.Contains(c.Venues, v.Venue) {
			perps = append(perps, v.InstrumentID)
		}
	}
	class := or(c.Class, "")
	if c.Class == nil {
		class = s.unavailableClass(*c)
	}
	text := s.Name + " synchronized native OI " + ratioText(*c.NativeChange, "+.2%") + ", " +
		or(c.NativeVersusNormal, "normal range unavailable") + "; class " + class + "."
	coverage := record.Object{{Key: "venues", Value: append([]string{}, c.Venues...)}, {Key: "classification_ready", Value: c.ClassificationReady}}
	f := s.fact("derivatives.oi_native_chg_pct", *c.NativeChange, decimalReturn, text, coverage, s.proof(openInterest, "instrument_id", perps))
	return &f
}

func (s Scope) unavailableClass(c model.OIChange) string {
	why := or(c.USDDetail, model.Incomplete)
	if c.Decomposition.Detail != "" {
		why = c.Decomposition.Detail
	} else if c.Decomposition.Reason != "" {
		why = c.Decomposition.Reason
	}
	var venues []string
	for _, v := range s.Derivatives.PerVenue {
		own := v.OIChange
		if own == nil || own.Class == nil || own.Decomposition.PositionShare == nil {
			continue
		}
		text := v.Venue + " " + *own.Class + " ("
		if own.NativeChange != nil {
			text += "native " + ratioText(*own.NativeChange, "+.2%")
		}
		text += ", position share " + ratioText(*own.Decomposition.PositionShare, ".1%")
		if own.Decomposition.Markup != nil {
			text += ", price-markup component " + amountText(*own.Decomposition.Markup, "+,.0f") + " USD"
		}
		venues = append(venues, text+")")
	}
	text := "unavailable (" + why + ")"
	if len(venues) > 0 {
		text += "; by venue: " + strings.Join(venues, ", ")
	}
	return text
}

func (s Scope) price() *Fact {
	w, _ := s.Relative.Windows.Get(s.Name)
	if w.Return == nil {
		return nil
	}
	metric, name := "relative.r_btc_adj", "BTC-adjusted price move"
	if w.Measure != nil && *w.Measure == "R_RAW" {
		metric, name = "relative.r_raw", "price move (benchmark, raw)"
	}
	text := s.Name + " " + name + " " + ratioText(*w.Return, "+.2%") + "; "
	if w.NormalRange != nil {
		text += "normal range " + ratioText(w.NormalRange[0], "+.2%") + " to " + ratioText(w.NormalRange[1], "+.2%") + "."
	} else {
		text += "normal range unavailable (" + or(w.NormalReason, model.Incomplete) + ")."
	}
	var references []string
	if venue := or(s.Relative.ReferenceVenue, ""); venue != "" {
		references = append(references, venue)
	}
	f := s.fact(metric, *w.Return, decimalReturn, text, s.Relative.ReferenceCoverage, s.proof(klines, "instrument_id", references))
	return &f
}

func truthText(flag *bool) string {
	switch {
	case flag == nil:
		return "None"
	case *flag:
		return "True"
	}
	return "False"
}

func (s Scope) depth() *Fact {
	l := s.Liquidity
	if l.DepthDrop == nil {
		return nil
	}
	text := or(l.Elasticity.HitSide, "unknown") + " depth within 1% changed " + ratioText(-*l.DepthDrop, "+.2%") +
		"; excess response " + truthText(l.Elasticity.ExcessResponse) + "; weak response " + truthText(l.Elasticity.WeakResponse) + "."
	venues := make([]string, len(l.PerVenue))
	for i, v := range l.PerVenue {
		venues[i] = v.Venue
	}
	coverage := record.Object{{Key: "hit_side", Value: l.Elasticity.HitSide}, {Key: "depth_usd", Value: l.Elasticity.HitDepthUSD}}
	f := s.fact("liquidity.depth_drop", *l.DepthDrop, "DECIMAL_FRACTION", text, coverage, s.proof(books, "venue", venues))
	return &f
}

func (s Scope) fragmentation() *Fact {
	if s.Liquidity.Enrichment == nil || !s.Liquidity.Fragmentation.Validated {
		return nil
	}
	evidence := make([]any, len(s.Liquidity.Fragmentation.Venues))
	for i, pair := range s.Liquidity.Fragmentation.Venues {
		evidence[i] = record.Object{{Key: "collection", Value: books}, {Key: "venues", Value: pair}}
	}
	coverage := record.Object{{Key: "independent_path", Value: "PUBLIC_REST"}, {Key: "validated", Value: true}}
	f := s.fact("liquidity.fragmentation", true, yes, fragmentationText, coverage, evidence)
	f.Window, f.Start = model.W15M, s.End.Add(-15*time.Minute)
	return &f
}

func (s Scope) funding() *Fact {
	rates, texts, evidence := record.Object{}, map[string]string{}, []any{}
	for _, v := range s.Derivatives.PerVenue {
		if v.FundingStart == nil {
			continue
		}
		var at any
		if v.FundingStartAt.Value != nil {
			at = timeprec.ISO(*v.FundingStartAt.Value)
		}
		interval := "None"
		if v.FundingStartIntervalH != nil {
			interval = v.FundingStartIntervalH.String()
		}
		rates = rates.Set(v.Venue, record.Object{
			{Key: "rate", Value: v.FundingStart}, {Key: "interval_h", Value: v.FundingStartIntervalH}, {Key: "observed_at", Value: at},
		})
		texts[v.Venue] = v.Venue + " " + amountText(*v.FundingStart, "+.4%") + " per " + interval + "h"
		evidence = append(evidence, record.Object{
			{Key: "collection", Value: fundingRates}, {Key: "instrument_id", Value: v.InstrumentID}, {Key: "ts", Value: at},
		})
	}
	if len(rates) == 0 {
		return nil
	}
	venues, readable := make([]string, len(rates)), make([]string, len(rates))
	for i, entry := range rates {
		venues[i] = entry.Key
	}
	for i, venue := range slices.Sorted(slices.Values(venues)) {
		readable[i] = texts[venue]
	}
	text := "Funding at window start: " + strings.Join(readable, "; ") + "."
	f := s.fact("derivatives.funding_start", rates, "RATE_PER_INTERVAL", text, record.Object{{Key: "venues", Value: venues}}, evidence)
	return &f
}

func (s Scope) inventory() *Fact {
	if s.Supply.InEvidence != quality.InEvidence {
		return nil
	}
	hashes := []any{}
	for _, flow := range s.Supply.Flows {
		switch flow["class"] {
		case "UNLOCK_DISTRIBUTION", "TREASURY_INTERNAL", "MM_INVENTORY":
			hashes = append(hashes, flow["tx_hash"])
		}
	}
	change, observed, coverage := "unknown", any(nil), any(nil)
	if inventory := s.Supply.ExchangeInventory.Inventory; inventory != nil {
		observed, coverage = inventory.ObservedAt, inventory.Coverage
		if inventory.ChangePct != nil {
			change = ratioText(*inventory.ChangePct, "+.2%")
		}
	}
	text := "Supply in evidence: inventory change " + change + "; labeled exchange transfers " + pydec.FromInt(int64(len(hashes))).String() + "."
	f := s.fact("supply.supply_in_evidence", true, yes, text, coverage, []any{record.Object{
		{Key: "collection", Value: supplyContext}, {Key: "observed_at", Value: observed}, {Key: "flows", Value: hashes},
	}})
	return &f
}
