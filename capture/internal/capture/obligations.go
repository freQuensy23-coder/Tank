package capture

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

const (
	windowsExcluded = "INCOMPLETE_VENUE_WINDOWS_EXCLUDED"

	recordRetry    = time.Second
	recordRetryMax = 30 * time.Second
)

var boundaryOffsets = []time.Duration{
	-24 * time.Hour, -4 * time.Hour, -time.Hour, 15 * time.Minute, time.Hour, 4 * time.Hour, 24 * time.Hour, 72 * time.Hour,
}

type orderKey struct {
	event, token string
	anchor       int64
}

func keyOf(target rows.Target) orderKey {
	return orderKey{target.EventID, target.TokenID, target.Anchor.UnixMicro()}
}

func active(target rows.Target, now time.Time) bool {
	return target.ExpiresAt == nil || target.ExpiresAt.After(now)
}

func (s *Service) obligations(ctx context.Context) {
	due, err := s.orders.DueBackfills(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.warn("due backfills unreadable", err)
		}
		return
	}
	now, wanted := s.clock.Now(), false
	for _, target := range due {
		if active(target, now) {
			wanted = true
		} else if wanted {
			return
		}
		if s.oblige(keyOf(target)) {
			s.spawn(func(ctx context.Context) { s.runObligation(ctx, target) })
		}
	}
}

func (s *Service) oblige(key orderKey) (first bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.obliged[key] {
		return false
	}
	s.obliged[key] = true
	return true
}

func (s *Service) discharge(key orderKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.obliged, key)
}

func (s *Service) persistently(ctx context.Context, message string, target rows.Target, write func(ctx context.Context) (bool, error)) (done bool) {
	for attempt := 1; ctx.Err() == nil; attempt++ {
		done, err := write(ctx)
		if err == nil {
			return done
		}
		if ctx.Err() != nil {
			return false
		}
		s.warn(message, err, "event", target.EventID, "token", target.TokenID)
		if s.clock.Sleep(ctx, workloop.Delay(attempt, recordRetry, recordRetryMax)) != nil {
			return false
		}
	}
	return false
}

func (s *Service) runObligation(ctx context.Context, target rows.Target) {
	defer s.discharge(keyOf(target))
	key := capturedb.TargetKey{EventID: target.EventID, TokenID: target.TokenID, Anchor: target.Anchor}
	claimed := s.persistently(ctx, "backfill not claimed", target, func(ctx context.Context) (bool, error) {
		return s.orders.ClaimBackfill(ctx, key)
	})
	if !claimed {
		return
	}
	status, reason := rows.BackfillFailed, ""
	err := s.guarded("backfill panicked", func() (err error) {
		status, reason, err = s.loadWindows(ctx, target)
		return err
	}, "event", target.EventID, "token", target.TokenID)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		status, reason = rows.BackfillFailed, err.Error()
	}
	recorded := s.persistently(ctx, "backfill result not recorded", target, func(ctx context.Context) (bool, error) {
		return s.orders.FinishBackfill(ctx, key, status, reason)
	})
	if !recorded && ctx.Err() == nil {
		s.log.Info("backfill order moved while it ran", "event", target.EventID, "token", target.TokenID)
		s.Wake()
	}
}

func (s *Service) loadWindows(ctx context.Context, target rows.Target) (rows.BackfillStatus, string, error) {
	anchor := target.Anchor
	instruments := s.tokenInstruments(ctx, target.TokenID)
	ids := make([]string, len(instruments))
	for i, inst := range instruments {
		ids[i] = inst.ID
	}
	for _, offset := range boundaryOffsets {
		begin := anchor.Add(min(offset, 0))
		s.registerBoundaries(ids, anchor.Add(max(offset, 0)), &begin)
	}
	ready := s.backfillBenchmarkKlines(ctx, anchor) && len(instruments) > 0
	err := together(s, instruments, func(inst *venue.Instrument) {
		release, err := s.repairSlot(ctx)
		if err != nil {
			return
		}
		defer release()
		if err := s.backfill(ctx, inst, anchor, nil); err != nil && ctx.Err() == nil {
			s.warn("pre-event backfill failed", err, "instrument", inst.ID)
		}
	})
	if err != nil || ctx.Err() != nil {
		return "", "", err
	}
	end := minTime(s.clock.Now(), anchor.Add(WindowAfter))
	if _, err := s.repairWindows(ctx, target.TokenID, anchor.Add(-WindowBefore), end); err != nil {
		return "", "", err
	}
	_ = s.flushNow(ctx)
	for _, inst := range instruments {
		ready = ready && s.windowComplete(ctx, inst, anchor)
	}
	if !ready {
		return rows.BackfillPartial, windowsExcluded, nil
	}
	return rows.BackfillComplete, "", nil
}

func (s *Service) tokenInstruments(ctx context.Context, token string) []*venue.Instrument {
	var found []*venue.Instrument
	for _, iid := range s.opt.Order {
		if inst := s.opt.Instruments[iid]; inst != nil && inst.TokenID == token && inst.Active {
			found = append(found, s.resolved(ctx, iid))
		}
	}
	return found
}

func (s *Service) resolved(ctx context.Context, iid string) *venue.Instrument {
	if !s.discovered(iid) {
		if err := s.discover(ctx, s.opt.Instruments[iid]); err != nil && ctx.Err() == nil {
			s.failed(s.opt.Instruments[iid], "METADATA", err, nil, nil)
		}
	}
	return s.instrument(iid)
}

func completeCount[T marketdata.Row](found []T, complete func(T) bool) int {
	count := 0
	for _, row := range found {
		if complete(row) {
			count++
		}
	}
	return count
}

func (s *Service) windowComplete(ctx context.Context, inst *venue.Instrument, anchor time.Time) bool {
	start := anchor.Add(-WindowBefore)
	lo, hi := pytime.MinuteFloor(start), pytime.MinuteFloor(anchor)
	if start.After(lo) {
		lo = lo.Add(time.Minute)
	}
	expected := int(hi.Sub(lo) / time.Minute)
	bars, err := s.series.FlowBars(ctx, inst.ID, lo, hi)
	if err != nil {
		s.warn("coverage unreadable", err, "instrument", inst.ID)
		return false
	}
	candles, err := s.series.Klines(ctx, inst.ID, lo, hi)
	if err != nil {
		s.warn("coverage unreadable", err, "instrument", inst.ID)
		return false
	}
	if completeCount(bars, func(b marketdata.FlowBar) bool { return b.Complete }) != expected ||
		completeCount(candles, func(k marketdata.Kline) bool { return k.Complete }) != expected {
		return false
	}
	return !inst.Spot() || s.hasReference(ctx, inst, start)
}

func (s *Service) hasReference(ctx context.Context, inst *venue.Instrument, boundary time.Time) bool {
	minute := pytime.MinuteFloor(boundary)
	bars, err := s.series.FlowBars(ctx, inst.ID, minute.Add(-time.Minute), minute.Add(time.Minute))
	if err != nil {
		s.warn("coverage unreadable", err, "instrument", inst.ID)
		return false
	}
	for _, bar := range bars {
		points, err := flow.References(bar)
		if err != nil {
			s.warn("reference points unreadable", err, "instrument", inst.ID)
			continue
		}
		for _, point := range points {
			at, err := pytime.Parse(point.Boundary)
			if err == nil && point.Complete && point.LastTrade != nil && at.Equal(boundary) {
				return true
			}
		}
	}
	return false
}
