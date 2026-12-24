package capture

import (
	"maps"
	"sort"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
)

const Unproven = "STREAM_COVERAGE_UNPROVEN"

const (
	sourceStream    = "CONTINUOUS_STREAM"
	sourceHead      = "REST_HEAD_CHECK"
	sourceWatermark = "STREAM_WATERMARK"
	sourceREST      = "REST_RANGE_EXHAUSTED"
)

const (
	headInterval = 60 * time.Second
	provisionalS = 5 * time.Second
	sealRetain   = 15 * time.Minute
	holdUnsealed = 30 * time.Minute
	headPrints   = 100
	releasedKeep = 200000
)

func ConsecutiveIDs(inst *venue.Instrument) bool {
	switch inst.VenueName() {
	case "binance", "coinbase", "kraken":
		return true
	}
	return false
}

func intID(id string) (int64, bool) {
	v, err := pyval.Int(id)
	return v, err == nil
}

type seal struct {
	at  time.Time
	row marketdata.FlowBar
}

type Sealer struct {
	mu        sync.Mutex
	acc       *flow.Accumulator
	chains    map[string]*chain
	seals     map[flow.Key]*seal
	gone      map[flow.Key]bool
	ids       map[flow.Key]map[string]bool
	wrote     map[flow.Key]time.Time
	now       func() time.Time
	put       func(bar marketdata.FlowBar)
	headDelay time.Duration

	Repair func(inst *venue.Instrument, start, end time.Time, reason string)
	Gap    func(inst *venue.Instrument, kind, reason string, start, end time.Time)

	Late func(inst *venue.Instrument, t *normalize.Trade)
}

func NewSealer(now func() time.Time, put func(bar marketdata.FlowBar), headDelay time.Duration) *Sealer {
	return &Sealer{
		acc: flow.New(), chains: map[string]*chain{}, seals: map[flow.Key]*seal{},
		gone: map[flow.Key]bool{}, ids: map[flow.Key]map[string]bool{}, wrote: map[flow.Key]time.Time{},
		now: now, put: put, headDelay: min(max(headDelay, 30*time.Second), 60*time.Second),
		Repair: func(*venue.Instrument, time.Time, time.Time, string) {},
		Gap:    func(*venue.Instrument, string, string, time.Time, time.Time) {},
		Late:   func(*venue.Instrument, *normalize.Trade) {},
	}
}

func (s *Sealer) Boundaries(iid string, points []time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.acc.RegisterBoundaries(iid, points)
}

func (s *Sealer) Reference(iid string, boundary time.Time, point flow.Reference) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.acc.RegisterBoundaries(iid, []time.Time{boundary})
	s.acc.References[flow.RefKey(iid, boundary)] = point
}

func (s *Sealer) References(key flow.Key) (map[string]flow.Reference, map[int64]time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.acc.References), maps.Clone(s.acc.Boundaries[key])
}

func (s *Sealer) Boundary(key flow.Key) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.acc.Boundaries[key]) > 0
}

func (s *Sealer) ReferenceAt(iid string, boundary time.Time) (point flow.Reference, known bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	point, known = s.acc.References[flow.RefKey(iid, boundary)]
	return point, known
}

func (s *Sealer) holds(key flow.Key, id string) bool { return s.ids[key][id] }

func (s *Sealer) remember(key flow.Key, id string) {
	set := s.ids[key]
	if set == nil {
		set = map[string]bool{}
		s.ids[key] = set
	}
	set[id] = true
}

