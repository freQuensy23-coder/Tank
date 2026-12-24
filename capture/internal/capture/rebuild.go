package capture

import (
	"fmt"
	"sort"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
)

type gapPair struct{ before, after *normalize.Trade }

type minuteBuild struct {
	key   flow.Key
	bar   *flow.Bar
	first *normalize.Trade
	last  *normalize.Trade
	gaps  []gapPair
}

type restFlow struct {
	s        *Service
	inst     *venue.Instrument
	lo, end  time.Time
	ids      bool
	pending  map[int64][]*normalize.Trade
	seen     map[string]bool
	built    map[int64]*minuteBuild
	previous *normalize.Trade
	err      error
}

func newRESTFlow(s *Service, inst *venue.Instrument, lo, end time.Time) *restFlow {
	return &restFlow{
		s: s, inst: inst, lo: pytime.MinuteFloor(lo), end: end, ids: ConsecutiveIDs(inst),
		pending: map[int64][]*normalize.Trade{}, seen: map[string]bool{}, built: map[int64]*minuteBuild{},
	}
}

func (r *restFlow) add(t *normalize.Trade) {
	if t.TS.Before(r.lo) || !t.TS.Before(r.end) {
		if t.TS.Before(r.lo) && (r.previous == nil || lessPrint(r.previous, t, r.ids)) {
			r.previous = t
		}
		return
	}
	if r.seen[t.TradeID] {
		return
	}
	r.seen[t.TradeID] = true
	r.s.raw(t)
	t.SourcePayload = nil
	m := pytime.MinuteFloor(t.TS).Unix()
	if r.built[m] != nil {
		r.err = fmt.Errorf("print %s after its minute was built", t.TradeID)
		return
	}
	r.pending[m] = append(r.pending[m], t)
}

func (r *restFlow) closeBefore(before time.Time) {
	var minutes []int64
	for m := range r.pending {
		if time.Unix(m, 0).UTC().Add(time.Minute).Compare(before) <= 0 {
			minutes = append(minutes, m)
		}
	}
	sort.Slice(minutes, func(i, j int) bool { return minutes[i] < minutes[j] })
	for _, m := range minutes {
		r.build(m)
	}
}

func (r *restFlow) closeAfter(after time.Time) {
	for m := range r.pending {
		if time.Unix(m, 0).UTC().After(after) {
			r.build(m)
		}
	}
}

func (r *restFlow) build(m int64) {
	minute := time.Unix(m, 0).UTC()
	key := flow.Key{IID: r.inst.ID, Minute: m}
	prints := r.pending[m]
	delete(r.pending, m)
	held := r.s.seal.Hold(key)
	for _, t := range held.Trades {
		if !r.seen[t.TradeID] {
			prints = append(prints, t)
		}
	}
	sort.SliceStable(prints, func(i, j int) bool { return lessPrint(prints[i], prints[j], r.ids) })
	acc := flow.New()
	prior := r.previousOf(minute)
	if prior != nil {
		acc.Last[r.inst.ID] = prior
	}
	acc.EmptyMinute(r.inst, minute)
	b := &minuteBuild{key: key}
	var previous *normalize.Trade
	for _, t := range prints {
		if previous != nil && r.ids && t.TradeID != previous.TradeID {
			cur, ok1 := intID(t.TradeID)
			prev, ok2 := intID(previous.TradeID)
			if ok1 && ok2 && cur != prev+1 {
				b.gaps = append(b.gaps, gapPair{previous, t})
			}
		}
		acc.Add(t, false)
		previous = t
	}
	if len(prints) > 0 {
		b.first, b.last = prints[0], prints[len(prints)-1]
	}
	b.bar = acc.Bars[key]
	b.bar.Coverage = nil
	if !r.s.seal.Boundary(key) && !held.Live && held.Sealed == nil {
		b.bar.Trades = nil
	}
	r.built[m] = b
}

func (r *restFlow) previousOf(minute time.Time) *normalize.Trade {
	var best *normalize.Trade
	consider := func(t *normalize.Trade) {
		if t.TS.Before(minute) && (best == nil || lessPrint(best, t, r.ids)) {
			best = t
		}
	}
	if r.previous != nil {
		consider(r.previous)
	}
	for m, prints := range r.pending {
		if time.Unix(m, 0).UTC().Before(minute) {
			for _, t := range prints {
				consider(t)
			}
		}
	}
	for m, b := range r.built {
		if time.Unix(m, 0).UTC().Before(minute) && b.last != nil {
			consider(b.last)
		}
	}
	return best
}

func (r *restFlow) finish() {
	r.closeBefore(r.end.Add(time.Minute))
	for m := r.lo; m.Before(r.end); m = m.Add(time.Minute) {
		if r.built[m.Unix()] == nil {
			r.pending[m.Unix()] = nil
			r.build(m.Unix())
		}
	}
}
