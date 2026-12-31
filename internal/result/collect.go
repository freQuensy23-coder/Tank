package result

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	webSource = "WEB"

	itemsSQL = `SELECT item_id, source_id, external_id, url, title, status, outcome, duplicate_of, relevance, route, event_id
FROM tank.items ORDER BY source_id COLLATE "C", external_id COLLATE "C"`

	eventsSQL = `SELECT event_id, statement, token_ids, entities, lifecycle, merged_into, known_at, last_news_at
FROM tank.events ORDER BY known_at, event_id COLLATE "C"`

	analysesSQL = `SELECT analysis_id, event_id, token_id, cutoff, truth
FROM tank.token_analyses ORDER BY created_at, analysis_id COLLATE "C"`

	decisionsSQL = `SELECT d.decision_id, d.event_id, d.item_id, d.milestone_id, d.send, d.text, d.source_url, d.reason,
  d.created_at, m.status AS delivery
FROM tank.decisions d LEFT JOIN tank.telegram_messages m ON m.decision_id = d.decision_id
ORDER BY d.created_at, d.decision_id COLLATE "C"`

	milestonesSQL = `SELECT milestone_id, event_id, text, source_id, token_id, move_percent, due_at, status, fired_at, created_at
FROM tank.milestones ORDER BY due_at, milestone_id COLLATE "C"`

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

type analysisRow struct {
	AnalysisID, EventID, TokenID string
	Cutoff                       time.Time
	Truth                        record.Record
}

type decisionRow struct {
	DecisionID, EventID string
	ItemID, MilestoneID *string
	Send                bool
	Text, SourceURL     *string
	Reason              string
	CreatedAt           time.Time
	Delivery            *rows.TelegramStatus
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
			d.items, d.events, d.analyses, d.decisions, d.milestones, d.results,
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
	found, err := store.Collect[rows.Event](ctx, q, eventsSQL, nil)
	if err != nil {
		return err
	}
	for _, e := range found {
		if err := add(&d.Events, record.Record{
			"event_id": e.EventID, "statement": e.Statement, "lifecycle": e.Lifecycle, "merged_into": e.MergedInto,
			"known_at": moment(&e.KnownAt), "last_news_at": moment(&e.LastNewsAt), "token_ids": texts(e.TokenIDs),
			"entities": e.Entities,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (d *Document) analyses(ctx context.Context, q store.Querier) error {
	found, err := store.Collect[analysisRow](ctx, q, analysesSQL, nil)
	if err != nil {
		return err
	}
	for _, a := range found {
		if err := add(&d.Analyses, record.Record{
			"analysis_id": a.AnalysisID, "event": a.EventID, "token_id": a.TokenID, "cutoff": moment(&a.Cutoff),
			"truth": a.Truth,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (d *Document) decisions(ctx context.Context, q store.Querier) error {
	found, err := store.Collect[decisionRow](ctx, q, decisionsSQL, nil)
	if err != nil {
		return err
	}
	for _, one := range found {
		if err := add(&d.Decisions, record.Record{
			"decision_id": one.DecisionID, "event": one.EventID, "item_id": one.ItemID, "milestone_id": one.MilestoneID,
			"send": one.Send, "text": one.Text, "source_url": one.SourceURL, "reason": one.Reason,
			"created_at": moment(&one.CreatedAt), "delivery": one.Delivery,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (d *Document) milestones(ctx context.Context, q store.Querier) error {
	found, err := store.Collect[rows.Milestone](ctx, q, milestonesSQL, nil)
	if err != nil {
		return err
	}
	for _, m := range found {
		if err := add(&d.Milestones, record.Record{
			"milestone_id": m.MilestoneID, "event": m.EventID, "text": m.Text, "source_id": m.SourceID,
			"token_id": m.TokenID, "move_percent": m.MovePercent,
			"due_at": moment(&m.DueAt), "status": m.Status, "fired_at": moment(m.FiredAt), "created_at": moment(&m.CreatedAt),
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

func texts(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
