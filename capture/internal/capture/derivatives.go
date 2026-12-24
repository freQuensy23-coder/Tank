package capture

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/points"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pyjson"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
)

func (s *Service) fresh(iid, kind string, rows []any, stamp func(map[string]any) any) (*time.Time, []any) {
	key := [2]string{iid, kind}
	s.mu.Lock()
	last, seen := s.history[key]
	type timed struct {
		at  time.Time
		row any
	}
	var all []timed
	var newest time.Time
	for _, r := range rows {
		at, err := pytime.Parse(stamp(pyval.Map(r)))
		if err != nil {
			continue
		}
		all = append(all, timed{at, r})
		if at.After(newest) {
			newest = at
		}
	}
	if len(all) > 0 {
		if !seen || newest.After(last) {
			s.history[key] = newest
		}
	}
	s.mu.Unlock()
	if !seen {
		return nil, rows
	}
	var older *time.Time
	var out []any
	for _, t := range all {
		if !t.at.After(last) {
			if older == nil || t.at.After(*older) {
				at := t.at
				older = &at
			}
		} else {
			out = append(out, t.row)
		}
	}
	return older, out
}

func settledStamp(r map[string]any) any {
	for _, k := range []string{"fundingTime", "fundingRateTimestamp", "time"} {
		if v, ok := r[k]; ok {
			return v
		}
	}
	return nil
}

type polledOI struct{ histories, current []any }

func splitOI(found []any) (split polledOI) {
	for _, row := range found {
		fields := pyval.Map(row)
		if fields["timestamp"] != nil && !pyval.Has(fields, "time") {
			split.histories = append(split.histories, row)
		} else {
			split.current = append(split.current, row)
		}
	}
	return split
}

func (s *Service) pollDerivatives(ctx context.Context, inst *venue.Instrument, v Venue) error {
	found, err := v.Derivatives(ctx)
	if err != nil {
		return err
	}
	if found.Interval != nil && text(inst.FundingIntervalH) != text(found.Interval) {
		s.setMetadata(inst.ID, "funding_interval_h", found.Interval)
		inst.FundingIntervalH = found.Interval
	}
	now := pytime.ISO(s.clock.Now())
	if err := s.saveOI(inst, found, now); err != nil {
		return err
	}
	if err := s.saveCurrent(inst, found, now); err != nil {
		return err
	}
	return s.saveSettled(inst, found.Settled)
}

func (s *Service) saveOI(inst *venue.Instrument, found *Derivatives, now string) error {
	split := splitOI(found.OI)
	_, fresh := s.fresh(inst.ID, "oi", split.histories, func(m map[string]any) any { return m["timestamp"] })
	for _, row := range append(split.current, fresh...) {
		raw := pyval.Map(row)
		observed := pyval.GetOr(raw, "_capture_observed_at", now)
		if err := s.points.OI(inst, raw, normalize.OIOptions{Mark: found.Mark, MarkTS: observed}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) saveCurrent(inst *venue.Instrument, found *Derivatives, now string) error {
	if found.Current == nil {
		return nil
	}
	if found.Mark != nil {
		observed := pyval.GetOr(found.Current, "_capture_observed_at", now)
		err := s.points.SaveMark(inst, points.MarkInput{
			Price: found.Mark, TS: observed,
			Index:   pyval.GetOr(found.Current, "indexPrice", found.Current["oraclePx"]),
			IndexTS: pyval.GetOr(found.Current, "index_time", observed), IndexFromVenueClock: pyval.Truthy(found.Current["index_time"]),
			Persist: true,
		})
		if err != nil {
			return err
		}
	}
	return s.points.Funding(inst, found.Current, normalize.KindEstimate, found.Interval, false)
}

type settlement struct {
	at  time.Time
	raw map[string]any
}

func (s *Service) saveSettled(inst *venue.Instrument, found []any) error {
	previous, unseen := s.fresh(inst.ID, "settled", found, settledStamp)
	settled := make([]settlement, 0, len(unseen))
	for _, row := range unseen {
		raw := pyval.Map(row)
		at, err := pytime.Parse(settledStamp(raw))
		if err != nil {
			return err
		}
		settled = append(settled, settlement{at, raw})
	}
	sort.SliceStable(settled, func(i, j int) bool { return settled[i].at.Before(settled[j].at) })
	for _, row := range settled {
		var interval any
		switch {
		case previous != nil:
			interval = hoursBetween(*previous, row.at)
		case inst.Key() == "hyperliquid.perp":
			interval = pydec.FromInt(1)
		}
		at := row.at
		previous = &at
		if interval == nil {
			s.gap(inst, "FUNDING_INTERVAL", "Oldest settled funding interval unobserved", &at, &at)
			continue
		}
		if err := s.points.Funding(inst, row.raw, normalize.KindSettled, interval, false); err != nil {
			return err
		}
	}
	return nil
}

func hoursBetween(previous, stamp time.Time) pydec.Dec {
	seconds := stamp.Sub(previous).Seconds()
	text, _ := floatText(seconds)
	return pydec.MustDiv(pydec.MustParse(text), pydec.FromInt(3600), pydec.DefaultPrec)
}

func floatText(f float64) (string, error) {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return "0", nil
	}
	return pyjson.FloatRepr(f)
}

const historyPages = 1000

func (s *Service) oiHistoryLoop(ctx context.Context) {
	days := int(s.opt.Threshold("historical_lookback_days", 90))
	for ctx.Err() == nil {
		_ = s.guarded("capture step panicked", func() error {
			s.oiHistoryPass(ctx, days)
			return nil
		})
		if s.clock.Sleep(ctx, 24*time.Hour) != nil {
			return
		}
	}
}

func (s *Service) oiHistoryPass(ctx context.Context, days int) {
	end := s.clock.Now()
	start := end.Add(-time.Duration(days) * 24 * time.Hour)
	for _, inst := range s.activeInstruments() {
		if ctx.Err() != nil {
			return
		}
		if inst.Key() != "bybit.linear" {
			continue
		}
		first, stored, err := s.series.EarliestReading(ctx, inst.ID, marketdata.OI, marketdata.RestSource(marketdata.OIBybit, false), start, end)
		if err != nil {
			s.warn("open interest history unreadable", err, "instrument", inst.ID)
			continue
		}
		upto := end
		if stored {
			upto = first.Add(-time.Second)
		}
		if upto.After(start) {
			s.oiHistory(ctx, inst, start, upto)
		}
	}
}

func (s *Service) oiHistory(ctx context.Context, inst *venue.Instrument, start, upto time.Time) {
	v, cursor := s.venues.Venue(inst, 2), ""
	for range historyPages {
		found, next, err := v.OIHistory(ctx, start, upto, cursor)
		if err != nil {
			s.failed(inst, "HISTORICAL_OI", err, &start, &upto)
			return
		}
		for _, raw := range found {
			if err := s.points.OI(inst, pyval.Map(raw), normalize.OIOptions{}); err != nil {
				s.failed(inst, "HISTORICAL_OI", err, &start, &upto)
				break
			}
		}
		_ = s.flush(ctx)
		if len(found) == 0 || next == "" {
			return
		}
		cursor = next
	}
}
