package books

import (
	"encoding/json"
	"sort"

	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
)

const impactDigits = 12

var (
	one       = pydec.FromInt(1)
	hundred   = pydec.FromInt(100)
	tenK      = pydec.FromInt(10000)
	two       = pydec.FromInt(2)
	nearLower = pydec.Sub(one, pydec.MustParse(".02"), prec)
	nearUpper = pydec.Add(one, pydec.MustParse(".02"), prec)

	bands = []struct {
		name string
		pct  pydec.Dec
	}{{"p0_5", pydec.MustParse(".5")}, {"p1", one}, {"p2", two}}
)

type Band struct {
	Native string  `json:"native"`
	USD    *string `json:"usd"`
}

type Depth map[string]map[string]*Band

type quantity struct{ price, size pydec.Dec }

func encoded(v any) (*string, error) {
	text, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	result := string(text)
	return &result, nil
}

func (b *Book) multiplier() (pydec.Dec, error) {
	if b.key != "okx.swap" {
		return one, nil
	}
	if b.Inst.ContractMultiplier == nil {
		return pydec.Dec{}, pyval.Semantic("OKX multiplier absent")
	}
	return pyval.Decimal(b.Inst.ContractMultiplier)
}

func (b *Book) usdRate() (*pydec.Dec, error) {
	if b.Inst.QuoteValue() == "USD" {
		return &one, nil
	}
	if b.Inst.QuoteUSDRate == nil {
		return nil, nil
	}
	rate, err := pyval.Decimal(b.Inst.QuoteUSDRate)
	if err != nil {
		return nil, err
	}
	return &rate, nil
}

func percentFrom(price, mid pydec.Dec) pydec.Dec {
	return pydec.Mul(pydec.Sub(pydec.MustDiv(price, mid, prec), one, prec).Abs(prec), hundred, prec)
}

func (b *Book) Summary() (marketdata.Book, error) {
	var none marketdata.Book
	if b.Empty() {
		return none, pyval.Semantic("empty order book")
	}
	bid, ask := b.bids.prices[len(b.bids.prices)-1], b.asks.prices[0]
	if ask.Cmp(bid) <= 0 {
		b.IntegrityOK, b.GapReason = false, "CROSSED_BOOK"
	}
	mid := pydec.MustDiv(pydec.Add(ask, bid, prec), two, prec)
	multiplier, err := b.multiplier()
	if err != nil {
		return none, err
	}
	rate, err := b.usdRate()
	if err != nil {
		return none, err
	}
	at, err := pytime.Parse(b.ExchangeTS)
	if err != nil {
		return none, err
	}
	depth, ranges := Depth{}, map[string]string{}
	for _, name := range []string{"bid", "ask"} {
		s := b.sideOf(name)
		far := s.prices[0]
		if name == "ask" {
			far = s.prices[len(s.prices)-1]
		}
		covered := percentFrom(far, mid)
		ranges[name] = covered.String()
		depth[name] = depthOf(s.held(s.near(name, mid), multiplier), mid, covered, rate)
	}
	impact, err := marketdata.EncodeAskImpact(askImpact(b.asks.held(b.asks.prices, multiplier), mid, rate))
	if err != nil {
		return none, err
	}
	row := marketdata.Book{
		Instrument: normalize.Identity(b.Inst), ExchangeTS: at, Mid: mid,
		SpreadBps: pydec.Mul(pydec.MustDiv(pydec.Sub(ask, bid, prec), mid, prec), tenK, prec),
		AskImpact: &impact, QuoteUSDRate: rate, IntegrityOK: b.IntegrityOK,
	}
	if row.Depth, err = encoded(depth); err != nil {
		return none, err
	}
	row.RangeCoveredPct, err = encoded(ranges)
	return row, err
}

func (s *side) near(name string, mid pydec.Dec) []pydec.Dec {
	if name == "ask" {
		high := pydec.Mul(mid, nearUpper, prec)
		return s.prices[:sort.Search(len(s.prices), func(i int) bool { return s.prices[i].Cmp(high) > 0 })]
	}
	low := pydec.Mul(mid, nearLower, prec)
	from := s.search(low)
	best := make([]pydec.Dec, 0, len(s.prices)-from)
	for i := len(s.prices) - 1; i >= from; i-- {
		best = append(best, s.prices[i])
	}
	return best
}

func (s *side) held(prices []pydec.Dec, multiplier pydec.Dec) []quantity {
	found := make([]quantity, len(prices))
	for i, p := range prices {
		found[i] = quantity{p, pydec.Mul(s.levels[canon(p)].size, multiplier, prec)}
	}
	return found
}

func depthOf(held []quantity, mid, covered pydec.Dec, rate *pydec.Dec) map[string]*Band {
	found := map[string]*Band{}
	for _, band := range bands {
		found[band.name] = nil
		if covered.Cmp(band.pct) < 0 {
			continue
		}
		native, usd := pydec.Zero, pydec.Zero
		for _, level := range held {
			if percentFrom(level.price, mid).Cmp(band.pct) > 0 {
				continue
			}
			native = pydec.Add(native, level.size, prec)
			if rate != nil {
				usd = pydec.Add(usd, pydec.Mul(pydec.Mul(level.price, level.size, prec), *rate, prec), prec)
			}
		}
		found[band.name] = &Band{Native: native.String()}
		if rate != nil {
			text := usd.String()
			found[band.name].USD = &text
		}
	}
	return found
}

func askImpact(asks []quantity, mid pydec.Dec, rate *pydec.Dec) []marketdata.AskStep {
	amounts := marketdata.AskAmounts()
	steps := make([]marketdata.AskStep, len(amounts))
	spent, filled, next := pydec.Zero, pydec.Zero, 0
	for i, amount := range amounts {
		steps[i].USD = amount
		if rate == nil || rate.Sign() <= 0 {
			continue
		}
		target := pydec.FromInt(int64(amount))
		for next < len(asks) {
			cost := pydec.Mul(pydec.Mul(asks[next].price, asks[next].size, prec), *rate, prec)
			if pydec.Add(spent, cost, prec).Cmp(target) >= 0 {
				break
			}
			spent = pydec.Add(spent, cost, prec)
			filled = pydec.Add(filled, asks[next].size, prec)
			next++
		}
		if next == len(asks) {
			continue
		}
		unit := pydec.Mul(asks[next].price, *rate, prec)
		bought := pydec.Add(filled, pydec.MustDiv(pydec.Sub(target, spent, prec), unit, prec), prec)
		average := pydec.MustDiv(target, pydec.Mul(bought, *rate, prec), prec)
		bps := pydec.Mul(pydec.Sub(pydec.MustDiv(average, mid, prec), one, prec), tenK, prec)
		text := canon(pydec.Add(bps, pydec.Zero, impactDigits))
		steps[i].ImpactBps = &text
	}
	return steps
}
