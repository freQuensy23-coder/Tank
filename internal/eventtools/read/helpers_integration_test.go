//go:build integration

package read

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventtools"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/toolargs"
)

const (
	session = "SES-READER"
	story   = "EVT-READER"
	itemID  = "ITM-00000000000000000000000001"
)

func instant(t *testing.T, value any) time.Time {
	t.Helper()
	at, err := timeprec.ParseTime(value)
	must(t, err)
	return at
}

func inTx(t *testing.T, s *store.Store, fn func(ctx context.Context, tx store.Tx) error) {
	t.Helper()
	must(t, s.InTx(testkit.Context(t), fn))
}

func call(t *testing.T, s *store.Store, set *Set, tool string, args record.Record) (value any, err error) {
	t.Helper()
	ctx := testkit.Context(t)
	for _, known := range set.Tools() {
		if known.Name != tool {
			continue
		}
		var prepared any
		if known.Prepare != nil {
			if prepared, err = known.Prepare(ctx, contracts.ToolCall{}, args); err != nil {
				return nil, err
			}
		}
		err = s.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			value, err = known.Handle(ctx, tx, contracts.ToolCall{}, args, prepared)
			return err
		})
		return value, err
	}
	t.Fatalf("no tool %s", tool)
	return nil, nil
}

func event(id string, known time.Time) rows.Event {
	return rows.Event{
		EventID: id, Statement: "News", TokenIDs: []string{}, Lifecycle: rows.LifecycleOpen, KnownAt: known, LastNewsAt: known,
	}
}

func addEvents(t *testing.T, s *store.Store, events ...rows.Event) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		for _, e := range events {
			if err := eventsdb.Create(ctx, tx, e); err != nil {
				return err
			}
		}
		return nil
	})
}

func addSession(t *testing.T, s *store.Store, id, eventID string, status rows.SessionStatus, last time.Time) {
	t.Helper()
	row := rows.Session{
		SessionID: id, EventID: eventID, Status: status, OpenedAt: testkit.Now().AddDate(0, 0, -30), LastInputAt: last,
		Model: "model", PromptVersion: "prompt",
	}
	if status != rows.SessionOpen {
		row.ClosedAt, row.StatusReason = &last, ptr("ended")
	}
	inTx(t, s, func(ctx context.Context, tx store.Tx) error { return agentdb.AddSession(ctx, tx, row) })
}

func reader(t *testing.T, s *store.Store) {
	t.Helper()
	addEvents(t, s, event(story, testkit.Now().AddDate(0, 0, -30)))
	addSession(t, s, session, story, rows.SessionOpen, testkit.Now())
}

func addDecision(t *testing.T, s *store.Store, eventID, sessionID, newsKey string, send bool, at time.Time) {
	t.Helper()
	d := rows.Decision{
		DecisionID: "DEC-" + newsKey, EventID: eventID, SessionID: sessionID, NewsKey: newsKey, Send: send, Reason: "Reason",
		Model: "model", PromptVersion: "prompt", Build: "build", CreatedAt: at,
	}
	if send {
		d.Text, d.SourceURL = ptr("Text"), ptr("https://example.org/news")
	}
	inTx(t, s, func(ctx context.Context, tx store.Tx) error { return eventsdb.AddDecision(ctx, tx, d) })
}

func addInput(t *testing.T, s *store.Store, sessionID, key string, at time.Time) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		_, err := agentdb.AddInput(ctx, tx, rows.Message{
			SessionID: sessionID, DedupKey: &key, Content: json.RawMessage(`{}`), CreatedAt: at,
		})
		return err
	})
}

func addItem(t *testing.T, s *store.Store, item rows.Item) {
	t.Helper()
	if item.ExternalID == "" {
		item.ExternalID = item.ItemID
	}
	if item.ObservedAt.IsZero() {
		item.ObservedAt = testkit.Now()
	}
	if item.Status == "" {
		item.Status = rows.ItemNew
	}
	item.NextAttemptAt, item.ContentHash = item.ObservedAt, ptr("hash of "+item.ItemID)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		_, err := newsdb.Insert(ctx, tx, item)
		return err
	})
}

func addTicker(
	t *testing.T, ch *clickhouse.Client, instrument, token string, source marketdata.SourcePath, at time.Time,
	native, usd string, version uint64,
) {
	t.Helper()
	reading := marketdata.Reading{
		Instrument: marketdata.Instrument{InstrumentID: instrument, TokenID: token, Venue: "venue"},
		Metric:     marketdata.Volume24h, TS: at, Source: source, Value: pydec.MustParse(native),
	}
	if usd != "" {
		reading.ValueUSD = ptr(pydec.MustParse(usd))
	}
	addReading(t, ch, reading, version)
}

func addReading(t *testing.T, ch *clickhouse.Client, reading marketdata.Reading, version uint64) {
	t.Helper()
	list := []marketdata.Row{reading}
	must(t, marketdb.Insert(testkit.Context(t), ch, ch.Database(), marketdata.ReadingsTable, list, reading.TS, version))
}

func dispatcher(t *testing.T, s *store.Store, market MarketPort) *eventtools.Dispatcher {
	t.Helper()
	gen := testkit.Generation(t)
	names, err := identity.New(identity.Deps{Gen: gen})
	must(t, err)
	contract, err := toolargs.New(toolargs.Deps{Gen: gen, Identity: names})
	must(t, err)
	d, err := eventtools.New(eventtools.Deps{
		Store: s, Contract: contract, Sets: []contracts.ToolSet{tools(t, market)}, Secrets: redact.NewSet(),
		Log: slog.New(slog.DiscardHandler),
	})
	must(t, err)
	return d
}

func dispatch(t *testing.T, d *eventtools.Dispatcher, tool, id, raw string) contracts.ToolResult {
	t.Helper()
	got, err := d.Dispatch(testkit.Context(t), contracts.ToolCall{
		Tool: tool, SessionID: session, CallID: id, CalledAt: testkit.Now(), Raw: json.RawMessage(raw),
	}, func(context.Context, store.Tx, contracts.ToolResult) error { return nil })
	must(t, err)
	return got
}

func object(t *testing.T, content string) record.Record {
	t.Helper()
	value, err := record.DecodeRecord([]byte(content))
	must(t, err)
	return value
}

func canonical(t *testing.T, value any) string {
	t.Helper()
	content, err := record.Canonical(value)
	must(t, err)
	return content
}
