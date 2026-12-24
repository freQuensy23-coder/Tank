package toolargs

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	itemsByID = `SELECT item_id, url, title, left(body, 200) AS text, observed_at FROM tank.items
WHERE item_id = ANY(@ids::text[])`

	eventsByID = `SELECT event_id, statement, public_at FROM tank.events WHERE event_id = ANY(@ids::text[])`

	watchesByID = `SELECT watch_id, event_id, token_id, kind, origin, role, text, expr, source_id, due_at, expires_at,
	status, needs_clear, fired_at, consumed_at, created_at FROM tank.watches WHERE watch_id = ANY(@ids::text[])`

	factsByReading = `SELECT r.reading_id, r.event_id, f.v AS fact FROM tank.event_items r
CROSS JOIN LATERAL jsonb_array_elements(r.facts) AS f(v)
WHERE r.reading_id = ANY(@readings::text[]) AND f.v ->> 'fact_id' = ANY(@ids::text[])`

	factsByOldID = `SELECT r.reading_id, r.event_id, f.v AS fact FROM tank.event_items r
CROSS JOIN LATERAL jsonb_array_elements(r.facts) AS f(v)
WHERE f.v ->> 'fact_id' = ANY(@ids::text[])
ORDER BY r.created_at DESC, r.reading_id COLLATE "C" DESC`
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

func (r references) describeClaim(row record.Record) record.Record {
	description := present(row, "quote", "subject", "predicate", "object")
	sources := []any{}
	for _, value := range record.List(row, "evidence") {
		entry, _ := value.(record.Record)
		source := r.get(kindItem, record.Str(entry, "item_id"))
		if source != nil && !slices.ContainsFunc(sources, func(known any) bool { return record.Equal(known, source) }) {
			sources = append(sources, source)
		}
	}
	if len(sources) > 0 {
		description["sources"] = sources
	}
	if verified, ok := row["verified"]; ok {
		description["verified"] = verified
	}
	if record.Truthy(row["state_claim"]) {
		description["stage"] = row["state_claim"]
	}
	return description
}

type Described struct {
	value any
	known references
}

func (c *Contract) Describe(ctx context.Context, q store.Querier, value any) (Described, error) {
	plain, err := unordered(value)
	if err != nil {
		return Described{}, err
	}
	named := map[string][]string{}
	collect(plain, named)
	l := loader{q: q, known: references{}, registry: c.registry}
	facts := l.facts(ctx, named[kindClaim])
	for _, fact := range facts {
		collect(fact, named)
	}
	l.items(ctx, named[kindItem])
	l.events(ctx, named[kindEvent])
	l.watches(ctx, named[kindCondition])
	for id, fact := range facts {
		l.known.put(kindClaim, id, l.known.describeClaim(fact))
	}
	return Described{value: plain, known: l.known}, l.err
}

func collect(value any, named map[string][]string) {
	switch x := value.(type) {
	case record.Record:
		for key, item := range x {
			if key == "claim_id" && record.Truthy(x["quote"]) {
				continue
			}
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
	q        store.Querier
	known    references
	registry registry
	err      error
}

func load[T any](ctx context.Context, l *loader, sql string, ids []string, more pgx.NamedArgs) []T {
	if len(ids) == 0 || l.err != nil {
		return nil
	}
	args := pgx.NamedArgs{"ids": unique(ids)}
	for name, value := range more {
		args[name] = value
	}
	var found []T
	found, l.err = store.Collect[T](ctx, l.q, sql, args)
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

type place struct {
	ReadingID, EventID string
	Fact               rows.Fact
}

func (l *loader) facts(ctx context.Context, ids []string) map[string]record.Record {
	var numbered, readings, old []string
	for _, id := range ids {
		if reading, _, ok := strings.Cut(id, "."); ok {
			numbered, readings = append(numbered, id), append(readings, reading)
		} else {
			old = append(old, id)
		}
	}
	places := load[place](ctx, l, factsByOldID, old, nil)
	places = append(places, load[place](ctx, l, factsByReading, numbered, pgx.NamedArgs{"readings": unique(readings)})...)
	found := map[string]record.Record{}
	for _, p := range places {
		view, err := unordered(eventdom.FactView(p.EventID, p.ReadingID, p.Fact))
		if err != nil && l.err == nil {
			l.err = err
		}
		found[p.Fact.ID], _ = view.(record.Record)
	}
	return found
}

func (l *loader) items(ctx context.Context, ids []string) {
	type item struct {
		ItemID           string
		URL, Title, Text *string
		ObservedAt       time.Time
	}
	for _, row := range load[item](ctx, l, itemsByID, ids, nil) {
		l.known.put(kindItem, row.ItemID, describeItem(record.Record{
			"url": pointed(row.URL), "title": pointed(row.Title), "text": pointed(row.Text),
			"observed_at": timeprec.ISO(row.ObservedAt),
		}))
	}
}

func (l *loader) events(ctx context.Context, ids []string) {
	type event struct {
		EventID, Statement string
		PublicAt           *time.Time
	}
	for _, row := range load[event](ctx, l, eventsByID, ids, nil) {
		view := record.Record{"statement": row.Statement}
		if row.PublicAt != nil {
			view["public_at"] = timeprec.ISO(*row.PublicAt)
		}
		l.known.put(kindEvent, row.EventID, view)
	}
}

func (l *loader) watches(ctx context.Context, ids []string) {
	for _, row := range load[rows.Watch](ctx, l, watchesByID, ids, nil) {
		view, err := unordered(eventdom.WatchView(row))
		if err != nil {
			l.err = err
			return
		}
		l.known.put(kindCondition, row.WatchID, describeCondition(view.(record.Record), l.registry))
	}
}

func pointed(text *string) any {
	if text == nil {
		return nil
	}
	return *text
}
