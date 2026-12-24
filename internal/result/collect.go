package result

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	webSource = "WEB"

	itemsSQL = `SELECT i.item_id, i.source_id, i.external_id, i.url, i.title, i.status, i.outcome, i.duplicate_of, i.relevance, i.route,
  (SELECT r.event_id FROM tank.event_items r WHERE r.item_id = i.item_id
   ORDER BY r.created_at, r.reading_id COLLATE "C" LIMIT 1) AS event_id
FROM tank.items i ORDER BY i.source_id COLLATE "C", i.external_id COLLATE "C"`

	eventsSQL   = `SELECT event_id FROM tank.events ORDER BY known_at, event_id COLLATE "C"`
	analysesSQL = `SELECT * FROM tank.token_analyses ORDER BY created_at, analysis_id COLLATE "C"`
	callsSQL    = `SELECT * FROM tank.calls ORDER BY opened_at, call_id COLLATE "C"`

	resultsSQL = `SELECT m.tool, m.tool_status, m.content
FROM tank.agent_messages m JOIN tank.agent_sessions s USING (session_id)
WHERE m.kind = 'TOOL_RESULT' ORDER BY s.opened_at, s.session_id COLLATE "C", m.seq`
)

type itemRow struct {
	ItemID, SourceID, ExternalID string
	URL, Title                   *string
	Status                       rows.ItemStatus
	Outcome, DuplicateOf         *string
	Relevance                    *float64
	Route                        *rows.Route
	EventID                      *string
}

type resultRow struct {
	Tool       string
	ToolStatus rows.ToolStatus
	Content    json.RawMessage
}

