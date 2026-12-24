package liquidity

import (
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const rateMissing = 2

type Context struct {
	Window         string
	End            time.Time
	Evidence       model.Evidence
	CompleteVenues []string
	TopVenues      []string
	Dispersion8h   *model.Dec
	FundedPerps    []string
}

func (l Liquidity) Enriched(p model.Params, c Context) (Liquidity, model.DispersionNormal, error) {
	split, err := splitSlippage(l.PerVenue, c.Evidence.Liquidity.TiersOf(c.Window))
	if err != nil {
		return Liquidity{}, model.DispersionNormal{}, err
	}
	fragmentation, normal := fragmentation(p, c)
	l.Enrichment = &Enrichment{BestSlippage: bestSlippage(l.PerVenue), SplitSlippage: split, Fragmentation: fragmentation}
	l.VolCompression = compression(p, c)
	return l, normal, nil
}

func smaller(a, b *float64) *float64 {
	if a == nil || b != nil && *b < *a {
		return b
	}
	return a
}

func bestSlippage(venues []Venue) Slippage {
	var best Slippage
	for _, v := range venues {
		best.T1, best.T2, best.T3 = smaller(best.T1, v.Slippage.T1), smaller(best.T2, v.Slippage.T2), smaller(best.T3, v.Slippage.T3)
	}
	return best
}

func splitSlippage(venues []Venue, walked []model.BookTier) (Slippage, error) {
	if len(venues) == 0 || len(walked) == 0 {
		return Slippage{}, nil
	}
	depths := make([]model.Dec, len(walked))
	for i, r := range walked {
		if r.AskP1 == nil {
			return Slippage{}, nil
		}
		depths[i] = model.FromFloat(*r.AskP1)
	}
	total := num.Sum(depths)
	if total.IsZero() {
		return Slippage{}, nil
	}
	tiers := venues[0].Tiers
	var found [3]*float64
	for t, size := range [...]*model.Dec{tiers.T1, tiers.T2, tiers.T3} {
		if size == nil || size.IsZero() {
			continue
		}
		parts := make([]float64, 0, len(walked))
		for i, r := range walked {
			if r.Split[t] == nil {
				break
			}
			part, err := num.Div(num.Mul(*size, depths[i]), total)
			if err != nil {
				return Slippage{}, err
			}
			share, err := num.Div(part, *size)
			if err != nil {
				return Slippage{}, err
			}
			parts = append(parts, num.Float(share)**r.Split[t])
		}
		if len(parts) == len(walked) {
			found[t] = model.Ptr(model.SumFloats(parts))
		}
	}
	return Slippage{found[0], found[1], found[2]}, nil
}

func compression(p model.Params, c Context) Compression {
	out := Compression{Window: model.W24H, Cutoff: &c.End, Reason: model.Ptr(model.Incomplete)}
	h, found := c.Evidence.Relative.Horizon(c.Window)
	if !found {
		return out
	}
	out.RV24 = h.Volatility24h
	low, high := h.Volatility24hQ025, h.Volatility24hQ975
	if h.Volatility24hSamples == 0 || low == nil || high == nil || !p.HistoryUsable(h.ReferenceHourlyFirst, h.ReferenceHourlyLast) {
		return out
	}
	out.NormalRange = &Bounds{*low, *high}
	if out.RV24 == nil {
		return out
	}
	out.Reason = nil
	switch {
	case *out.RV24 < *low:
		out.State = model.Ptr(Compressed)
	case *out.RV24 > *high:
		out.State = model.Ptr(Expanded)
	default:
		out.State = model.Ptr(Normal)
	}
	return out
}

func fragmentation(p model.Params, c Context) (Fragmentation, model.DispersionNormal) {
	complete := append([]string{}, c.CompleteVenues...)
	slices.Sort(complete)
	out := Fragmentation{
		Window: model.W15M, Cutoff: c.End, TopSignFlips: signFlips(p, c), Venues: [][]string{}, CrossQuoteUnevaluated: [][]string{},
		ConversionBps: p.ConversionUncertaintyBps, CompleteVenues: slices.Compact(complete),
	}
	persistent := false
	for _, pair := range c.Evidence.Liquidity.Pairs {
		out.GapClosedQuickly = out.GapClosedQuickly || pair.Closed
		if pair.Problem == rateMissing {
			out.CrossQuoteUnevaluated = append(out.CrossQuoteUnevaluated, []string{pair.A, pair.B})
		}
		if !pair.Persistent {
			continue
		}
		persistent = true
		out.Venues = append(out.Venues, []string{pair.A, pair.B})
		if pair.Confirmed && slices.Contains(complete, pair.A) && slices.Contains(complete, pair.B) {
			out.PricePathValidated = true
		}
	}
	booked := slices.ContainsFunc(c.Evidence.Liquidity.Books, func(r model.BookLiquidity) bool { return r.Books != 0 })
	if booked {
		out.PersistentGap = &persistent
	} else if c.Dispersion8h == nil {
		out.Reason = model.Ptr(model.Incomplete)
	}
	normal, shared := dispersionNormal(p, c), model.DispersionNormal{}
	out.FundingBeyondNormal = model.BeyondDec(c.Dispersion8h, normal)
	if normal != nil {
		out.FundingNormalRange8h = &DecBounds{normal.Low, normal.High}
		shared.Range = normal.List()
	}
	out.FundingPathValidated = model.IsTrue(out.FundingBeyondNormal) && fundingConfirmed(c, normal)
	out.Validated = out.PricePathValidated || out.FundingPathValidated
	shared.Beyond = out.FundingBeyondNormal
	return out, shared
}

func dispersionNormal(p model.Params, c Context) *model.DecRange {
	history, found := c.Evidence.Funding.DispersionOf(c.Window)
	if !found || !p.HistoryUsable(history.HistoryFirst, history.HistoryLast) {
		return nil
	}
	return model.NewDecRange(history.NormalLow, history.NormalHigh)
}

func fundingConfirmed(c Context, normal *model.DecRange) bool {
	var rates model.Ordered[model.Dec]
	for _, r := range c.Evidence.Funding.Confirmations {
		if r.Rate8h != nil {
			rates = rates.Set(r.InstrumentID, model.FromFloat(*r.Rate8h))
		}
	}
	funded := slices.Compact(slices.Sorted(slices.Values(c.FundedPerps)))
	if len(rates) < 2 || len(rates) != len(funded) {
		return false
	}
	perps := model.FlowRows(c.Evidence.Flow.Perp, model.W15M, false)
	low, high := rates[0].Value, rates[0].Value
	for _, id := range funded {
		rate, found := rates.Get(id)
		flow := slices.IndexFunc(perps, func(r model.FlowWindow) bool { return r.Venue == id })
		if !found || flow < 0 || !perps[flow].Coverage().Complete() {
			return false
		}
		if rate.Cmp(low) < 0 {
			low = rate
		}
		if rate.Cmp(high) > 0 {
			high = rate
		}
	}
	return model.IsTrue(model.BeyondDec(model.Ptr(num.Sub(high, low)), normal))
}

func signFlips(p model.Params, c Context) *bool {
	top := slices.Compact(slices.Sorted(slices.Values(c.TopVenues)))
	if len(top) == 0 {
		return nil
	}
	parts := map[int64]map[string]int{}
	for _, f := range c.Evidence.Flow.Flips {
		if f.Window != c.Window {
			continue
		}
		if parts[f.K] == nil {
			parts[f.K] = map[string]int{}
		}
		delete(parts[f.K], f.Venue)
		if f.Coverage().Complete() && f.Missing&model.MissingQuantities == 0 {
			parts[f.K][f.Venue] = p.FlowSign(num.Sub(model.FromFloat(f.Buy), model.FromFloat(f.Sell)), model.FromFloat(f.SumSq))
		}
	}
	if len(parts) < 3 {
		return nil
	}
	order := make([]int64, 0, len(parts))
	for k := range parts {
		order = append(order, k)
	}
	slices.Sort(order)
	alternated := false
	for _, venue := range top {
		changes, last := 0, model.Neutral
		for _, k := range order {
			sign, found := parts[k][venue]
			if !found {
				return nil
			}
			if sign == model.Neutral {
				continue
			}
			if last != model.Neutral && sign != last {
				changes++
			}
			last = sign
		}
		alternated = alternated || changes > 1
	}
	return &alternated
}
