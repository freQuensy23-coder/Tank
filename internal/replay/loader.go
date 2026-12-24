package replay

import (
	"cmp"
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

	mu      sync.Mutex
	version uint64
	loaded  map[string]bool
	prices  map[int]bool
	supply  map[int]bool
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

func (l *loader) reach(ctx context.Context, to time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !to.After(l.clock.Now()) {
		return nil
	}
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
	supply, news := l.unread(now), l.newest(now)
	if err := l.store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		for _, row := range supply {
			if err := capturedb.AddSupply(ctx, tx, row.Row); err != nil {
				return err
			}
		}
		return l.loadItems(ctx, tx, news, now)
	}); err != nil {
		return err
	}
	for _, row := range supply {
		l.supply[row.at] = true
	}
	for _, item := range news {
		l.loaded[item.Ref] = true
	}
	return nil
}

func (l *loader) loadMarket(ctx context.Context, now time.Time) error {
	read := slices.DeleteFunc(l.c.VisibleMarket(now), func(row MarketRow) bool { return l.prices[row.at] })
	slices.SortFunc(read, func(a, b MarketRow) int { return cmp.Or(a.KnownAt.Compare(b.KnownAt), a.at-b.at) })
	lines := map[string][][]byte{}
	for _, row := range read {
		l.version++
		table := row.Row.Table()
		lines[table] = append(lines[table], row.Row.JSON(row.RecordedAt(l.c), l.version))
	}
	for _, table := range slices.Sorted(maps.Keys(lines)) {
		if err := l.market.Insert(ctx, "mkt."+table, lines[table]); err != nil {
			return err
		}
	}
	for _, row := range read {
		l.prices[row.at] = true
	}
	return nil
}

func (l *loader) unread(now time.Time) []SupplyRow {
	return slices.DeleteFunc(l.c.VisibleSupply(now), func(row SupplyRow) bool { return l.supply[row.at] })
}

func (l *loader) loadItems(ctx context.Context, tx store.Tx, news []Item, now time.Time) error {
	for _, item := range news {
		row := item.Row
		if l.c.fixture != nil {
			row.ObservedAt = l.c.available(item)
		}
		var err error
		switch {
		case !l.loaded[item.Ref]:
			err = l.insert(ctx, tx, item.Ref, row, now)
		case row.Body != nil:
			err = l.complete(ctx, tx, item.Ref, row, now)
		}
		if err != nil {
			return err
		}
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
		row.NextAttemptAt = l.due(ref, now)
		original, found, err := l.original(ctx, tx, row)
		if err != nil {
			return err
		}
		if found {
			row.Status, row.DuplicateOf = rows.ItemDuplicate, &original
		} else {
			row.Relevance = l.relevance(row)
		}
	}
	inserted, err := newsdb.Insert(ctx, tx, row)
	if err == nil && !inserted {
		err = refuse("Two replay items have the same source_id and external_id: %s", ref)
	}
	return err
}

func (l *loader) complete(ctx context.Context, tx store.Tx, ref string, row rows.Item, now time.Time) error {
	original, found, err := l.original(ctx, tx, row)
	if err != nil {
		return err
	}
	if !found {
		row.Relevance = l.relevance(row)
	}
	done, err := newsdb.SetText(ctx, tx, row, now)
	if err != nil || !done {
		return err
	}
	if err := newsdb.Later(ctx, tx, row.ItemID, l.due(ref, now)); err != nil || !found {
		return err
	}
	_, err = newsdb.SetDuplicate(ctx, tx, row.ItemID, original)
	return err
}

func (l *loader) due(ref string, now time.Time) time.Time {
	if due, ok := l.c.firstMessage(ref); ok && due.After(now) {
		return due
	}
	return now
}

func (l *loader) original(ctx context.Context, tx store.Tx, row rows.Item) (itemID string, found bool, err error) {
	if row.ContentHash == nil {
		return "", false, nil
	}
	if err := items.LockContents(ctx, tx, []string{*row.ContentHash}); err != nil {
		return "", false, err
	}
	return items.FindOriginal(ctx, tx, row, l.parser.SamePublication)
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
