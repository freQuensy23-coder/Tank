package capture

import (
	"context"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
)

const pollsShown = 5

type pollKinds struct{ derivatives, klines, ticker bool }

func (s *Service) poll(ctx context.Context, iid string, kinds pollKinds, priority int) {
	inst := s.resolved(ctx, iid)
	if err := s.fxRate(ctx, inst); err != nil {
		s.failed(inst, "QUOTE_FX", err, nil, nil)
	}
	v := s.venues.Venue(inst, priority)
	if kinds.derivatives && !inst.Spot() {
		s.polled(inst, "DERIVATIVES", func() error { return s.pollDerivatives(ctx, inst, v) })
	}
	if kinds.klines {
		s.polled(inst, "KLINES", func() error { return s.pollKlines(ctx, inst, v) })
	}
	if kinds.ticker {
		s.polled(inst, "TICKER", func() error {
			raw, err := v.Ticker(ctx)
			if err != nil {
				return err
			}
			return s.points.Ticker(inst, raw)
		})
	}
}

func (s *Service) polled(inst *venue.Instrument, kind string, run func() error) {
	if err := Guard(run); err != nil {
		s.failed(inst, kind, err, nil, nil)
	}
}

func (s *Service) pollKlines(ctx context.Context, inst *venue.Instrument, v Venue) error {
	candles, err := v.Klines(ctx, nil, nil)
	if err != nil {
		return err
	}
	polled := pytime.ISO(s.clock.Now())
	for _, raw := range candles {
		candle, err := normalize.KlineRecord(inst, raw, s.clock.Now(), s.fx)
		if err != nil {
			return err
		}
		s.points.StoreKline(candle)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	polls := append(s.klinesPolled[inst.ID], polled)
	s.klinesPolled[inst.ID] = polls[max(0, len(polls)-pollsShown):]
	return nil
}

func (s *Service) PollOnce(ctx context.Context, iid string) {
	s.poll(ctx, iid, pollKinds{derivatives: true, klines: true, ticker: true}, 0)
}

func threshold(o *Options, name string, seconds float64) time.Duration {
	return secondsOf(o.Threshold(name, seconds))
}

func secondsOf(seconds float64) time.Duration {
	return time.Duration(seconds * float64(time.Second))
}

type due struct{ derivatives, ticker, audit time.Duration }

func (s *Service) instrumentLoop(ctx context.Context, inst *venue.Instrument) {
	next := due{audit: s.clock.Mono() + s.auditOffset(inst.ID)}
	for ctx.Err() == nil {
		started := s.clock.Mono()
		_ = s.guarded("capture step panicked", func() error {
			s.instrumentStep(ctx, inst, &next, started)
			return nil
		}, "instrument", inst.ID)
		wait := threshold(&s.opt, "base_kline_interval_s", 60) - (s.clock.Mono() - started)
		if s.clock.Sleep(ctx, max(wait, time.Second)) != nil {
			return
		}
	}
}

func (s *Service) instrumentStep(ctx context.Context, inst *venue.Instrument, next *due, started time.Duration) {
	_, hot := s.hot(inst.TokenID)
	derivatives := started >= next.derivatives && !hot
	ticker := started >= next.ticker && !hot
	s.poll(ctx, inst.ID, pollKinds{derivatives: derivatives, klines: true, ticker: ticker}, 0)
	if s.clock.Mono() >= next.audit && s.auditKlines(ctx, inst) {
		next.audit = s.clock.Mono() + threshold(&s.opt, "kline_audit_interval_s", 3600)
	}
	if derivatives {
		next.derivatives = s.clock.Mono() + threshold(&s.opt, "base_oi_funding_interval_s", 300)
	}
	if ticker {
		next.ticker = cadenceDue(started, s.opt.Threshold("base_ticker_interval_s", 300))
	}
}

func cadenceDue(started time.Duration, seconds float64) time.Duration {
	return started + secondsOf(seconds)
}

func (s *Service) auditOffset(iid string) time.Duration {
	slot := max(0, slices.Index(s.opt.Order, iid))
	interval := s.opt.Threshold("kline_audit_interval_s", 3600)
	return time.Minute + secondsOf(interval*float64(slot)/float64(max(len(s.opt.Order), 1)))
}

func (s *Service) auditKlines(ctx context.Context, inst *venue.Instrument) bool {
	select {
	case s.slots <- struct{}{}:
	default:
		return false
	}
	defer func() { <-s.slots }()
	now := pytime.MinuteFloor(s.clock.Now())
	_, err := s.backfillKlines(ctx, s.instrument(inst.ID), now.Add(-25*time.Hour), now, false, "KLINES_GAP")
	if err != nil && !errors.Is(err, ErrStopped) {
		s.failed(inst, "KLINES_GAP", err, nil, nil)
	}
	return true
}

func gridWait(now time.Time, interval, offset float64) time.Duration {
	at := float64(now.UnixMicro()) / 1e6
	return secondsOf(max(interval-math.Mod(at-offset, interval), 0.01))
}

func (s *Service) hotGrid(ctx context.Context, inst *venue.Instrument, interval, offset float64, kinds pollKinds) {
	for ctx.Err() == nil {
		if _, hot := s.hot(inst.TokenID); hot {
			_ = s.guarded("capture step panicked", func() error {
				limited, cancel := context.WithTimeout(ctx, secondsOf(interval))
				defer cancel()
				s.poll(limited, inst.ID, kinds, -1)
				return nil
			}, "instrument", inst.ID)
		}
		if s.clock.Sleep(ctx, gridWait(s.clock.Now(), interval, offset)) != nil {
			return
		}
	}
}
