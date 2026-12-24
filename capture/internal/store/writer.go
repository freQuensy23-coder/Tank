package store

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
)

const FlushRows = 500

var liveFirst = []string{marketdata.FlowBarsTable, marketdata.ReadingsTable}

func rank(table string) int {
	if at := slices.Index(liveFirst, table); at >= 0 {
		return at
	}
	return len(liveFirst)
}

type pending struct {
	keys []string
	rows map[string]marketdata.Row
}

func newPending() *pending { return &pending{rows: map[string]marketdata.Row{}} }

func (p *pending) add(row marketdata.Row) {
	key := row.Key()
	earlier, queued := p.rows[key]
	if !queued {
		p.keys = append(p.keys, key)
		p.rows[key] = row
		return
	}
	if next, changed := supersede(earlier, row); changed {
		p.rows[key] = next
	}
}

func (p *pending) addEarlier(row marketdata.Row) {
	key := row.Key()
	later, queued := p.rows[key]
	if !queued {
		p.add(row)
		return
	}
	p.rows[key] = row
	if next, changed := supersede(row, later); changed {
		p.rows[key] = next
	}
}

func (p *pending) first(limit int) []marketdata.Row {
	found := make([]marketdata.Row, min(limit, len(p.keys)))
	for i := range found {
		found[i] = p.rows[p.keys[i]]
	}
	return found
}

func (p *pending) done(count int) {
	for _, key := range p.keys[:count] {
		delete(p.rows, key)
	}
	p.keys = p.keys[count:]
}

type batch struct {
	table string
	rows  *pending
}

type Writer struct {
	ch       *clickhouse.Client
	clock    clock.Clock
	log      *slog.Logger
	flushing chan struct{}

	mu        sync.Mutex
	queue     []batch
	lastFlush time.Time
}

func NewWriter(ch *clickhouse.Client, clk clock.Clock, log *slog.Logger) *Writer {
	return &Writer{ch: ch, clock: clk, log: log, flushing: make(chan struct{}, 1)}
}

func (w *Writer) queued(table string) *pending {
	for _, item := range w.queue {
		if item.table == table {
			return item.rows
		}
	}
	rows := newPending()
	w.queue = append(w.queue, batch{table, rows})
	return rows
}

func (w *Writer) Sink(row marketdata.Row) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.queued(row.Table()).add(row)
}

func (w *Writer) Pending() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	count := 0
	for _, item := range w.queue {
		count += len(item.rows.keys)
	}
	return count
}

func (w *Writer) LastFlush() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lastFlush
}

func (w *Writer) takeBefore(limit int) []batch {
	w.mu.Lock()
	defer w.mu.Unlock()
	var taken, left []batch
	for _, item := range w.queue {
		if rank(item.table) < limit {
			taken = append(taken, item)
		} else {
			left = append(left, item)
		}
	}
	w.queue = left
	slices.SortStableFunc(taken, func(a, b batch) int { return rank(a.table) - rank(b.table) })
	return taken
}

func (w *Writer) Flush(ctx context.Context) error {
	select {
	case w.flushing <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-w.flushing }()
	taken := w.takeBefore(len(liveFirst) + 1)
	for len(taken) > 0 {
		head := taken[0]
		rows := head.rows.first(FlushRows)
		if err := w.write(ctx, head.table, rows); err != nil {
			w.requeue(taken)
			return err
		}
		head.rows.done(len(rows))
		if len(head.rows.keys) == 0 {
			taken = taken[1:]
		}
		if len(taken) > 0 {
			taken = append(w.takeBefore(rank(taken[0].table)), taken...)
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lastFlush = w.clock.Now()
	return nil
}

func (w *Writer) requeue(left []batch) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, item := range left {
		target := w.queued(item.table)
		for _, key := range item.rows.keys {
			target.addEarlier(item.rows.rows[key])
		}
	}
}

func (w *Writer) write(ctx context.Context, table string, rows []marketdata.Row) error {
	err := w.writeChanged(ctx, table, rows)
	class, refused := Refused(err)
	switch {
	case !refused:
		return err
	case len(rows) == 1:
		w.log.Error("market row refused and dropped", "table", table, "class", class, "row", rows[0].Key())
		return nil
	}
	half := len(rows) / 2
	if err := w.write(ctx, table, rows[:half]); err != nil {
		return err
	}
	return w.write(ctx, table, rows[half:])
}

func (w *Writer) writeChanged(ctx context.Context, table string, rows []marketdata.Row) error {
	stored, err := marketdb.Stored(ctx, w.ch, w.ch.Database(), rows)
	if err != nil {
		return err
	}
	changed := make([]marketdata.Row, 0, len(rows))
	for _, row := range rows {
		if known, ok := stored[row.Key()]; ok {
			next, differs := supersede(known, row)
			if !differs {
				continue
			}
			row = next
		}
		changed = append(changed, row)
	}
	if len(changed) == 0 {
		return nil
	}
	return marketdb.Insert(ctx, w.ch, w.ch.Database(), table, changed, w.clock.Now(), w.ch.NextVersion())
}
