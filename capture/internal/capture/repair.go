package capture

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const (
	repairLag      = 5 * time.Second
	joinLag        = 5 * time.Second
	repairParallel = 8

	sweepEvery, sweepSpan, sweepLag = 2 * time.Minute, time.Hour, 2 * time.Minute
)

func (s *Service) Repair(ctx context.Context, token string, start, end time.Time, budget time.Duration) (map[string]captureapi.Repaired, error) {
	leave, entered := s.enter()
	if !entered {
		return nil, ErrStopped
	}
	defer leave()
	if s.context() == nil {
		return nil, ErrStopped
	}
	if budget > 0 {
		limited, cancel := context.WithTimeout(ctx, budget)
		defer cancel()
		ctx = limited
	}
	found, err := s.repairWindows(ctx, token, start, end)
	if err != nil {
		return nil, err
	}
	if err := s.flushNow(ctx); err != nil {
		return nil, err
	}
	return found, nil
}

type phase struct {
	group    []*venue.Instrument
	lo, hi   time.Time
	reserved bool
}

func referenceRank(inst *venue.Instrument) int {
	if rank := slices.Index(ReferenceVenues, inst.Venue); rank >= 0 {
		return rank
	}
	return len(ReferenceVenues)
}

func phases(instruments []*venue.Instrument, lo, hi time.Time) []phase {
	var reference, spot, perps []*venue.Instrument
	for _, inst := range instruments {
		switch {
		case !inst.Spot():
			perps = append(perps, inst)
		case len(reference) == 0:
			reference = []*venue.Instrument{inst}
		case referenceRank(inst) < referenceRank(reference[0]):
			spot, reference[0] = append(spot, reference[0]), inst
		default:
			spot = append(spot, inst)
		}
	}
	recent := maxTime(lo, hi.Add(-ReferenceSpan))
	return []phase{{reference, recent, hi, true}, {spot, recent, hi, false}, {perps, recent, hi, false}, {instruments, lo, recent, false}}
}

func (s *Service) repairWindows(ctx context.Context, token string, start, end time.Time) (map[string]captureapi.Repaired, error) {
	lo := pytime.MinuteFloor(start)
	hi := pytime.MinuteFloor(minTime(end, s.clock.Now().Add(-repairLag)))
	results := map[string]captureapi.Repaired{}
	var mu sync.Mutex
	for _, ph := range phases(s.tokenInstruments(ctx, token), lo, hi) {
		err := together(s, ph.group, func(inst *venue.Instrument) {
			before, after := s.repairInstrument(ctx, inst, ph.lo, ph.hi, ph.reserved)
			mu.Lock()
			defer mu.Unlock()
			total := results[inst.ID]
			total.IncompleteBefore += before
			total.IncompleteAfter += after
			results[inst.ID] = total
		})
		if err != nil {
			return results, err
		}
	}
	return results, nil
}

func lasting(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), flushLimit)
}

func (s *Service) incompleteRuns(ctx context.Context, iid string, lo, hi time.Time) ([]span, map[int64]marketdata.FlowBar, error) {
	stored, err := s.series.FlowBars(ctx, iid, lo.Add(-time.Minute), hi)
	if err != nil {
		return nil, nil, err
	}
	bars := map[int64]marketdata.FlowBar{}
	for _, bar := range stored {
		bars[bar.MinuteStart.Unix()] = bar
	}
	var runs []span
	for m := lo; m.Before(hi); m = m.Add(time.Minute) {
		if !bars[m.Unix()].Complete {
			runs = extended(runs, m)
		}
	}
	return runs, bars, nil
}

func extended(runs []span, minute time.Time) []span {
	if n := len(runs); n > 0 && runs[n-1].end.Equal(minute) {
		runs[n-1].end = minute.Add(time.Minute)
		return runs
	}
	return append(runs, span{minute, minute.Add(time.Minute)})
}

func minutesIn(runs []span) int {
	total := 0
	for _, r := range runs {
		total += int(r.end.Sub(r.start) / time.Minute)
	}
	return total
}