func (s *Sealer) Trade(inst *venue.Instrument, t *normalize.Trade, conn int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := flow.KeyOf(inst.ID, t.TS)
	if s.holds(key, t.TradeID) {
		return
	}
	if s.seals[key] != nil {
		s.lateHeld(inst, key, t)
		return
	}
	if s.gone[key] {
		s.Late(inst, t)
		return
	}
	c := s.chain(inst)
	if !c.first.IsZero() && t.TS.Before(pytime.MinuteFloor(c.first)) {

		s.Late(inst, t)
		return
	}
	live := conn != 0 && conn == c.conn
	prior := c.last
	hole := false
	newer := true
	if c.ids && live && prior != nil && c.lastConn == conn {
		cur, ok1 := intID(t.TradeID)
		prev, ok2 := intID(prior.TradeID)
		if ok1 && ok2 {
			newer = cur > prev
			hole = cur > prev+1
		}
	}
	before := ""
	if b := s.acc.Bars[key]; b != nil {
		before = b.GapReason
	}
	s.acc.Add(t, live)
	s.remember(key, t.TradeID)
	if !live {
		return
	}
	if hole {

		s.proveTo(c, minTime(prior.TS, s.now()), sourceStream, s.now())
		s.acc.ProveRange(inst.ID, prior.TS, t.TS, false, "STREAM", "TRADE_ID_GAP", s.now())
		c.proved = maxTime(c.proved, t.TS)
		lo, hi := pytime.MinuteFloor(prior.TS), t.TS.Add(time.Millisecond)
		c.repairs = append(c.repairs, span{lo, hi})
		s.Repair(inst, lo, hi, "TRADE_ID_GAP")
	} else if b := s.acc.Bars[key]; b != nil && b.GapReason != "" && b.GapReason != before && !c.ids {

		lo, hi := pytime.MinuteFloor(t.TS), pytime.MinuteFloor(t.TS).Add(time.Minute)
		c.repairs = append(c.repairs, span{lo, hi})
		s.Repair(inst, lo, hi, b.GapReason)
	}
	if newer || prior == nil {
		c.last, c.lastConn = t, conn
	}
	if t.TS.After(c.frontier) {
		c.frontier = t.TS
	}
}

func (s *Sealer) lateHeld(inst *venue.Instrument, key flow.Key, t *normalize.Trade) {
	if s.acc.Bars[key] == nil {
		s.Late(inst, t)
		return
	}
	s.acc.Add(t, false)
	s.remember(key, t.TradeID)
	s.revise(key, s.now())
}

func (s *Sealer) Watermark(iid string, conn int64, ts time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.chains[iid]; c != nil && c.conn == conn && ts.After(c.watermark) {
		c.watermark = ts
	}
}

func (s *Sealer) proveTo(c *chain, until time.Time, source string, now time.Time) {
	for lo := c.proved; lo.Before(until); {
		minute := pytime.MinuteFloor(lo)
		hi := minTime(minute.Add(time.Minute), until)
		key := flow.KeyOf(c.inst.ID, minute)
		if _, ok := s.acc.Bars[key]; !ok && s.seals[key] == nil {
			if !s.gone[key] {
				s.acc.EmptyMinute(c.inst, minute)
			}
		}
		s.acc.ProveRange(c.inst.ID, lo, hi, true, source, "", now)
		lo = hi
	}
	if until.After(c.proved) {
		c.proved = until
	}
}

type HeadCheck struct {
	Inst *venue.Instrument
	Conn int64
	Last *normalize.Trade
}

func (s *Sealer) Tick(now time.Time) []HeadCheck {
	s.mu.Lock()
	defer s.mu.Unlock()
	var checks []HeadCheck
	for _, c := range s.chains {
		if c.conn == 0 {
			continue
		}
		s.proveTo(c, minTime(c.frontier, now), sourceStream, now)
		if c.inst.VenueName() == "hyperliquid" && !c.watermark.IsZero() {
			s.proveTo(c, minTime(c.watermark.Add(-s.headDelay), now), sourceWatermark, now)
		}
		if c.heading || now.Before(c.headNext) || c.inst.VenueName() == "hyperliquid" {
			continue
		}

		open := pytime.MinuteFloor(c.proved).Add(time.Minute)
		if !open.Add(s.headDelay).After(now) && !c.pending(pytime.MinuteFloor(c.proved), open) {
			c.heading = true
			checks = append(checks, HeadCheck{Inst: c.inst, Conn: c.conn, Last: c.last})
		}
	}
	keys := make([]flow.Key, 0, len(s.acc.Bars))
	for key := range s.acc.Bars {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Minute != keys[j].Minute {
			return keys[i].Minute < keys[j].Minute
		}
		return keys[i].IID < keys[j].IID
	})
	for _, key := range keys {
		minute := key.MinuteTime()
		end := minute.Add(time.Minute)
		if sl := s.seals[key]; sl != nil {
			if sl.at.Add(sealRetain).Before(now) && end.Add(sealRetain).Before(now) {
				s.release(key)
			}
			continue
		}
		c := s.chains[key.IID]
		if end.After(now) || c == nil {
			s.provisional(key, now)
			continue
		}
		switch {
		case s.covered(key):
			s.seal(key, true, now)
		case c.pending(minute, end):
			s.provisional(key, now)
		case !c.proved.Before(end), !end.After(c.start), c.conn == 0, end.Add(holdUnsealed).Before(now):

			s.seal(key, false, now)
		default:
			s.provisional(key, now)
		}
	}
	return checks
}

