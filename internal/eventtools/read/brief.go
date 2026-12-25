package read

import (
	"cmp"
	"context"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/pipeline"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	briefEvents    = 5
	briefItems     = 5
	briefTokens    = 2
	briefVenues    = 4
	briefBytes     = 6_000
	briefText      = 200
	briefItemsBack = 7 * 24 * time.Hour
	priceWindow    = 24 * time.Hour
	priceDelay     = 2 * time.Minute
	priceTimeout   = 2 * time.Second

	noPriceAnswer = "MARKET_DATA_UNAVAILABLE"
	noCandle      = "NO_RECENT_CANDLE"
	noSpotMarket  = "NO_REGISTERED_SPOT_MARKET"
	notStored     = "NOT_STORED"
	noNextUnlock  = "NO_UPCOMING_UNLOCK"
	briefNote     = "Prepared by Tank when the item arrived. The project is a match of words in the text and can be wrong. " +
		"Read more only when this is not enough."
)

type SubjectPort interface {
	Subjects(item rows.Item) []pipeline.Subject
}

type PricePort interface {
	Benchmark(ctx context.Context, instruments []string, start, end, knownBy time.Time) (record.Record, error)
}

type BriefDeps struct {
	Set      *Set
	Subjects SubjectPort
	Prices   PricePort
	Log      *slog.Logger
}

type Briefs struct {
	set      *Set
	subjects SubjectPort
	prices   PricePort
	log      *slog.Logger
}

func NewBriefs(d BriefDeps) (*Briefs, error) {
	if d.Set == nil || d.Subjects == nil || d.Prices == nil || d.Log == nil {
		return nil, fault.Config("The brief needs the read tools, the project names, the prices and a log")
	}
	return &Briefs{set: d.Set, subjects: d.Subjects, prices: d.Prices, log: d.Log}, nil
}

func (b *Briefs) Brief(ctx context.Context, q store.Querier, itemID string) (record.Record, error) {
	item, err := newsdb.Get(ctx, q, itemID)
	if err != nil || item == nil {
		return nil, err
	}
	now := b.set.clock.Now()
	subjects := b.subjects.Subjects(*item)
	if len(subjects) == 0 {
		return record.Record{"possibly_about": nil}, nil
	}
	brief := record.Record{"note": briefNote}
	about, tokens := []any{}, []string{}
	for _, subject := range subjects {
		match := "in the text"
		if subject.InTitle {
			match = "in the title"
		}
		about = append(about, record.Record{"entity_id": subject.EntityID, "token_ids": subject.TokenIDs, "named": match})
		tokens = append(tokens, subject.TokenIDs...)
	}
	brief["possibly_about"] = about
	events, err := b.events(ctx, q, *item, subjects, now)
	if err != nil {
		return nil, err
	}
	recent, err := b.items(ctx, q, *item, subjects, now)
	if err != nil {
		return nil, err
	}
	facts, err := b.facts(ctx, q, tokens[:min(len(tokens), briefTokens)], now)
	if err != nil {
		return nil, err
	}
	brief["open_events"], brief["recent_items"], brief["tokens"] = events, recent, facts
	return fitted(brief, events, recent)
}

func fitted(brief record.Record, events, recent []any) (record.Record, error) {
	for {
		text, err := record.Canonical(brief)
		if err != nil {
			return nil, err
		}
		switch {
		case len(text) <= briefBytes:
			return brief, nil
		case len(recent) > 0:
			recent = recent[:len(recent)-1]
			brief["recent_items"] = recent
		case len(events) > 1:
			events = events[:len(events)-1]
			brief["open_events"] = events
		default:
			return brief, nil
		}
	}
}

func (b *Briefs) events(
	ctx context.Context, q store.Querier, item rows.Item, subjects []pipeline.Subject, now time.Time,
) ([]any, error) {
	from, err := since(now, record.Record{"days": b.set.window})
	if err != nil {
		return nil, err
	}
	active, err := store.Collect[openEvent](ctx, q, openEvents, pgx.NamedArgs{"since": from})
	if err != nil {
		return nil, err
	}
	var scores map[string]float64
	if item.Route != nil {
		scores = item.Route.Scores
	}
	active = slices.DeleteFunc(active, func(e openEvent) bool {
		return !slices.ContainsFunc(subjects, func(subject pipeline.Subject) bool { return e.concerns([][]string{identified(subject)}) })
	})
	slices.SortFunc(active, func(x, y openEvent) int {
		return cmp.Or(cmp.Compare(scores[y.EventID], scores[x.EventID]), y.Activity.Compare(x.Activity),
			cmp.Compare(x.EventID, y.EventID))
	})
	shown := []any{}
	for _, e := range active[:min(len(active), briefEvents)] {
		view := record.Record{
			"event_key": e.EventID, "statement": clipped(e.Statement), "stage": e.Stage, "stage_verified": e.StageVerified,
			"certainty": e.Certainty, "class": nil, "last_activity_at": timeprec.ISO(e.Activity),
		}
		if e.Class != nil {
			view["class"] = e.Class.Name()
		}
		shown = append(shown, view)
	}
	return shown, nil
}