func Collect(ctx context.Context, s *store.Store) (*Document, error) {
	d := &Document{}
	err := s.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		*d = Document{}
		if _, err := tx.Exec(ctx, "SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY"); err != nil {
			return err
		}
		for _, read := range []func(context.Context, store.Querier) error{
			d.items, d.events, d.analyses, d.calls, d.results,
		} {
			if err := read(ctx, tx); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	d.order()
	return d, nil
}

func add(list *[]record.Record, row record.Record) error {
	value, err := plain(row)
	if err != nil {
		return err
	}
	entry, _ := value.(record.Record)
	*list = append(*list, entry)
	return nil
}

func (d *Document) items(ctx context.Context, q store.Querier) error {
	found, err := store.Collect[itemRow](ctx, q, itemsSQL, nil)
	if err != nil {
		return err
	}
	for _, item := range found {
		row := record.Record{
			"ref": item.ItemID, "source_id": item.SourceID, "external_id": item.ExternalID, "url": item.URL,
			"title": item.Title, "status": item.Status, "outcome": item.Outcome, "duplicate_of": item.DuplicateOf,
			"relevance": item.Relevance, "decision": nil, "event": item.EventID,
		}
		if item.SourceID == webSource {
			row["external_id"] = nil
		}
		if item.Route != nil && item.Route.Decision != "" {
			row["decision"] = item.Route.Decision
		}
		if err := add(&d.Items, row); err != nil {
			return err
		}
	}
	return nil
}

func (d *Document) events(ctx context.Context, q store.Querier) error {
	ids, err := store.Collect[string](ctx, q, eventsSQL, nil)
	if err != nil {
		return err
	}
	for _, id := range ids {
		found, err := eventsdb.Load(ctx, q, id)
		if err != nil {
			return err
		}
		if err := add(&d.Events, eventRow(found)); err != nil {
			return err
		}
		for _, watch := range found.Watches {
			if err := add(&d.Watches, watchRow(watch)); err != nil {
				return err
			}
		}
		cards, err := eventsdb.Cards(ctx, q, id)
		if err != nil {
			return err
		}
		for _, card := range cards {
			if err := add(&d.Cards, cardRow(card)); err != nil {
				return err
			}
		}
	}
	return nil
}

func eventRow(found eventsdb.Snapshot) record.Record {
	e := found.Event
	facts, contradictions := []any{}, []any{}
	for _, reading := range found.Readings {
		for _, fact := range reading.Facts {
			facts = append(facts, fact)
		}
		for _, contradiction := range reading.Contradictions {
			contradictions = append(contradictions, contradiction)
		}
	}
	return record.Record{
		"event_id": e.EventID, "statement": e.Statement, "lifecycle": e.Lifecycle, "merged_into": e.MergedInto,
		"stage": e.Stage, "stage_verified": e.StageVerified, "negative_marker": e.NegativeMarker,
		"certainty": e.Certainty, "class": e.Class, "freshness": e.Freshness, "event_time": moment(e.EventTime),
		"known_at": moment(&e.KnownAt), "public_at": moment(e.PublicAt), "public_precision": e.PublicPrecision,
		"token_ids": texts(e.TokenIDs), "facts": facts, "contradictions": contradictions,
		"assessment": e.Assessment, "beneficiaries": e.Beneficiaries,
	}
}

func watchRow(w rows.Watch) record.Record {
	return record.Record{
		"watch_id": w.WatchID, "event": w.EventID, "token_id": w.TokenID, "kind": w.Kind, "origin": w.Origin,
		"role": w.Role, "text": w.Text, "expr": w.Expr, "source_id": w.SourceID, "due_at": moment(w.DueAt),
		"expires_at": moment(&w.ExpiresAt), "status": w.Status, "needs_clear": w.NeedsClear, "fired_at": moment(w.FiredAt),
		"consumed_at": moment(w.ConsumedAt), "created_at": moment(&w.CreatedAt),
	}
}

func cardRow(c rows.Card) record.Record {
	return record.Record{
		"event": c.EventID, "version": c.Version, "kind": c.Kind, "class": c.Class, "token_ids": texts(c.TokenIDs),
		"immediate": c.Immediate, "text": c.Body.Text, "telegram": c.Body.RichMessage,
	}
}

func (d *Document) analyses(ctx context.Context, q store.Querier) error {
	found, err := store.Collect[rows.Analysis](ctx, q, analysesSQL, nil)
	if err != nil {
		return err
	}
	for _, a := range found {
		if err := add(&d.Analyses, record.Record{
			"analysis_id": a.AnalysisID, "event": a.EventID, "token_id": a.TokenID, "cutoff": moment(&a.Cutoff),
			"truth": a.Truth, "action": a.Action, "decision": a.Decision,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (d *Document) calls(ctx context.Context, q store.Querier) error {
	found, err := store.Collect[rows.Call](ctx, q, callsSQL, nil)
	if err != nil {
		return err
	}
	for _, c := range found {
		if err := add(&d.Calls, record.Record{
			"call_id": c.CallID, "event": c.EventID, "token_id": c.TokenID, "card_version": c.CardVersion,
			"opened_at": moment(&c.OpenedAt), "entry_price": price(c.EntryPrice),
			"invalidation_price": price(c.InvalidationPrice), "closed_at": moment(c.ClosedAt), "closed_by": c.ClosedBy,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (d *Document) results(ctx context.Context, q store.Querier) error {
	found, err := store.Collect[resultRow](ctx, q, resultsSQL, pgx.NamedArgs{})
	if err != nil {
		return err
	}
	for i, r := range found {
		var content rows.ToolResultContent
		if err := json.Unmarshal(r.Content, &content); err != nil {
			return err
		}
		if err := add(&d.ToolResults, record.Record{
			"n": i + 1, "tool": r.Tool, "status": r.ToolStatus, "result": Shown(content.Text),
		}); err != nil {
			return err
		}
	}
	return nil
}

func Shown(text string) any {
	value, err := record.Decode([]byte(text))
	if err != nil {
		return text
	}
	return value
}

func moment(at *time.Time) any {
	if at == nil {
		return nil
	}
	return timeprec.ISO(*at)
}

func price(value *pydec.Dec) any {
	if value == nil {
		return nil
	}
	return value.String()
}

func texts(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
