package capture

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
)

func (s *Service) recordReference(inst *venue.Instrument, boundary time.Time, t *normalize.Trade, source string) {
	if t.TS.Before(boundary) {
		s.seal.Reference(inst.ID, boundary, flow.ExplicitReference(boundary, flow.PointOf(t), source, s.clock.Now()))
	}
}

func (s *Service) prints(ctx context.Context, inst *venue.Instrument, v Venue, start, end *time.Time, cursor any) ([]*normalize.Trade, any, error) {
	rows, next, err := v.Trades(ctx, start, end, cursor)
	if err != nil {
		return nil, nil, err
	}
	found, err := s.normalizeREST(inst, rows)
	return found, next, err
}

func (s *Service) binanceEndBound(ctx context.Context, inst *venue.Instrument, v Venue, rf *restFlow, start time.Time) {
	bound := start.Add(-time.Millisecond)
	prints, _, err := s.prints(ctx, inst, v, nil, &bound, nil)
	if err != nil {
		s.failed(inst, "PRE24_REFERENCE", err, nil, &start)
		return
	}
	var best *normalize.Trade
	for _, t := range prints {
		if t.TS.Before(start) && (best == nil || idLess(best.TradeID, t.TradeID)) {
			best = t
		}
	}
	if best != nil {
		rf.add(best)
		s.recordReference(inst, start, best, "BINANCE_END_BOUND")
	}
}

func (s *Service) binancePredecessor(ctx context.Context, inst *venue.Instrument, v Venue, rf *restFlow, start time.Time, first *normalize.Trade) {
	before, _ := intID(first.TradeID)
	for i := 0; i < 10; i++ {
		if before <= 0 {
			return
		}
		lower := max(int64(0), before-1000)
		prints, _, err := s.prints(ctx, inst, v, nil, nil, lower)
		if err != nil {
			s.failed(inst, "PRE24_REFERENCE", err, nil, &start)
			return
		}
		var best *normalize.Trade
		for _, t := range prints {
			id, _ := intID(t.TradeID)
			if id < before && t.TS.Before(start) && (best == nil || idLess(best.TradeID, t.TradeID)) {
				best = t
			}
		}
		if best != nil {
			rf.add(best)
			s.recordReference(inst, start, best, "BINANCE_ID_PREDECESSOR")
			return
		}
		before = lower
	}
}

func (s *Service) krakenReference(ctx context.Context, inst *venue.Instrument, v Venue, rf *restFlow, start time.Time) {
	span := time.Minute
	var cursor any
	var candidate *normalize.Trade
	query := start.Add(-span)
	epoch := time.Unix(0, 0).UTC()
	for attempt := 0; attempt < 32; attempt++ {
		prints, next, err := s.prints(ctx, inst, v, &query, nil, cursor)
		if err != nil {
			s.failed(inst, "PRE24_REFERENCE", err, &query, &start)
			return
		}
		crossed := false
		for _, t := range prints {
			if t.TS.Before(start) && (candidate == nil || t.TS.After(candidate.TS)) {
				candidate = t
			}
			if !t.TS.Before(start) {
				crossed = true
			}
		}
		if candidate != nil && crossed {
			rf.add(candidate)
			s.recordReference(inst, start, candidate, "KRAKEN_SINCE_CURSOR")
			return
		}
		if candidate != nil && next != nil && text(next) != text(cursor) {
			cursor = next
		} else {
			cursor = nil
			span *= 2
			query = start.Add(-min(span, start.Sub(epoch)))
		}
	}
	s.gap(inst, "PRE24_REFERENCE", "PREDECESSOR_SEARCH_REQUEST_BUDGET_EXHAUSTED", &query, &start)
}

func (s *Service) krakenPredecessor(ctx context.Context, inst *venue.Instrument, start time.Time) *flow.TradePoint {
	v := s.venues.Venue(inst, 0)
	for _, minutes := range []int{2, 10, 60, 240} {
		from := start.Add(-time.Duration(minutes) * time.Minute)
		prints, _, err := s.prints(ctx, inst, v, &from, nil, nil)
		if err != nil {
			return nil
		}
		var best *normalize.Trade
		crossed := false
		for _, t := range prints {
			if t.TS.Before(start) && (best == nil || idLess(best.TradeID, t.TradeID)) {
				best = t
			}
			if !t.TS.Before(start) {
				crossed = true
			}
		}
		if best != nil && crossed {
			return flow.PointOf(best)
		}
	}
	return nil
}

func (s *Service) registerBoundaries(ids []string, cutoff time.Time, anchor *time.Time) {
	points := []time.Time{cutoff}
	for _, minutes := range []int{15, 60, 240, 1440} {
		d := time.Duration(minutes) * time.Minute
		points = append(points, cutoff.Add(-d), cutoff.Add(-2*d))
	}
	if anchor != nil {
		points = append(points, *anchor, anchor.Add(-cutoff.Sub(*anchor)))
	}
	for _, iid := range ids {
		s.seal.Boundaries(iid, points)
	}
}
