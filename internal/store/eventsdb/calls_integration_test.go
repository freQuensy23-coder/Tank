//go:build integration

package eventsdb_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestACardIsStoredAndReadBack(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1")
	exec(t, s, `INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
VALUES ('SES-1', 'EVT-1', 'OPEN', $1, $1, '{}', 'm', 'p')`, at)
	want := card("EVT-1", 2, rows.CardUpdate, at)
	want.Body.RichMessage, want.Immediate, want.AnalysisIDs = json.RawMessage(`{"n": 1.10}`), true, []string{"MTA-1"}
	want.SessionID, want.Model, want.PromptVersion = ptr("SES-1"), ptr("m"), ptr("p")
	want.Evidence, want.Reviews = record.Record{"milestone_watch_ids": []any{"CND-1"}}, []rows.Review{{Label: "LATE"}}
	addCard(t, s, want, "PENDING")
	addCard(t, s, card("EVT-1", 1, rows.CardFull, at), "SENT")
	stored, err := eventsdb.Card(ctx, s, "EVT-1", 2)
	must(t, err)
	same(t, "card", stored, want)
	cards, err := eventsdb.Cards(ctx, s, "EVT-1")
	must(t, err)
	if len(cards) != 2 || cards[0].Version != 1 || cards[1].Version != 2 || cards[0].Evidence == nil || len(cards[0].AnalysisIDs) != 0 {
		t.Fatalf("%+v", cards)
	}
	plain, err := eventsdb.Card(ctx, s, "EVT-1", 1)
	must(t, err)
	if plain.Body.RichMessage != nil || cards[0].Body.RichMessage != nil {
		t.Fatalf("a card without a layout has the layout %s", plain.Body.RichMessage)
	}
	absent, err := eventsdb.Card(ctx, s, "EVT-1", 3)
	if absent != nil || err != nil {
		t.Fatalf("%v %v", absent, err)
	}
	refusedBy(t, s.InTx(ctx, func(ctx context.Context, tx store.Tx) error { return eventsdb.AddCard(ctx, tx, want) }), "cards_pkey")
}

func TestAnOldCallIsImportedOnce(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1")
	addCard(t, s, card("EVT-1", 1, rows.CardFull, at), "SENT")
	first := call("CAL-1", "EVT-1", "AAVE", 1, at)
	first.EntryPrice, first.InvalidationPrice = ptr(pydec.MustParse("300.50")), ptr(pydec.MustParse("1E-7"))
	expect(t, "opened", startCall(t, s, first), true)
	expect(t, "second open call", startCall(t, s, call("CAL-2", "EVT-1", "AAVE", 1, at)), false)
	expect(t, "same call again", startCall(t, s, first), false)
	expect(t, "other token without prices", startCall(t, s, call("CAL-3", "EVT-1", "UNI", 1, at.Add(time.Second))), true)
	expect(t, "open calls", text(t, s, "SELECT concat_ws(' ', call_id, entry_price, invalidation_price) FROM tank.calls ORDER BY call_id"),
		"CAL-1 300.50 0.0000001, CAL-3")
	exec(t, s, "UPDATE tank.calls SET closed_at = $1::timestamptz, closed_by = 'EXIT' WHERE call_id = 'CAL-1'", at.Add(time.Hour))
	expect(t, "settled twice after the end", startCall(t, s, first), false)
	expect(t, "started again after EXIT", startCall(t, s, call("CAL-4", "EVT-1", "AAVE", 1, at.Add(time.Hour))), true)
	expect(t, "calls", text(t, s, "SELECT concat_ws(' ', call_id, closed_by) FROM tank.calls ORDER BY call_id"), "CAL-1 EXIT, CAL-3, CAL-4")
}
