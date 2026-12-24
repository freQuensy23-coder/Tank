package capture

import (
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
)

func explained(row marketdata.FlowBar, minute time.Time, proofs []flow.Proof) marketdata.FlowBar {
	if !row.Complete && row.GapReason == nil {
		reason := unprovenReason(minute, proofs)
		row.GapReason = &reason
	}
	return row
}

func (s *Sealer) record(key flow.Key, complete bool, now time.Time) marketdata.FlowBar {
	return explained(s.acc.Record(key, &complete, now), key.MinuteTime(), s.acc.Bars[key].Coverage)
}

func unprovenReason(minute time.Time, proofs []flow.Proof) string {
	for _, p := range slices.Backward(proofs) {
		if !p.Complete && p.Reason != "" && (span{p.Start, p.End}).overlaps(minute, minute.Add(time.Minute)) {
			return p.Reason
		}
	}
	return Unproven
}

func (s *Sealer) covered(key flow.Key) bool {
	bar, minute := s.acc.Bars[key], key.MinuteTime()
	return bar.GapReason == "" && flow.Covered(minute, minute.Add(time.Minute), bar.Coverage)
}

func (s *Sealer) provisional(key flow.Key, now time.Time) {
	if !s.acc.Dirty[key] {
		return
	}
	if at, ok := s.wrote[key]; ok && now.Sub(at) < provisionalS {
		return
	}
	delete(s.acc.Dirty, key)
	s.wrote[key] = now
	s.put(s.record(key, false, now))
}

func (s *Sealer) seal(key flow.Key, complete bool, now time.Time) {
	row := s.record(key, complete, now)
	delete(s.acc.Dirty, key)
	delete(s.wrote, key)
	s.seals[key] = &seal{at: now, row: row}
	s.put(row)
}

func (s *Sealer) revise(key flow.Key, now time.Time) (changed bool) {
	sealed := s.seals[key]
	row, changed := flow.Supersede(sealed.row, s.record(key, s.covered(key), now))
	if changed {
		sealed.row = row
		s.put(row)
	}
	return changed
}

func (s *Sealer) leave(key flow.Key) {
	s.gone[key] = true
	if len(s.gone) > releasedKeep {
		for old := range s.gone {
			delete(s.gone, old)
			break
		}
	}
}

func (s *Sealer) Rewritten(key flow.Key) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.acc.Bars[key] == nil {
		s.leave(key)
	}
}

func (s *Sealer) release(key flow.Key) {
	if s.seals[key] != nil {
		s.leave(key)
	}
	delete(s.seals, key)
	delete(s.acc.Bars, key)
	delete(s.acc.Dirty, key)
	delete(s.acc.Boundaries, key)
	delete(s.ids, key)
	delete(s.wrote, key)
}

type Held struct {
	Trades []*normalize.Trade
	Sealed *marketdata.FlowBar
	Live   bool
}

func (s *Sealer) Hold(key flow.Key) Held {
	s.mu.Lock()
	defer s.mu.Unlock()
	var held Held
	if bar := s.acc.Bars[key]; bar != nil {
		held.Trades = slices.Clone(bar.Trades)
		held.Live = s.seals[key] == nil
	}
	if sealed := s.seals[key]; sealed != nil {
		row := sealed.row
		held.Sealed = &row
	}
	return held
}

func (s *Sealer) opening(key flow.Key, now time.Time) bool {
	c, minute := s.chains[key.IID], key.MinuteTime()
	return c != nil && c.conn != 0 && !c.first.IsZero() && !minute.Before(pytime.MinuteFloor(c.first)) &&
		minute.Add(time.Minute).After(now.Add(-3*time.Minute))
}

func (s *Sealer) Rebuilt(key flow.Key, bar *flow.Bar, proofs []flow.Proof, now time.Time) (held bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	live := s.acc.Bars[key]
	if live == nil {
		if !s.opening(key, now) {
			return false
		}
		live = &flow.Bar{}
	}
	for _, t := range live.Trades {
		if !containsTrade(bar.Trades, t.TradeID) {
			addToBar(bar, t)
		}
	}
	bar.Coverage = slices.Concat(live.Coverage, proofs, bar.Coverage)
	s.acc.Bars[key] = bar
	if sealed := s.seals[key]; sealed != nil {
		if !s.revise(key, now) && sealed.row.Complete {
			s.acc.Bars[key] = live
			return true
		}
	} else {
		s.acc.Dirty[key] = true
	}
	for _, t := range bar.Trades {
		s.remember(key, t.TradeID)
	}
	if s.seals[key] == nil && s.covered(key) && !key.MinuteTime().Add(time.Minute).After(now) {
		s.seal(key, true, now)
	}
	return true
}

func containsTrade(trades []*normalize.Trade, id string) bool {
	for _, t := range trades {
		if t.TradeID == id {
			return true
		}
	}
	return false
}

func addToBar(bar *flow.Bar, t *normalize.Trade) {
	acc := flow.New()
	key := flow.KeyOf(bar.InstrumentID, t.TS)
	acc.Bars[key] = bar
	acc.Add(t, false)
}