func repairChunks(runs []span) []span {
	var chunks []span
	for _, r := range slices.Backward(runs) {
		for end := r.end; end.After(r.start); end = end.Add(-RepairChunk) {
			chunks = append(chunks, span{maxTime(r.start, end.Add(-RepairChunk)), end})
		}
	}
	return chunks
}

func (s *Service) listed(inst *venue.Instrument, end time.Time) bool {
	_, none := NoTradeHistory[inst.Venue]
	return !none && (inst.Venue != "bybit" || !end.Before(s.clock.Now().Add(-BybitRecent)))
}

func (s *Service) resume(ctx context.Context, inst *venue.Instrument, start time.Time, before marketdata.FlowBar) *checkpoint {
	cp := &checkpoint{since: start}
	if before.Complete {
		last, err := flow.LastTrade(before)
		if err != nil {
			s.warn("last trade unreadable", err, "instrument", inst.ID)
		} else if last != nil && last.TradeID != "" {
			cp.last = last
			return cp
		}
	}
	if inst.Venue == "kraken" {
		cp.last = s.krakenPredecessor(ctx, inst, start)
	}
	return cp
}

func (s *Service) chunkCheckpoint(ctx context.Context, inst *venue.Instrument, ch span, bars map[int64]marketdata.FlowBar) *checkpoint {
	cp := s.resume(ctx, inst, ch.start, bars[ch.start.Add(-time.Minute).Unix()])
	if inst.Venue == "coinbase" || inst.Venue == "okx" {
		following, stored, err := s.series.FlowBar(ctx, inst.ID, ch.end)
		if err == nil && stored && following.FirstTradeID != nil && *following.FirstTradeID != "" {
			cp.endCursor = *following.FirstTradeID
		}
	}
	return cp
}

func (s *Service) repairChunk(ctx context.Context, inst *venue.Instrument, ch span, cp *checkpoint, reserved bool) error {
	if !reserved {
		release, err := s.repairSlot(ctx)
		if err != nil {
			return err
		}
		defer release()
	}
	return s.backfill(ctx, inst, ch.end, cp)
}

func (s *Service) repairInstrument(ctx context.Context, inst *venue.Instrument, lo, hi time.Time, reserved bool) (before, after int) {
	if !hi.After(lo) {
		return 0, 0
	}
	first, cancel := lasting(ctx)
	defer cancel()
	runs, bars, err := s.incompleteRuns(first, inst.ID, lo, hi)
	if err != nil {
		s.warn("repair read failed", err, "instrument", inst.ID)
		return 0, 0
	}
	before = minutesIn(runs)
	if ctx.Err() != nil {
		return before, before
	}
	for _, ch := range repairChunks(runs) {
		if ctx.Err() != nil {
			break
		}
		if !s.listed(inst, ch.end) {
			continue
		}
		err := s.repairChunk(ctx, inst, ch, s.chunkCheckpoint(ctx, inst, ch, bars), reserved)
		if errors.Is(err, ErrStopped) {
			break
		}
		if err != nil {
			s.warn("repair failed", err, "instrument", inst.ID)
		}
		s.reportChunk(ctx, inst.ID, ch)
	}
	_ = s.flushNow(ctx)
	last, cancel := lasting(ctx)
	defer cancel()
	runs, bars, err = s.incompleteRuns(last, inst.ID, lo, hi)
	if err != nil {
		s.warn("repair read failed", err, "instrument", inst.ID)
		return before, before
	}
	s.recordReasons(inst, runs, bars)
	_ = s.flushNow(ctx)
	return before, minutesIn(runs)
}

func (s *Service) reportChunk(ctx context.Context, iid string, ch span) {
	left, _, err := s.incompleteRuns(ctx, iid, ch.start, ch.end)
	if err != nil {
		return
	}
	total := minutesIn([]span{ch})
	s.log.Info("repair", "instrument", iid, "start", pytime.ISO(ch.start), "end", pytime.ISO(ch.end),
		"complete_minutes", total-minutesIn(left), "minutes", total)
}

