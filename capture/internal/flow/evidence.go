package flow

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
)

const Incomplete = "INCOMPLETE"

type Amount string

func AmountOf(d pydec.Dec) Amount {
	text := d.FormatF()
	if strings.Contains(text, ".") {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	if d.IsZero() {
		return "0"
	}
	return Amount(text)
}

func optionalAmount(d *pydec.Dec) *Amount {
	if d == nil {
		return nil
	}
	text := AmountOf(*d)
	return &text
}

func (a *Amount) UnmarshalJSON(data []byte) error {
	var d pydec.Dec
	if err := d.UnmarshalJSON(data); err != nil {
		return err
	}
	*a = AmountOf(d)
	return nil
}

type TradePoint struct {
	TradeID string    `json:"trade_id"`
	Price   Amount    `json:"price"`
	TS      time.Time `json:"ts"`
}

func (p TradePoint) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		TradeID string `json:"trade_id"`
		Price   Amount `json:"price"`
		TS      string `json:"ts"`
	}{p.TradeID, p.Price, pytime.ISO(p.TS)})
}

type Bucket struct {
	BuyQty       Amount `json:"buy_qty"`
	SellQty      Amount `json:"sell_qty"`
	BuyNotional  Amount `json:"buy_notional"`
	SellNotional Amount `json:"sell_notional"`
	N            int64  `json:"n"`
}

type Segment struct {
	Start          string            `json:"start"`
	End            string            `json:"end"`
	Complete       bool              `json:"complete"`
	CoverageReason *string           `json:"coverage_reason"`
	ObservedAt     string            `json:"observed_at,omitempty"`
	BuyQty         Amount            `json:"buy_qty"`
	SellQty        Amount            `json:"sell_qty"`
	SumSqQty       Amount            `json:"sum_sq_qty"`
	BuyNotional    *Amount           `json:"buy_notional"`
	SellNotional   *Amount           `json:"sell_notional"`
	NBuy           int64             `json:"n_buy"`
	NSell          int64             `json:"n_sell"`
	High           *Amount           `json:"high"`
	Low            *Amount           `json:"low"`
	SizeBuckets    map[string]Bucket `json:"size_buckets"`
	LastTrade      *TradePoint       `json:"last_trade"`
}

type Reference struct {
	Boundary       string      `json:"boundary"`
	Complete       bool        `json:"complete"`
	CoverageReason *string     `json:"coverage_reason"`
	ObservedAt     string      `json:"observed_at,omitempty"`
	Source         string      `json:"source,omitempty"`
	LastTrade      *TradePoint `json:"last_trade"`
}

func ExplicitReference(boundary time.Time, last *TradePoint, source string, observed time.Time) Reference {
	return Reference{Boundary: pytime.ISO(boundary), Complete: true, ObservedAt: pytime.ISO(observed), Source: source, LastTrade: last}
}

func References(bar marketdata.FlowBar) ([]Reference, error) {
	return parse[[]Reference](bar.ReferencePoints)
}

func Segments(bar marketdata.FlowBar) ([]Segment, error) {
	return parse[[]Segment](bar.BoundarySegments)
}

func LastTrade(bar marketdata.FlowBar) (*TradePoint, error) { return parse[*TradePoint](bar.LastTrade) }

func parse[T any](text *string) (T, error) {
	var found T
	if text == nil {
		return found, nil
	}
	err := json.Unmarshal([]byte(*text), &found)
	return found, err
}

func encoded(v any) *string {
	text, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	result := string(text)
	return &result
}

func canonical[T any](text *string) *string {
	found, err := parse[T](text)
	if text == nil || err != nil {
		return text
	}
	return encoded(found)
}

type evidence[T any] interface {
	identity() (string, bool)
	complete() bool
	unobserved() string
	valuedAs(old T, sameBar bool) T
}

func moments(texts ...string) (string, bool) {
	id := ""
	for _, text := range texts {
		at, err := pytime.Parse(text)
		if err != nil {
			return "", false
		}
		id += strconv.FormatInt(at.UnixMicro(), 10) + "|"
	}
	return id, true
}

func (s Segment) identity() (string, bool) { return moments(s.Start, s.End) }
func (s Segment) complete() bool           { return s.Complete }
func (s Segment) unobserved() string {
	s.ObservedAt = ""
	return *encoded(s)
}

func (s Segment) native() string {
	s.Complete, s.CoverageReason = false, nil
	s.BuyNotional, s.SellNotional, s.SizeBuckets = nil, nil, nil
	return s.unobserved()
}