func identified(subject pipeline.Subject) []string {
	ids := []string{pytext.CaseFold(subject.EntityID)}
	for _, token := range subject.TokenIDs {
		ids = append(ids, pytext.CaseFold(token))
	}
	return ids
}

func clipped(text string) string {
	if pytext.Len(text) <= briefText {
		return text
	}
	return pytext.Slice(text, 0, briefText) + "…"
}

func (b *Briefs) items(
	ctx context.Context, q store.Querier, incoming rows.Item, subjects []pipeline.Subject, now time.Time,
) ([]any, error) {
	from := now.Add(-briefItemsBack)
	var found []rows.Item
	for _, subject := range subjects {
		named, err := items.Search(ctx, q, items.Query{Text: subject.Name, Since: &from, Limit: briefItems + 1})
		if err != nil {
			return nil, err
		}
		for _, item := range named {
			if item.ItemID != incoming.ItemID && !slices.ContainsFunc(found, func(known rows.Item) bool { return known.ItemID == item.ItemID }) {
				found = append(found, item)
			}
		}
	}
	slices.SortFunc(found, func(x, y rows.Item) int {
		return cmp.Or(y.ObservedAt.Compare(x.ObservedAt), cmp.Compare(x.ItemID, y.ItemID))
	})
	shown := []any{}
	for _, item := range found[:min(len(found), briefItems)] {
		view := record.Record{"source_id": item.SourceID, "observed_at": timeprec.ISO(item.ObservedAt)}
		if item.Title != nil {
			view["title"] = clipped(*item.Title)
		} else if item.Body != nil {
			view["title"] = clipped(*item.Body)
		}
		if item.URL != nil {
			view["url"] = *item.URL
		}
		shown = append(shown, view)
	}
	return shown, nil
}

func (b *Briefs) facts(ctx context.Context, q store.Querier, tokens []string, now time.Time) ([]any, error) {
	limited, cancel := context.WithTimeout(ctx, priceTimeout)
	defer cancel()
	shown := []any{}
	for _, token := range tokens {
		available, err := capturedb.NewestAvailableSupply(ctx, q, token, now)
		if err != nil {
			return nil, err
		}
		view := record.Record{"token_id": token}
		held(view, available)
		if err := unlocking(view, newestSchedule(available), now); err != nil {
			return nil, err
		}
		if err := b.price(ctx, limited, view, token, now); err != nil {
			return nil, err
		}
		shown = append(shown, view)
	}
	return shown, nil
}

func held(view record.Record, available []rows.SupplyObs) {
	view["exchange_inventory"], view["exchange_inventory_reason"] = nil, notStored
	for _, obs := range available {
		if obs.Kind != rows.SupplyInventory {
			continue
		}
		balances := []any{}
		for _, balance := range records(obs.Payload, "balances") {
			if balance["qty_native"] != nil && len(balances) < briefVenues {
				balances = append(balances, record.Record{
					"venue": balance["venue"], "qty_native": balance["qty_native"], "complete": balance["complete"],
				})
			}
		}
		if len(balances) > 0 {
			view["exchange_inventory"] = record.Record{"observed_at": timeprec.ISO(obs.TS), "venues": balances}
			delete(view, "exchange_inventory_reason")
		}
	}
}

func unlocking(view record.Record, known schedule, now time.Time) error {
	view["next_unlock"], view["next_unlock_reason"] = nil, notStored
	if len(known) == 0 {
		return nil
	}
	view["next_unlock_reason"] = noNextUnlock
	var next time.Time
	for _, row := range known {
		if !record.Truthy(row["date"]) {
			continue
		}
		date, err := timeprec.ParseTime(row["date"])
		if err != nil {
			return err
		}
		if date.Before(now) || !next.IsZero() && !date.Before(next) {
			continue
		}
		next = date
		view["next_unlock"] = record.Record{"date": timeprec.ISO(date), "qty": row["qty"], "label": labelOf(row)}
		delete(view, "next_unlock_reason")
	}
	return nil
}

func (b *Briefs) price(ctx, limited context.Context, view record.Record, token string, now time.Time) error {
	view["price"] = nil
	var instruments []string
	for _, market := range b.set.registry.spots(token) {
		instruments = append(instruments, market.id)
	}
	if len(instruments) == 0 {
		view["price_reason"] = noSpotMarket
		return nil
	}
	end := now.Truncate(time.Minute).Add(-priceDelay)
	found, err := b.prices.Benchmark(limited, instruments, end.Add(-priceWindow), end, now)
	if err != nil {
		if stopped := ctx.Err(); stopped != nil {
			return stopped
		}
		b.log.Warn("The brief has no price", "token", token, "class", fault.KindOf(err))
		view["price_reason"] = noPriceAnswer
		return nil
	}
	if found["price_end"] == nil {
		view["price_reason"] = noCandle
		return nil
	}
	price := record.Record{
		"value": found["price_end"], "instrument_id": found["r_raw_venue"], "observed_at": found["price_end_observed_at"],
		"move_24h_percent": nil,
	}
	if move, known := record.Float(found, "r_raw"); known {
		price["move_24h_percent"] = math.Round(move*10_000) / 100
	}
	view["price"] = price
	return nil
}
