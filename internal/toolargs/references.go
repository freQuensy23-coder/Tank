package toolargs

import (
	"context"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	itemsByID = `SELECT item_id, url, title, left(body, 200) AS text, observed_at FROM tank.items
WHERE item_id = ANY(@ids::text[])`

	eventsByID = `SELECT event_id, statement FROM tank.events WHERE event_id = ANY(@ids::text[])`
)

type references map[string]map[string]record.Record

func (r references) get(kind, id string) record.Record { return r[kind][id] }

func (r references) put(kind, id string, description record.Record) {
	if r[kind] == nil {
		r[kind] = map[string]record.Record{}
	}
	cleaned, _ := cleanValue(description).(record.Record)
	r[kind][id] = cleaned
}

type described struct {
	value any
	known references
}

func (c *Contract) Describe(ctx context.Context, q store.Querier, value any) (any, error) {
	plain, err := unordered(value)
	if err != nil {
		return nil, err
	}
	named := map[string][]string{}
	collect(plain, named)
	l := loader{q: q, known: references{}}
	l.items(ctx, named[kindItem])
	l.events(ctx, named[kindEvent])
	return described{value: plain, known: l.known}, l.err
}

func collect(value any, named map[string][]string) {
	switch x := value.(type) {
	case record.Record:
		for _, item := range x {
			collect(item, named)
		}
	case []any:
		for _, item := range x {
			collect(item, named)
		}
	case string:
		if kind := recordKind(x); kind != "" && hasID(x) {
			named[kind] = append(named[kind], x)
		}
	}
}

type loader struct {
	q     store.Querier
	known references
	err   error
}

func load[T any](ctx context.Context, l *loader, sql string, ids []string) []T {
	if len(ids) == 0 || l.err != nil {
		return nil
	}
	var found []T
	found, l.err = store.Collect[T](ctx, l.q, sql, named("ids", unique(ids)))
	return found
}

func unique(ids []string) []string {
	cleaned := make([]string, len(ids))
	for i, id := range ids {
		cleaned[i] = store.CleanText(id)
	}
	slices.Sort(cleaned)
	return slices.Compact(cleaned)
}

func (l *loader) items(ctx context.Context, ids []string) {
	type item struct {
		ItemID           string
		URL, Title, Text *string
		ObservedAt       time.Time
	}
	for _, row := range load[item](ctx, l, itemsByID, ids) {
		l.known.put(kindItem, row.ItemID, describeItem(record.Record{
			"url": pointed(row.URL), "title": pointed(row.Title), "text": pointed(row.Text),
			"observed_at": timeprec.ISO(row.ObservedAt),
		}))
	}
}

func (l *loader) events(ctx context.Context, ids []string) {
	type event struct{ EventID, Statement string }
	for _, row := range load[event](ctx, l, eventsByID, ids) {
		l.known.put(kindEvent, row.EventID, record.Record{"statement": row.Statement})
	}
}

func pointed(text *string) any {
	if text == nil {
		return nil
	}
	return *text
}