func (s Segment) valuedAs(old Segment, sameBar bool) Segment {
	known := s.BuyNotional != nil && s.SellNotional != nil
	if old.BuyNotional == nil || old.SellNotional == nil || known && !sameBar || s.native() != old.native() {
		return s
	}
	s.BuyNotional, s.SellNotional, s.SizeBuckets = old.BuyNotional, old.SellNotional, old.SizeBuckets
	return s
}

func (r Reference) identity() (string, bool) { return moments(r.Boundary) }
func (r Reference) complete() bool           { return r.Complete }
func (r Reference) unobserved() string {
	r.ObservedAt = ""
	return *encoded(r)
}

func (r Reference) valuedAs(Reference, bool) Reference { return r }

func SameTrades(a, b marketdata.FlowBar) bool {
	for _, bar := range []*marketdata.FlowBar{&a, &b} {
		bar.BoundarySegments, bar.ReferencePoints, bar.LastTrade, bar.SizeBuckets = nil, nil, nil, nil
		bar.GapReason, bar.Complete = nil, false
	}
	return a.SameFacts(b)
}

func keepUSD(stored, row marketdata.FlowBar) marketdata.FlowBar {
	if stored.BuyUSD == nil || stored.SellUSD == nil {
		return row
	}
	valued := row
	valued.BuyUSD, valued.SellUSD = stored.BuyUSD, stored.SellUSD
	if stored.SizeBuckets != nil {
		valued.SizeBuckets = stored.SizeBuckets
	}
	if SameTrades(stored, valued) {
		return valued
	}
	return row
}

func Supersede(stored, row marketdata.FlowBar) (result marketdata.FlowBar, changed bool) {
	if stored.Complete && !row.Complete {
		return stored, false
	}
	return merge(stored, row)
}

func merge(stored, row marketdata.FlowBar) (merged marketdata.FlowBar, changed bool) {
	row = keepUSD(stored, row)
	keep := SameTrades(stored, row)
	merged = row
	merged.BoundarySegments = mergeEvidence[Segment](stored.BoundarySegments, row.BoundarySegments, keep)
	merged.ReferencePoints = mergeEvidence[Reference](stored.ReferencePoints, row.ReferencePoints, keep)
	stored.SizeBuckets, stored.LastTrade = canonical[map[string]Bucket](stored.SizeBuckets), canonical[*TradePoint](stored.LastTrade)
	stored.BoundarySegments = canonical[[]Segment](stored.BoundarySegments)
	stored.ReferencePoints = canonical[[]Reference](stored.ReferencePoints)
	return merged, !merged.SameFacts(stored)
}

func mergeEvidence[T evidence[T]](stored, row *string, keep bool) *string {
	before, storedErr := parse[[]T](stored)
	after, rowErr := parse[[]T](row)
	if storedErr != nil || rowErr != nil || stored == nil {
		return row
	}
	known := map[string]T{}
	for _, item := range before {
		if id, ok := item.identity(); ok {
			known[id] = item
		}
	}
	merged := make([]T, 0, len(after)+len(before))
	present := map[string]bool{}
	for _, item := range after {
		id, ok := item.identity()
		old, had := known[id]
		if ok && had {
			item = item.valuedAs(old, keep)
		}
		if ok && had && (old.unobserved() == item.unobserved() || keep && old.complete() && !item.complete()) {
			item = old
		}
		present[id] = true
		merged = append(merged, item)
	}
	if keep {
		for _, item := range before {
			if id, ok := item.identity(); ok && !present[id] && item.complete() {
				present[id] = true
				merged = append(merged, item)
			}
		}
	}
	if row == nil && len(merged) == 0 {
		return nil
	}
	slices.SortStableFunc(merged, func(a, b T) int { return compareMoments(a, b) })
	return encoded(merged)
}

func compareMoments(a, b any) int {
	left, right := timesOf(a), timesOf(b)
	for i := range left {
		if c := left[i].Compare(right[i]); c != 0 {
			return c
		}
	}
	return 0
}

func timesOf(item any) [2]time.Time {
	var texts [2]string
	switch v := item.(type) {
	case Segment:
		texts = [2]string{v.Start, v.End}
	case Reference:
		texts = [2]string{v.Boundary, v.Boundary}
	}
	var found [2]time.Time
	for i, text := range texts {
		found[i], _ = pytime.Parse(text)
	}
	return found
}
