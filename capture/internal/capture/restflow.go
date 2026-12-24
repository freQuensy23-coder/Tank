package capture

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
)

const dayBefore = " day before"

type checkpoint struct {
	since        time.Time
	last         *flow.TradePoint
	endCursor    any
	handoffRetry int
}

func (c *checkpoint) lastID() string {
	if c == nil || c.last == nil {
		return ""
	}
	return c.last.TradeID
}

func (s *Service) backfill(ctx context.Context, inst *venue.Instrument, anchor time.Time, cp *checkpoint) error {
	first := cp == nil
	lane := inst.ID
	if first {
		lane += dayBefore
	}
	unlock := s.flowLock(lane)
	defer unlock()
	start, end, priority := anchor.Add(-WindowBefore), anchor, 1
	captureStart := start.Add(-time.Minute)
	if !first {
		start, captureStart, priority = cp.since, cp.since, 0
	}
	s.registerBoundaries([]string{inst.ID}, end, &start)
	v := s.venues.Venue(inst, priority)
	rf := newRESTFlow(s, inst, start, end)
	info := s.page(ctx, inst, v, rf, start, end, captureStart, cp)
	if info.err != nil {
		if ctx.Err() != nil {
			return ErrStopped
		}
		s.failed(inst, "PRE_EVENT_FLOW", info.err, &start, &end)
	}
	if first {
		s.findReference(ctx, inst, v, rf, start, info)
	}
	if s.krakenContinues(inst, start, cp, info) {
		info.proven = append(info.proven, info.krakenFwd...)
	}
	if first {
		s.reportWindows(inst, start, end, info)
	} else if !rangesCover(info.proven, start, end) {
		s.gap(inst, "RECONNECT", "CHECKPOINT_RANGE_NOT_EXHAUSTED", &start, &end)
	}
	rf.finish()
	if rf.err != nil {
		s.failed(inst, "PRE_EVENT_FLOW", rf.err, &start, &end)
	}
	gaps := s.persistRESTFlow(ctx, inst, rf, start, info.proven, cp)
	if !first {
		s.retryHandoff(inst, end, cp, gaps, info)
	}
	_, err := s.backfillKlines(ctx, inst, start, end, first, "PRE_EVENT_KLINES")
	if err != nil && ctx.Err() != nil {
		return ErrStopped
	}
	return err
}

func (s *Service) findReference(ctx context.Context, inst *venue.Instrument, v Venue, rf *restFlow, start time.Time, info pagingInfo) {
	key := inst.Key()
	binance := strings.HasPrefix(key, "binance")
	if info.reference != nil && !binance {
		s.recordReference(inst, start, info.reference, "REST_ENUMERATION")
	}
	if key == "binance.spot" && info.firstWindow == nil {
		s.binanceEndBound(ctx, inst, v, rf, start)
	}
	if binance && info.firstWindow != nil {
		s.binancePredecessor(ctx, inst, v, rf, start, info.firstWindow)
	}
	if key == "kraken.spot" {
		if _, found := s.seal.ReferenceAt(inst.ID, start); !found {
			s.krakenReference(ctx, inst, v, rf, start)
		}
	}
}

func (s *Service) krakenContinues(inst *venue.Instrument, start time.Time, cp *checkpoint, info pagingInfo) bool {
	next := info.firstWindow
	if next == nil {
		next = info.firstAfter
	}
	if len(info.krakenFwd) == 0 || next == nil {
		return false
	}
	previous := cp.lastID()
	if cp == nil {
		if point, found := s.seal.ReferenceAt(inst.ID, start); found && point.LastTrade != nil {
			previous = point.LastTrade.TradeID
		}
	}
	first, listed := intID(next.TradeID)
	last, stored := intID(previous)
	return listed && stored && first == last+1
}

func (s *Service) reportWindows(inst *venue.Instrument, start, end time.Time, info pagingInfo) {
	limit := ""
	if inst.VenueName() == "bybit" {
		limit = " (" + BybitLimit + ")"
	}
	for _, hours := range []int{24, 4, 1} {
		lo := end.Add(-time.Duration(hours) * time.Hour)
		if !rangesCover(info.proven, lo, end) {
			s.gap(inst, "PRE_EVENT_FLOW", fmt.Sprintf("%dh window not fully covered by retained REST trades%s", hours, limit), &lo, &end)
		}
	}
	if _, found := s.seal.ReferenceAt(inst.ID, start); !found {
		lo := start.Add(-time.Minute)
		s.gap(inst, "PRE24_REFERENCE", "NO_RETAINED_TRADE_BEFORE_PRE24_START", &lo, &start)
	}
}