func finalReason(inst *venue.Instrument) string {
	if reason := NoTradeHistory[inst.Venue]; reason != "" {
		return reason
	}
	if inst.Venue == "bybit" {
		return BybitLimit
	}
	return RepairIncomplete
}

func (s *Service) recordReasons(inst *venue.Instrument, runs []span, bars map[int64]marketdata.FlowBar) {
	reason := finalReason(inst)
	for _, r := range runs {
		for m := r.start; m.Before(r.end); m = m.Add(time.Minute) {
			if bar, stored := bars[m.Unix()]; stored && bar.GapReason == nil {
				bar.GapReason = &reason
				s.rewrite(flow.KeyOf(inst.ID, m), bar)
			}
		}
	}
}

func (s *Service) startupRepairs(ctx context.Context, targets []rows.Target, started time.Time) {
	windows := map[string]span{}
	var order []string
	for _, target := range targets {
		around := span{target.Anchor.Add(-WindowBefore), target.Anchor.Add(WindowAfter)}
		if w, seen := windows[target.TokenID]; seen {
			around = span{minTime(w.start, around.start), maxTime(w.end, around.end)}
		} else {
			order = append(order, target.TokenID)
		}
		windows[target.TokenID] = around
	}
	for _, token := range order {
		if ctx.Err() != nil {
			return
		}
		lo, hi := windows[token].start, minTime(started, windows[token].end)
		s.log.Info("startup repair", "token", token, "start", pytime.ISO(lo), "end", pytime.ISO(hi))
		s.repairUnrepaired(ctx, token, pytime.MinuteFloor(lo), pytime.MinuteFloor(hi), false)
	}
}

func (s *Service) unrepaired(ctx context.Context, iid string, lo, hi time.Time) []span {
	if !hi.After(lo) {
		return nil
	}
	runs, bars, err := s.incompleteRuns(ctx, iid, lo, hi)
	if err != nil {
		if ctx.Err() == nil {
			s.warn("repair read failed", err, "instrument", iid)
		}
		return nil
	}
	var found []span
	for _, r := range runs {
		for m := r.start; m.Before(r.end); m = m.Add(time.Minute) {
			if bar := bars[m.Unix()]; bar.GapReason == nil || !sourceLimit(*bar.GapReason) {
				found = extended(found, m)
			}
		}
	}
	return found
}

func sourceLimit(reason string) bool {
	if reason == BybitLimit {
		return true
	}
	for _, r := range NoTradeHistory {
		if reason == r {
			return true
		}
	}
	return false
}

func (s *Service) repairUnrepaired(ctx context.Context, token string, lo, hi time.Time, reserved bool) {
	_ = together(s, s.tokenInstruments(ctx, token), func(inst *venue.Instrument) {
		gaps := s.unrepaired(ctx, inst.ID, lo, hi)
		if len(gaps) == 0 {
			return
		}
		select {
		case s.repairGate <- struct{}{}:
		case <-ctx.Done():
			return
		}
		defer func() { <-s.repairGate }()
		for _, gap := range slices.Backward(gaps) {
			if ctx.Err() != nil {
				return
			}
			s.log.Info("gap repair", "instrument", inst.ID, "start", pytime.ISO(gap.start), "end", pytime.ISO(gap.end))
			s.repairInstrument(ctx, inst, gap.start, gap.end, reserved)
		}
	})
}

func (s *Service) sweep(ctx context.Context) {
	if !s.leading() {
		return
	}
	s.mu.Lock()
	tokens := make([]string, 0, len(s.hotSince))
	for token := range s.hotSince {
		tokens = append(tokens, token)
	}
	s.mu.Unlock()
	slices.Sort(tokens)
	hi := pytime.MinuteFloor(s.clock.Now().Add(-sweepLag))
	_ = together(s, tokens, func(token string) {
		s.repairUnrepaired(ctx, token, hi.Add(-sweepSpan), hi, true)
	})
}
