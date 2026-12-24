package market

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	countedReach = 90 * day
	countsKept   = time.Hour
	countsFresh  = time.Minute
	lateMargin   = 30 * time.Minute
	day          = 24 * time.Hour
)

const countedRows = `FROM mkt.klines_1m FINAL
WHERE instrument_id IN {ids:Array(String)}
  AND (open_time >= {start:DateTime64(6, 'UTC')} AND open_time < {first:DateTime64(6, 'UTC')}
    OR open_time >= {last:DateTime64(6, 'UTC')} AND open_time < {end:DateTime64(6, 'UTC')})
  AND open_time + INTERVAL 60 SECOND <= {end:DateTime64(6, 'UTC')}
  AND complete AND c > 0 AND recorded_at <= {assembled:DateTime64(6, 'UTC')}
`

const (
	countsSQL      = `SELECT instrument_id, count() AS n ` + countedRows + `GROUP BY instrument_id`
	dayCountsSQL   = `SELECT instrument_id, toString(toDate(open_time)) AS day, count() AS n ` + countedRows + `GROUP BY instrument_id, day`
	writtenDaysSQL = `SELECT DISTINCT instrument_id, toString(toDate(open_time)) AS day FROM mkt.klines_1m
WHERE instrument_id IN {ids:Array(String)} AND open_time >= {from:DateTime64(6, 'UTC')} AND open_time < {to:DateTime64(6, 'UTC')}
  AND recorded_at >= {since:DateTime64(6, 'UTC')}`
)

type counted struct {
	at, checked, from, to time.Time
	days                  map[string]int64
}

type dayCounts struct {
	mu    sync.Mutex
	known map[string]counted
}

func (d *dayCounts) fresh(id string, assembled time.Time) (counted, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	found, known := d.known[id]
	return found, known && !found.checked.After(assembled) && assembled.Sub(found.at) < countsKept
}

func (d *dayCounts) keep(id string, found counted) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.known == nil {
		d.known = map[string]counted{}
	}
	if before, known := d.known[id]; !known || !before.checked.After(found.checked) {
		d.known[id] = found
	}
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func midnight(at time.Time) time.Time { return at.UTC().Truncate(day) }

func (s *Service) seriesCounts(ctx context.Context, ids []string, m contracts.Moment) (record.Record, error) {
	counts := record.Record{}
	if len(ids) == 0 {
		return counts, nil
	}
	start := m.Cutoff.Add(-countedReach)
	first, last := midnight(start.Add(day-time.Microsecond)), midnight(earlier(m.Cutoff, s.clock.Now()))
	sums := make(map[string]int64, len(ids))
	if first.Before(last) {
		if err := s.addWholeDays(ctx, sums, ids, first, last, m.Assembled); err != nil {
			return nil, err
		}
	} else {
		first, last = m.Cutoff, m.Cutoff
	}
	edges, err := s.count(ctx, countsSQL, ids, [4]time.Time{start, first, last, m.Cutoff}, m.Assembled)
	if err != nil {
		return nil, err
	}
	for _, row := range edges {
		n, _ := record.Int(row, "n")
		sums[record.Str(row, "instrument_id")] += n
	}
	for _, id := range ids {
		counts[id] = sums[id]
	}
	return counts, nil
}