func (s *Sealer) HeadResult(check HeadCheck, prints []*normalize.Trade, observed time.Time, failed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.chain(check.Inst)
	c.heading = false
	c.headNext = observed.Add(headInterval)
	if failed || c.conn != check.Conn || c.conn == 0 {
		return
	}
	limit := observed.Add(-s.headDelay)
	sort.Slice(prints, func(i, j int) bool { return lessPrint(prints[i], prints[j], c.ids) })
	var newer []*normalize.Trade
	for _, t := range prints {
		if c.last == nil {
			if !t.TS.Before(c.start) {
				newer = append(newer, t)
			}
			continue
		}
		if c.ids {
			cur, ok1 := intID(t.TradeID)
			prev, ok2 := intID(c.last.TradeID)
			if ok1 && ok2 && cur > prev {
				newer = append(newer, t)
			}
		} else if t.TS.After(c.last.TS) && !s.holds(flow.KeyOf(c.inst.ID, t.TS), t.TradeID) && !t.TS.After(limit) {
			newer = append(newer, t)
		}
	}
	now := s.now()
	if len(newer) == 0 {

		if len(prints) > 0 && c.last != nil && prints[0].TS.After(c.last.TS) && len(prints) >= headPrints {
			return
		}
		if limit.After(c.frontier) {
			c.frontier = limit
			s.proveTo(c, minTime(limit, now), sourceHead, now)
		}
		return
	}
	if c.ids && c.last != nil {
		first, _ := intID(newer[0].TradeID)
		prev, _ := intID(c.last.TradeID)
		if first == prev+1 {

			run := 0
			for i, t := range newer {
				id, _ := intID(t.TradeID)
				if id != prev+1+int64(i) {
					break
				}
				run = i + 1
			}
			for _, t := range newer[:run] {
				key := flow.KeyOf(c.inst.ID, t.TS)
				if s.seals[key] != nil {
					s.lateHeld(c.inst, key, t)
					continue
				}
				s.acc.Add(t, false)
				s.remember(key, t.TradeID)
			}
			last := newer[run-1]
			c.last = last
			c.frontier = maxTime(c.frontier, last.TS)
			if run == len(newer) && limit.After(c.frontier) {
				c.frontier = limit
			}
			s.proveTo(c, minTime(c.frontier, now), sourceHead, now)
			if run == len(newer) {
				return
			}
			newer = newer[run:]
		}
		if newer[0].TS.After(limit) {
			return
		}
	}

	var lo time.Time
	if c.last != nil {
		lo = c.last.TS
	} else {
		lo = c.start
	}
	hi := newer[len(newer)-1].TS.Add(time.Millisecond)
	s.proveTo(c, minTime(lo, now), sourceStream, now)
	s.acc.ProveRange(c.inst.ID, lo, hi, false, "STREAM", "STREAM_MISSED_PRINTS", now)
	c.proved = maxTime(c.proved, hi)
	c.frontier = maxTime(c.frontier, hi)
	repair := span{pytime.MinuteFloor(lo), hi}
	c.repairs = append(c.repairs, repair)
	s.Repair(c.inst, repair.start, repair.end, "STREAM_MISSED_PRINTS")
}

func lessPrint(a, b *normalize.Trade, ids bool) bool {
	if ids {
		x, ok1 := intID(a.TradeID)
		y, ok2 := intID(b.TradeID)
		if ok1 && ok2 {
			return x < y
		}
	}
	if !a.TS.Equal(b.TS) {
		return a.TS.Before(b.TS)
	}
	return a.TradeID < b.TradeID
}
