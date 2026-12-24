package capture

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
)

const klinePage = 240 * time.Minute

func (s *Service) completeKlines(ctx context.Context, iid string, first, last, end time.Time) (map[int64]bool, error) {
	candles, err := s.series.Klines(ctx, iid, first, last)
	if err != nil {
		return nil, err
	}
	found := map[int64]bool{}
	for _, candle := range candles {
		if candle.Complete && !candle.OpenTime.Add(time.Minute).After(end) {
			found[candle.OpenTime.Unix()] = true
		}
	}
	return found, nil
}

func allMinutes(found map[int64]bool, lo, hi time.Time) bool {
	for t := lo; t.Before(hi); t = t.Add(time.Minute) {
		if !found[t.Unix()] {
			return false
		}
	}
	return true
}

func (s *Service) backfillKlines(ctx context.Context, inst *venue.Instrument, start, end time.Time, includeReference bool, kind string) (complete bool, err error) {
	first, last := start, pytime.MinuteFloor(end)
	if includeReference {
		first = pytime.MinuteFloor(start).Add(-time.Minute)
	}
	found, err := s.completeKlines(ctx, inst.ID, first, last, end)
	if err != nil {
		return false, err
	}
	v := s.venues.Venue(inst, 1)
	for lo := first; !lo.Add(time.Minute).After(last); lo = lo.Add(klinePage) {
		hi := minTime(lo.Add(klinePage), last)
		if allMinutes(found, lo, hi) {
			continue
		}
		candles, err := v.Klines(ctx, &lo, &hi)
		if err == nil {
			err = s.storeKlines(inst, candles, first, last)
		} else if ctx.Err() != nil {
			return false, ErrStopped
		}
		if err != nil {
			s.failed(inst, kind, err, &lo, &hi)
		}
	}
	_ = s.flush(ctx)
	if found, err = s.completeKlines(ctx, inst.ID, first, last, end); err != nil {
		return false, err
	}
	return !first.Add(time.Minute).After(last) && allMinutes(found, first, last), nil
}

func (s *Service) storeKlines(inst *venue.Instrument, candles []any, first, last time.Time) error {
	for _, raw := range candles {
		candle, err := normalize.KlineRecord(inst, raw, s.clock.Now(), s.fx)
		if err != nil {
			return err
		}
		if !candle.OpenTime.Before(first) && candle.OpenTime.Before(last) {
			s.points.StoreKline(candle)
		}
	}
	return nil
}

func (s *Service) benchmark(symbol string) *venue.Instrument {
	var best *venue.Instrument
	for _, iid := range s.opt.Order {
		inst := s.opt.Instruments[iid]
		if inst == nil || !inst.Active || !inst.Spot() || text(s.opt.Tokens[inst.TokenID]["symbol"]) != symbol {
			continue
		}
		if best == nil || benchmarkLess(inst, best) {
			best = inst
		}
	}
	return best
}

func (s *Service) backfillBenchmarkKlines(ctx context.Context, anchor time.Time) (complete bool) {
	complete = true
	for _, symbol := range []string{"BTC", "ETH"} {
		best := s.benchmark(symbol)
		if best == nil {
			continue
		}
		unlock := s.contextLock(best.ID)
		loaded, err := s.backfillKlines(ctx, best, anchor.Add(-24*time.Hour), anchor, true, "PRE_EVENT_KLINES")
		unlock()
		if err != nil {
			if ctx.Err() == nil {
				s.warn("benchmark candles not loaded", err, "instrument", best.ID)
			}
			complete = false
			continue
		}
		complete = complete && loaded
	}
	return complete
}

func benchmarkLess(a, b *venue.Instrument) bool {
	ka, kb := a.Key() != "binance.spot", b.Key() != "binance.spot"
	if ka != kb {
		return !ka
	}
	return a.ID < b.ID
}
