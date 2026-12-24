package capture

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
)

type pagingInfo struct {
	proven      []span
	firstWindow *normalize.Trade
	firstAfter  *normalize.Trade
	reference   *normalize.Trade
	restLast    int64
	restLastSet bool
	minTime     time.Time
	krakenFwd   []span
	err         error
}

func (s *Service) normalizeREST(inst *venue.Instrument, rows []any) ([]*normalize.Trade, error) {
	now := s.clock.Now()
	out := make([]*normalize.Trade, 0, len(rows))
	for _, raw := range rows {
		t, err := normalize.NormalizeTrade(inst, raw, now, "REST", s.fx)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TS.Before(out[j].TS) })
	return out, nil
}

func (s *Service) page(ctx context.Context, inst *venue.Instrument, v Venue, rf *restFlow, start, end, captureStart time.Time, cp *checkpoint) pagingInfo {
	key := inst.Key()
	binance := strings.HasPrefix(key, "binance")
	kraken := strings.HasPrefix(key, "kraken")
	consecutive := binance || strings.HasPrefix(key, "coinbase") || kraken
	var slices []span
	if binance {
		n := int(end.Sub(start).Seconds()/3600) + 1
		for i := 0; i < max(1, n); i++ {
			lo := start.Add(time.Duration(i) * time.Hour)
			if lo.Before(end) {
				slices = append(slices, span{lo, minTime(lo.Add(time.Hour), end)})
			}
		}
	} else {
		slices = []span{{captureStart, end}}
	}
	var info pagingInfo
	seen := map[string]bool{}
	for index, sl := range slices {
		lo, hi := sl.start, sl.end
		var cursor any
		switch {
		case cp.lastID() != "" && binance && index == 0:
			id, err := pyval.Int(cp.lastID())
			if err == nil {
				cursor = id + 1
			}
		case cp != nil && !binance:
			cursor = cp.endCursor
		}
		exhausted := false
		for p := 0; p < 10000; p++ {
			if ctx.Err() != nil {
				info.err = ctx.Err()
				return info
			}
			last := hi.Add(-time.Millisecond)
			rows, next, err := v.Trades(ctx, &lo, &last, cursor)
			if err != nil {
				info.err = err
				return info
			}
			if len(rows) == 0 {
				if binance {
					exhausted = true
				}
				break
			}
			normalized, err := s.normalizeREST(inst, rows)
			if err != nil {
				info.err = err
				return info
			}
			for _, t := range normalized {
				ts := t.TS
				if ts.Before(start) && (info.reference == nil || ts.After(info.reference.TS)) {
					info.reference = t
				}
				if (binance || kraken) && !ts.Before(start) && ts.Before(end) {
					if info.firstWindow == nil || idLess(t.TradeID, info.firstWindow.TradeID) {
						info.firstWindow = t
					}
				}
				if kraken && !ts.Before(start) && (info.firstAfter == nil || idLess(t.TradeID, info.firstAfter.TradeID)) {
					info.firstAfter = t
				}
				if ts.Before(end) && (cp == nil || !ts.Before(captureStart)) && (!binance || (!ts.Before(lo) && ts.Before(hi))) {
					if info.minTime.IsZero() || ts.Before(info.minTime) {
						info.minTime = ts
					}
					if consecutive {
						if id, ok := intID(t.TradeID); ok && (!info.restLastSet || id > info.restLast) {
							info.restLast, info.restLastSet = id, true
						}
					}
					rf.add(t)
				} else if ts.Before(start) {
					rf.add(t)
				}
			}
			newest, oldest := normalized[len(normalized)-1], normalized[0]
			if binance || kraken {
				rf.closeBefore(pytime.MinuteFloor(newest.TS))
			} else {
				rf.closeAfter(pytime.MinuteFloor(oldest.TS))
			}
			if binance {
				if len(rows) < 1000 || !newest.TS.Before(hi) {
					exhausted = true
					break
				}
				id, _ := intID(newest.TradeID)
				next = id + 1
			} else if kraken {
				if !newest.TS.Before(end) {
					exhausted = !info.minTime.IsZero() && !info.minTime.After(start)
					if !exhausted {
						info.krakenFwd = append(info.krakenFwd, span{lo, minTime(hi, s.clock.Now())})
					}
					break
				}
			} else if !oldest.TS.After(start) {
				exhausted = true
				break
			}
			if next == nil || seen[text(next)] {
				break
			}
			seen[text(next)] = true
			cursor = next
		}
		if exhausted {
			info.proven = append(info.proven, span{lo, minTime(hi, s.clock.Now())})
		}
	}
	return info
}

func idLess(a, b string) bool {
	x, ok1 := intID(a)
	y, ok2 := intID(b)
	if ok1 && ok2 {
		return x < y
	}
	return a < b
}

func rangesCover(ranges []span, start, end time.Time) bool {
	sorted := append([]span(nil), ranges...)
	sort.Slice(sorted, func(i, j int) bool {
		if !sorted[i].start.Equal(sorted[j].start) {
			return sorted[i].start.Before(sorted[j].start)
		}
		return sorted[i].end.Before(sorted[j].end)
	})
	cursor := start
	for _, r := range sorted {
		if r.start.After(cursor) {
			return false
		}
		cursor = maxTime(cursor, r.end)
		if !cursor.Before(end) {
			return true
		}
	}
	return !cursor.Before(end)
}