func (s *Service) retryHandoff(inst *venue.Instrument, end time.Time, cp *checkpoint, gaps []gapPair, info pagingInfo) {
	var before *normalize.Trade
	for _, g := range gaps {
		id, ok := intID(g.after.TradeID)
		if info.restLastSet && (!ok || id <= info.restLast) {
			continue
		}
		if before == nil || idLess(g.before.TradeID, before.TradeID) {
			before = g.before
		}
		end = maxTime(end, g.after.TS.Add(time.Millisecond))
	}
	if before == nil || cp.handoffRetry >= HandoffRetries {
		return
	}
	s.after(HandoffRetry, func(ctx context.Context) {
		if err := s.handoff(ctx, inst, before.TS, end, cp.handoffRetry+1); err != nil && !errors.Is(err, ErrStopped) {
			s.warn("handoff retry failed", err, "instrument", inst.ID)
		}
	})
}

func (s *Service) handoff(ctx context.Context, inst *venue.Instrument, before, end time.Time, attempt int) error {
	since := pytime.MinuteFloor(before)
	previous, _, err := s.series.FlowBar(ctx, inst.ID, since.Add(-time.Minute))
	if err != nil {
		return err
	}
	retry := s.resume(ctx, inst, since, previous)
	retry.handoffRetry = attempt
	return s.backfill(ctx, inst, end, retry)
}

func (r *restFlow) minutes() []int64 { return slices.Sorted(maps.Keys(r.built)) }

func (s *Service) printBefore(inst *venue.Instrument, start time.Time, cp *checkpoint) *normalize.Trade {
	var point *flow.TradePoint
	if cp != nil {
		point = cp.last
	}
	if point == nil {
		if stored, found := s.seal.ReferenceAt(inst.ID, start); found {
			point = stored.LastTrade
		}
	}
	if point == nil || point.TradeID == "" {
		return nil
	}
	return &normalize.Trade{TradeID: point.TradeID, TS: point.TS}
}

func (r *restFlow) joinMinutes(previous *normalize.Trade) (found []gapPair) {
	for _, m := range r.minutes() {
		b := r.built[m]
		if previous != nil && b.first != nil && r.ids && b.first.TradeID != previous.TradeID {
			next, ok1 := intID(b.first.TradeID)
			last, ok2 := intID(previous.TradeID)
			if ok1 && ok2 && next != last+1 {
				b.gaps = append([]gapPair{{previous, b.first}}, b.gaps...)
			}
		}
		if b.last != nil {
			previous = b.last
		}
		found = append(found, b.gaps...)
	}
	return found
}

func (s *Service) persistRESTFlow(ctx context.Context, inst *venue.Instrument, rf *restFlow, start time.Time, proven []span, cp *checkpoint) []gapPair {
	if len(proven) == 0 {
		return nil
	}
	now := s.clock.Now()
	var proofs []flow.Proof
	for _, p := range proven {
		proofs = append(proofs, flow.Proof{Start: p.start, End: p.end, Complete: true, Source: sourceREST, Observed: now})
	}
	found := rf.joinMinutes(s.printBefore(inst, start, cp))
	for _, g := range found {
		lo, hi := g.before.TS, g.after.TS
		proofs = append(proofs, flow.Proof{Start: lo, End: hi.Add(time.Microsecond), Source: "REST", Reason: "REST_TRADE_ID_GAP", Observed: now})
		s.gap(inst, "TRADE_INTEGRITY", "REST_TRADE_ID_GAP", &lo, &hi)
	}
	for _, m := range rf.minutes() {
		if ctx.Err() != nil {
			return found
		}
		b := rf.built[m]
		minute := b.key.MinuteTime()
		var mine []flow.Proof
		for _, p := range proofs {
			if p.Start.Before(minute.Add(time.Minute)) && p.End.After(minute) {
				mine = append(mine, p)
			}
		}
		if len(b.gaps) > 0 {
			b.bar.GapReason = "REST_TRADE_ID_GAP"
		}
		if !s.seal.Rebuilt(b.key, b.bar, mine, now) {
			b.bar.Coverage = mine
			s.rewrite(b.key, s.recordBuilt(b, now))
		}
	}
	return found
}

func (s *Service) recordBuilt(b *minuteBuild, now time.Time) marketdata.FlowBar {
	minute := b.key.MinuteTime()
	complete := flow.Covered(minute, minute.Add(time.Minute), b.bar.Coverage) && b.bar.GapReason == ""
	acc := flow.New()
	acc.Bars[b.key] = b.bar
	references, boundaries := s.seal.References(b.key)
	acc.References = references
	if boundaries != nil {
		acc.Boundaries[b.key] = boundaries
	}
	return explained(acc.Record(b.key, &complete, now), minute, b.bar.Coverage)
}

func (s *Service) rewrite(key flow.Key, row marketdata.FlowBar) {
	s.seal.Rewritten(key)
	s.points.PutFlow(row)
}
