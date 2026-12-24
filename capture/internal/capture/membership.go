package capture

import (
	"context"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/books"
	"github.com/freQuensy23-coder/Tank/capture/internal/stream"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
)

func without(have, other map[string]bool) map[string]bool {
	found := map[string]bool{}
	for iid := range have {
		if !other[iid] {
			found[iid] = true
		}
	}
	return found
}

func (ss *session) instruments(ids map[string]bool) []*venue.Instrument {
	var found []*venue.Instrument
	for _, iid := range ss.s.opt.Order {
		if ids[iid] {
			found = append(found, ss.s.opt.Instruments[iid])
		}
	}
	return found
}

func (ss *session) subscribe(ctx context.Context, ids map[string]bool, on bool) error {
	for _, message := range stream.SubscriptionMessages(ss.instruments(ids), on, ss.g.endpoint) {
		if err := ss.send(ctx, message); err != nil {
			return err
		}
	}
	return nil
}

func (ss *session) membership(ctx context.Context, desired map[string]bool) error {
	removed, added := without(ss.active, desired), without(desired, ss.active)
	if err := ss.subscribe(ctx, removed, false); err != nil {
		return err
	}
	for iid := range removed {
		ss.remove(iid)
	}
	if err := ss.subscribe(ctx, added, true); err != nil {
		return err
	}
	for iid := range added {
		ss.pending[iid] = []any{}
		ss.active[iid] = true
		ss.prepare(ctx, iid, 0)
	}
	ss.index = map[string]*venue.Instrument{}
	members := ss.instruments(ss.active)
	for _, inst := range members {
		ss.index[inst.RoutingSymbol()] = inst
	}
	return ss.liquidations(okxLiquidations(ss.g.endpoint, members))
}

func (ss *session) liquidations(want bool) error {
	if want == ss.globalLiqs {
		return nil
	}
	op := "unsubscribe"
	if want {
		op = "subscribe"
	}
	ss.globalLiqs = want
	return ss.write(map[string]any{"op": op, "args": []any{map[string]any{"channel": "liquidation-orders", "instType": "SWAP"}}})
}

func (ss *session) stopPreparing(iid string) {
	if current := ss.preparing[iid]; current != nil {
		current.cancel()
		delete(ss.preparing, iid)
	}
}

func (ss *session) remove(iid string) {
	ss.stopPreparing(iid)
	delete(ss.pending, iid)
	delete(ss.active, iid)
	ss.s.mu.Lock()
	delete(ss.states(), iid)
	ss.s.mu.Unlock()
	ss.forget(ss.s.opt.Instruments[iid])
}

func (ss *session) prepare(ctx context.Context, iid string, delay time.Duration) {
	s := ss.s
	ctx, cancel := context.WithCancel(ctx)
	current := &preparation{cancel: cancel, subscribed: ss.s.clock.Now()}
	ss.preparing[iid] = current
	state := &memberState{conn: ss.id, endpoint: ss.g.endpoint, state: statePreparing, beat: &ss.beat}
	s.mu.Lock()
	if old := ss.states()[iid]; old != nil && !ss.g.depth {
		state.message = old.message
	}
	ss.states()[iid] = state
	s.mu.Unlock()
	answer := func(p prepared) {
		select {
		case ss.ready <- p:
		case <-ctx.Done():
		}
	}
	ss.task(func() error {
		if s.clock.Sleep(ctx, delay) != nil {
			return nil
		}
		member, err := s.prepareMember(ctx, iid, ss.g.depth)
		if err != nil {
			return err
		}
		answer(prepared{by: current, iid: iid, member: member})
		return nil
	}, func(err error) { answer(prepared{by: current, iid: iid, err: err}) })
}

func (s *Service) prepareMember(ctx context.Context, iid string, depth bool) (*stream.Member, error) {
	if !s.discovered(iid) {
		if err := s.discover(ctx, s.opt.Instruments[iid]); err != nil {
			return nil, err
		}
	}
	inst := s.instrument(iid)
	key := inst.Key()
	regularUSDM := key == "binance.usdm" && !depth
	book := books.New(inst, steady{s.clock}, s.clock.Now)
	member := &stream.Member{Inst: inst, Book: book, Bridging: !regularUSDM}
	if !strings.HasPrefix(key, "binance") || regularUSDM {
		return member, nil
	}
	snap, err := s.venues.Venue(inst, 0).DepthSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	precision := pytime.CollectionOnly
	if snap["E"] != nil {
		precision = pytime.Exact
	}
	if err := book.Snapshot(pyval.List(snap["bids"]), pyval.List(snap["asks"]), snap["lastUpdateId"], snap["E"], nil, precision); err != nil {
		return nil, err
	}
	return member, nil
}

func (ss *session) prepared(ctx context.Context, p prepared) {
	if ss.preparing[p.iid] != p.by || !ss.active[p.iid] {
		return
	}
	ss.stopPreparing(p.iid)
	if p.err != nil {
		ss.reset(ctx, p.iid, p.err)
		return
	}
	ss.connected(p)
	queued := ss.pending[p.iid]
	delete(ss.pending, p.iid)
	for _, payload := range queued {
		if err := ss.process(p.iid, payload); err != nil {
			ss.reset(ctx, p.iid, err)
			return
		}
	}
}

func (ss *session) connected(p prepared) {
	s, now := ss.s, ss.s.clock.Now()
	s.mu.Lock()
	state := ss.states()[p.iid]
	if state == nil {
		state = &memberState{endpoint: ss.g.endpoint, beat: &ss.beat}
		ss.states()[p.iid] = state
	}
	state.member, state.conn, state.state, state.connected = p.member, ss.id, stateConnected, now
	since, hot := s.hotSince[p.member.Inst.TokenID]
	s.mu.Unlock()
	if ss.g.depth {
		return
	}
	var hotSince *time.Time
	if hot {
		hotSince = &since
	}
	if bridge := s.seal.Connected(p.member.Inst, ss.id, maxTime(now, p.by.subscribed.Add(joinLag)), hotSince); bridge != nil {
		s.after(joinLag+repairLag, func(context.Context) { s.queueRepair(p.member.Inst, *bridge, "RECONNECT") })
	}
}

func (ss *session) reset(ctx context.Context, iid string, cause error) {
	s, now := ss.s, ss.s.clock.Now()
	inst, since := s.opt.Instruments[iid], ss.opened
	if state := ss.state(iid); state != nil && !state.connected.IsZero() {
		since = state.connected
	}
	if ss.g.depth {
		s.lost(inst, "ORDER_BOOK_STREAM", "STREAM_MEMBER_GAP", cause, &ss.opened, &now)
	} else {
		s.seal.Disconnected(inst, ss.id, "STREAM_MEMBER_GAP: "+cause.Error())
		s.lost(inst, "STREAM", "STREAM_MEMBER_GAP", cause, &since, &now)
	}
	ss.stopPreparing(iid)
	one := map[string]bool{iid: true}
	_ = ss.subscribe(ctx, one, false)
	_ = ss.subscribe(ctx, one, true)
	ss.pending[iid] = []any{}
	ss.prepare(ctx, iid, time.Second)
}
