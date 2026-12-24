package capture

import (
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
)

type span struct{ start, end time.Time }

func (s span) overlaps(lo, hi time.Time) bool { return s.start.Before(hi) && s.end.After(lo) }

type chain struct {
	inst      *venue.Instrument
	ids       bool
	conn      int64
	first     time.Time
	start     time.Time
	proved    time.Time
	frontier  time.Time
	last      *normalize.Trade
	lastConn  int64
	anchor    *flow.TradePoint
	resume    time.Time
	repairs   []span
	headNext  time.Time
	heading   bool
	watermark time.Time
	downAt    time.Time
	downWhy   string
}

const downReach = 24 * time.Hour

var openEnd = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

func (c *chain) pending(lo, hi time.Time) bool {
	for _, r := range c.repairs {
		if r.overlaps(lo, hi) {
			return true
		}
	}
	return false
}

func (s *Sealer) chain(inst *venue.Instrument) *chain {
	c := s.chains[inst.ID]
	if c == nil {
		c = &chain{inst: inst, ids: ConsecutiveIDs(inst)}
		s.chains[inst.ID] = c
	}
	return c
}

func (s *Sealer) Anchor(inst *venue.Instrument, point flow.TradePoint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chain(inst).anchor = &point
}

func (s *Sealer) Connected(inst *venue.Instrument, conn int64, at time.Time, hotSince *time.Time) *span {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.chain(inst)
	if c.conn == 0 && !c.downAt.IsZero() && at.After(c.downAt) {
		s.markDown(c, at)
	}
	c.conn, c.start, c.proved, c.frontier = conn, at, at, at
	if c.first.IsZero() {
		c.first = minTime(at, s.now())
	}
	c.headNext, c.heading, c.watermark = at, false, time.Time{}
	var lo time.Time
	switch {
	case c.anchor != nil:
		lo = pytime.MinuteFloor(c.anchor.TS)
		if c.resume.After(lo) {
			lo = c.resume
		}
		s.Gap(inst, "RECONNECT", "REST reconciliation pending", c.anchor.TS, at)
	case hotSince != nil && hotSince.Before(at):
		lo = *hotSince
		if lo.Before(at.Add(-24 * time.Hour)) {
			lo = at.Add(-24 * time.Hour)
		}
		lo = pytime.MinuteFloor(lo)
	default:
		c.repairs = dropOpen(c.repairs)
		return nil
	}
	c.repairs = dropOpen(c.repairs)
	bridge := span{lo, at}
	c.repairs = append(c.repairs, bridge)
	return &bridge
}

func dropOpen(repairs []span) []span {
	kept := repairs[:0]
	for _, r := range repairs {
		if r.end.Before(openEnd) {
			kept = append(kept, r)
		}
	}
	return kept
}

func (s *Sealer) Disconnected(inst *venue.Instrument, conn int64, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.chain(inst)
	if c.conn != conn || conn == 0 {
		return
	}
	now := s.now()
	c.proved = minTime(c.proved, now)
	s.proveTo(c, minTime(c.frontier, now), sourceStream, now)
	if now.After(c.proved) {
		s.acc.ProveRange(inst.ID, c.proved, now, false, "STREAM", reason, now)
	}
	if c.last != nil {
		p := flow.PointOf(c.last)
		c.anchor = p
	} else if c.anchor == nil {
		c.anchor = &flow.TradePoint{TS: c.proved}
	}
	if c.anchor.TS.After(c.proved) {
		c.anchor.TS = c.proved
	}
	c.resume = pytime.MinuteFloor(c.proved)
	c.conn = 0
	c.downAt, c.downWhy = time.Time{}, ""
	if reason != "MEMBER_REMOVED" {
		c.downAt, c.downWhy = now, reason
	}
	c.repairs = append(dropOpen(c.repairs), span{pytime.MinuteFloor(c.proved), openEnd})
}

func (s *Sealer) markDown(c *chain, until time.Time) {
	from := pytime.MinuteFloor(maxTime(c.resume, until.Add(-downReach)))
	for minute := from; minute.Before(until); minute = minute.Add(time.Minute) {
		key := flow.KeyOf(c.inst.ID, minute)
		if _, ok := s.acc.Bars[key]; ok || s.seals[key] != nil {
			continue
		}
		if !s.gone[key] {
			s.acc.EmptyMinute(c.inst, minute)
		}
	}
	s.acc.ProveRange(c.inst.ID, c.downAt, until, false, "STREAM", c.downWhy, until)
	c.downAt, c.downWhy = time.Time{}, ""
}

func (s *Sealer) RepairDone(iid string, start, end time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.chains[iid]
	if c == nil {
		return
	}
	for i, r := range c.repairs {
		if r.start.Equal(start) && r.end.Equal(end) {
			c.repairs = append(c.repairs[:i], c.repairs[i+1:]...)
			return
		}
	}
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

type ChainState struct {
	Last   *normalize.Trade
	Sealed time.Time
}

func (s *Sealer) State(iid string) (state ChainState, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.chains[iid]
	if c == nil {
		return ChainState{}, false
	}
	state = ChainState{Last: c.last, Sealed: pytime.MinuteFloor(c.proved)}
	open := false
	for key := range s.acc.Bars {
		if minute := key.MinuteTime(); key.IID == iid && s.seals[key] == nil && (!open || minute.Before(state.Sealed)) {
			state.Sealed, open = minute, true
		}
	}
	return state, true
}
