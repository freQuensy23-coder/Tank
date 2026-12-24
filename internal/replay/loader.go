package replay

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

type loader struct {
	c      *Case
	mode   Mode
	store  *store.Store
	market *clickhouse.Client
	clock  *Clock
	policy contracts.SourcePolicy
	parser contracts.SourceParser

	mu     sync.Mutex
	loaded map[string]bool
	prices map[int]bool
	supply map[int]bool
}

func newLoader(c *Case, w *World, s *Services) *loader {
	return &loader{
		c: c, mode: w.Mode, store: w.Store, market: w.ClickHouse, clock: w.Clock,
		policy: s.SourcePolicy, parser: s.SourceParser,
		loaded: map[string]bool{}, prices: map[int]bool{}, supply: map[int]bool{},
	}
}

func (l *loader) advance(ctx context.Context, to time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.clock.Advance(to); err != nil {
		return err
	}
	return l.load(ctx)
}

func (l *loader) load(ctx context.Context) error {
	now := l.clock.Now()
	if err := l.loadMarket(ctx, now); err != nil {
		return err
	}
	return l.store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := l.loadSupply(ctx, tx, now); err != nil {
			return err
		}
		return l.loadItems(ctx, tx, now)
	})
}

func (l *loader) loadMarket(ctx context.Context, now time.Time) error {
	lines := map[string][][]byte{}
	var read []int
	for _, row := range l.c.VisibleMarket(now) {
		if l.prices[row.at] {
			continue
		}
		read = append(read, row.at)
		table := row.Row.Table()
		lines[table] = append(lines[table], row.Row.JSON(row.RecordedAt(l.c), uint64(row.at)+1))
	}
	for _, table := range slices.Sorted(maps.Keys(lines)) {
		if err := l.market.Insert(ctx, "mkt."+table, lines[table]); err != nil {
			return err
		}
	}
	for _, at := range read {
		l.prices[at] = true
	}
	return nil
}

func (l *loader) loadSupply(ctx context.Context, tx store.Tx, now time.Time) error {
	for _, row := range l.c.VisibleSupply(now) {
		if l.supply[row.at] {
			continue
		}
		if err := capturedb.AddSupply(ctx, tx, row.Row); err != nil {
			return err
		}
		l.supply[row.at] = true
	}
	return nil
}

func (l *loader) loadItems(ctx context.Context, tx store.Tx, now time.Time) error {
	for _, item := range l.newest(now) {
		row := item.Row
		if l.c.fixture != nil {
			row.ObservedAt = l.c.available(item)
		}
		var err error
		switch {
		case !l.loaded[item.Ref]:
			err = l.insert(ctx, tx, item.Ref, row, now)
		case row.Body != nil:
			row.Relevance = l.relevance(row)
			_, err = newsdb.SetText(ctx, tx, row, now)
		}
		if err != nil {
			return err
		}
		l.loaded[item.Ref] = true
	}
	return nil
}

func (l *loader) newest(now time.Time) []Item {
	latest := map[string]Item{}
	for _, item := range l.c.VisibleItems(now) {
		known, ok := latest[item.Ref]
		if !ok || !l.c.available(item).Before(l.c.available(known)) {
			latest[item.Ref] = item
		}
	}
	return slices.SortedFunc(maps.Values(latest), func(a, b Item) int {
		if order := l.c.available(a).Compare(l.c.available(b)); order != 0 {
			return order
		}
		return a.at - b.at
	})
}

func (l *loader) insert(ctx context.Context, tx store.Tx, ref string, row rows.Item, now time.Time) error {
	row.Priority = l.policy.Priority(row.SourceID, record.Str(row.Meta, "subtype"), record.Str(row.Meta, "author_role"), nil)
	row.NextAttemptAt = now
	row.Status = l.status(ref, row)
	if row.Status == rows.ItemNew {
		if due, ok := l.c.firstMessage(ref); ok && due.After(now) {
			row.NextAttemptAt = due
		}
		if row.ContentHash != nil {
			if err := items.LockContents(ctx, tx, []string{*row.ContentHash}); err != nil {
				return err
			}
			original, found, err := items.FindOriginal(ctx, tx, row, l.parser.SamePublication)
			if err != nil {
				return err
			}
			if found {
				row.Status, row.DuplicateOf = rows.ItemDuplicate, &original
			} else {
				row.Relevance = l.relevance(row)
			}
		}
	}
	inserted, err := newsdb.Insert(ctx, tx, row)
	if err == nil && !inserted {
		err = refuse("Two replay items have the same source_id and external_id: %s", ref)
	}
	return err
}

func (l *loader) status(ref string, row rows.Item) rows.ItemStatus {
	if row.SourceID == webSource {
		return rows.ItemEvidence
	}
	if _, announced := l.c.firstMessage(ref); l.mode == FreshSession && !announced {
		return rows.ItemBaseline
	}
	return rows.ItemNew
}

func (l *loader) relevance(row rows.Item) *float64 {
	if row.Body == nil || l.policy.IsFiltered(row.SourceID, record.Str(row.Meta, "subtype"), record.Str(row.Meta, "author_role")) {
		return nil
	}
	always := 1.0
	return &always
}

func (c *Case) firstMessage(ref string) (time.Time, bool) {
	for _, m := range c.messages {
		if m.item == ref {
			return m.at, true
		}
	}
	return time.Time{}, false
}

func (c *Case) itemID(ref string) string {
	for _, item := range c.items {
		if item.Ref == ref {
			return item.Row.ItemID
		}
	}
	return ""
}

func (c *Case) seeds() map[string]string {
	known := map[string]string{}
	for _, item := range c.items {
		if !strings.EqualFold(item.Row.SourceID, webSource) {
			known[item.Ref] = item.Row.ItemID
		}
	}
	return known
}
