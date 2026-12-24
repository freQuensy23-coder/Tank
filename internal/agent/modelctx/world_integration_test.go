//go:build integration

package modelctx

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	sessionID = "SES-00000000000000000000000001"
	eventID   = "EVT-00000000000000000000000001"
	watchID   = "CND-00000000000000000000000001"
	callID    = "CAL-00000000000000000000000001"
	readingID = "OBS-00000000000000000000000001"
	itemOne   = "ITM-00000000000000000000000001"
)

type givenItem struct {
	Source struct {
		SourceID string `json:"source_id"`
	} `json:"source"`
	Stored struct {
		Title              *string         `json:"title"`
		Body               *string         `json:"body"`
		URL                *string         `json:"url"`
		ObservedAt         time.Time       `json:"observed_at"`
		PublishedAt        *time.Time      `json:"published_at"`
		PublishedPrecision *rows.Precision `json:"published_precision"`
		Meta               json.RawMessage `json:"meta"`
	} `json:"stored"`
}

type extraction struct {
	Statement string        `json:"statement"`
	Certainty string        `json:"certainty"`
	Reason    string        `json:"certainty_reason"`
	Entities  []rows.Entity `json:"entities"`
	TokenIDs  []string      `json:"token_ids"`
	EventTime struct {
		Value *time.Time `json:"value"`
	} `json:"event_time"`
	PublicAt struct {
		Value *time.Time `json:"value"`
		Basis string     `json:"basis"`
	} `json:"public_at"`
	Freshness string      `json:"freshness"`
	Claims    []rows.Fact `json:"claims"`
	Milestone *struct {
		Kind     string    `json:"kind"`
		DueAt    time.Time `json:"due_at"`
		SourceID string    `json:"source_id"`
	} `json:"next_milestone"`
}

type world struct {
	t       *testing.T
	store   *store.Store
	context *Context
	session rows.Session
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, store: testkit.Postgres(t), context: build(t), session: rows.Session{SessionID: sessionID}}
	w.exec(`INSERT INTO tank.agent_sessions
(session_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
VALUES ($1, 'OPEN', now(), now(), '{}', 'm', 'p')`, sessionID)
	return w
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	_, err := w.store.Exec(testkit.Context(w.t), sql, args...)
	must(w.t, err)
}

func (w *world) inTx(run func(ctx context.Context, tx store.Tx) error) {
	w.t.Helper()
	must(w.t, w.store.InTx(testkit.Context(w.t), run))
}

func (w *world) addItems(given ...givenItem) {
	w.t.Helper()
	w.inTx(func(ctx context.Context, tx store.Tx) error {
		for i, one := range given {
			meta, err := record.DecodeRecord(one.Stored.Meta)
			if err != nil {
				return err
			}
			id := itemOne[:len(itemOne)-1] + strconv.Itoa(i+1)
			if _, err := newsdb.Insert(ctx, tx, rows.Item{
				ItemID: id, SourceID: one.Source.SourceID, ExternalID: id, Title: one.Stored.Title,
				Body: one.Stored.Body, URL: one.Stored.URL, ObservedAt: one.Stored.ObservedAt,
				PublishedAt: one.Stored.PublishedAt, PublishedPrecision: one.Stored.PublishedPrecision,
				Meta: meta, Status: "EVIDENCE",
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

func (w *world) addEvent(x extraction, known time.Time) {
	w.t.Helper()
	reading := rows.Reading{
		ReadingID: readingID, EventID: eventID, ItemID: itemOne, Link: rows.LinkOrigin,
		PublicBasis: &x.PublicAt.Basis, Facts: x.Claims, CreatedAt: known,
	}
	for i := range reading.Facts {
		if fact := &reading.Facts[i]; len(fact.Evidence) == 0 {
			fact.Evidence = []rows.Citation{{ItemID: itemOne, Quote: fact.Quote}}
		}
	}
	event, err := eventdom.ApplyReading(rows.Event{
		EventID: eventID, Statement: x.Statement, TokenIDs: x.TokenIDs, Entities: x.Entities,
		Lifecycle: rows.LifecycleOpen, Stage: "RUMOR", Certainty: x.Certainty, CertaintyReason: &x.Reason,
		Freshness: &x.Freshness, EventTime: x.EventTime.Value, PublicAt: x.PublicAt.Value,
		KnownAt: known, LastNewsAt: known,
	}, &reading)
	must(w.t, err)
	w.inTx(func(ctx context.Context, tx store.Tx) error {
		if err := eventsdb.Insert(ctx, tx, event); err != nil {
			return err
		}
		if x.Milestone != nil {
			if err := eventsdb.AddWatch(ctx, tx, rows.Watch{
				WatchID: watchID, EventID: eventID, Kind: rows.WatchMilestone, Origin: "ANALYST", Text: x.Milestone.Kind,
				SourceID: &x.Milestone.SourceID, DueAt: &x.Milestone.DueAt, Status: rows.WatchArmed,
				ExpiresAt: x.Milestone.DueAt.Add(time.Hour), CreatedAt: known,
			}); err != nil {
				return err
			}
		}
		return eventsdb.AddReading(ctx, tx, reading)
	})
	id := eventID
	w.session.EventID = &id
}

func (w *world) expireCall(at time.Time) {
	w.t.Helper()
	w.exec(`INSERT INTO tank.cards
(event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at)
VALUES ($1, 1, 'FULL', 'MATERIAL', '{world:WLD}', '{"text": "card"}', '{}', '{}', false, 'b', $2)`, eventID, at.Add(-time.Hour))
	w.exec(`INSERT INTO tank.calls (call_id, event_id, token_id, card_version, opened_at, closed_at, closed_by)
VALUES ($1, $2, 'world:WLD', 1, $3, $4, 'EXPIRED')`, callID, eventID, at.Add(-time.Hour), at)
}

func (w *world) input(seq int, key string) {
	w.t.Helper()
	w.exec(`INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, content) VALUES ($1, $2, 'INPUT', $3, '{}')`,
		sessionID, seq, key)
}

func (w *world) result(seq int, tool, status, content string) {
	w.t.Helper()
	w.exec(`INSERT INTO tank.agent_messages (session_id, seq, kind, call_id, tool, tool_status, content)
VALUES ($1, $2, 'TOOL_RESULT', $3, $4, $5, $6)`, sessionID, seq, "call-"+strconv.Itoa(seq), tool, status, content)
}

func (w *world) message(kind contracts.InputKind, payload record.Record) (string, error) {
	w.t.Helper()
	raw, err := record.Dumps(payload, record.Style{SortKeys: true})
	must(w.t, err)
	return w.context.Message(testkit.Context(w.t), w.store, w.session, kind, raw)
}

func (w *world) shown(kind contracts.InputKind, payload record.Record) record.Record {
	w.t.Helper()
	text, err := w.message(kind, payload)
	must(w.t, err)
	content, err := record.DecodeRecord([]byte(text))
	must(w.t, err)
	return content
}