func (s *Service) addWholeDays(ctx context.Context, sums map[string]int64, ids []string, first, last, assembled time.Time) error {
	days, missing, wide := map[string]counted{}, []string{}, counted{from: first, to: last}
	for _, id := range ids {
		found, fresh := s.counts.fresh(id, assembled)
		if fresh && !found.from.After(first) && !found.to.Before(last) {
			days[id] = found
			continue
		}
		missing = append(missing, id)
		if fresh {
			wide.from, wide.to = earlier(wide.from, found.from), later(wide.to, found.to)
		}
	}
	if err := s.recountWritten(ctx, days, assembled); err != nil {
		return err
	}
	if len(missing) > 0 {
		for _, id := range missing {
			days[id] = counted{at: assembled, checked: assembled, from: wide.from, to: wide.to, days: map[string]int64{}}
		}
		found, err := s.count(ctx, dayCountsSQL, missing, [4]time.Time{wide.from, wide.to, wide.to, wide.to}, assembled)
		if err != nil {
			return err
		}
		for _, row := range found {
			n, _ := record.Int(row, "n")
			days[record.Str(row, "instrument_id")].days[record.Str(row, "day")] = n
		}
		for _, id := range missing {
			s.counts.keep(id, days[id])
		}
	}
	from, to := first.Format(time.DateOnly), last.Format(time.DateOnly)
	for id, found := range days {
		for name, n := range found.days {
			if strings.Compare(name, from) >= 0 && strings.Compare(name, to) < 0 {
				sums[id] += n
			}
		}
	}
	return nil
}

func (s *Service) recountWritten(ctx context.Context, days map[string]counted, assembled time.Time) error {
	var ids []string
	var span counted
	for id, found := range days {
		if assembled.Sub(found.checked) < countsFresh {
			continue
		}
		if len(ids) == 0 {
			span = found
		}
		ids = append(ids, id)
		span.checked = earlier(span.checked, found.checked)
		span.from, span.to = earlier(span.from, found.from), later(span.to, found.to)
	}
	if len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	written, first, last, err := s.writtenDays(ctx, ids, span)
	if err != nil {
		return err
	}
	fresh := map[string]map[string]int64{}
	if len(written) > 0 {
		end := last.Add(day)
		found, err := s.count(ctx, dayCountsSQL, slices.Sorted(maps.Keys(written)), [4]time.Time{first, end, end, end}, assembled)
		if err != nil {
			return err
		}
		for _, row := range found {
			id := record.Str(row, "instrument_id")
			if fresh[id] == nil {
				fresh[id] = map[string]int64{}
			}
			fresh[id][record.Str(row, "day")], _ = record.Int(row, "n")
		}
	}
	for _, id := range ids {
		found := days[id]
		found.checked, found.days = assembled, maps.Clone(found.days)
		for _, name := range written[id] {
			found.days[name] = fresh[id][name]
		}
		days[id] = found
		s.counts.keep(id, found)
	}
	return nil
}

func (s *Service) writtenDays(ctx context.Context, ids []string, span counted) (written map[string][]string, first, last time.Time, err error) {
	listed, err := clickhouse.Literal(ids, "Array(String)")
	if err != nil {
		return nil, first, last, err
	}
	found, err := s.series.Rows(ctx, writtenDaysSQL, clickhouse.Params{
		"ids": listed, "from": clickhouse.Time(span.from), "to": clickhouse.Time(span.to), "since": clickhouse.Time(span.checked.Add(-lateMargin)),
	})
	if err != nil {
		return nil, first, last, err
	}
	written = map[string][]string{}
	for i, row := range found {
		id, name := record.Str(row, "instrument_id"), record.Str(row, "day")
		at, err := time.Parse(time.DateOnly, name)
		if err != nil {
			return nil, first, last, err
		}
		if i == 0 {
			first, last = at, at
		}
		first, last = earlier(first, at), later(last, at)
		written[id] = append(written[id], name)
	}
	return written, first, last, nil
}

func (s *Service) count(ctx context.Context, sql string, ids []string, spans [4]time.Time, assembled time.Time) ([]record.Record, error) {
	listed, err := clickhouse.Literal(ids, "Array(String)")
	if err != nil {
		return nil, err
	}
	return s.series.Rows(ctx, sql, clickhouse.Params{
		"ids": listed, "start": clickhouse.Time(spans[0]), "first": clickhouse.Time(spans[1]),
		"last": clickhouse.Time(spans[2]), "end": clickhouse.Time(spans[3]), "assembled": clickhouse.Time(assembled),
	})
}
