//go:build integration

package write_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const waiting = `SELECT concat_ws(' ', session_id, dedup_key) FROM tank.agent_messages
WHERE seq IS NULL AND kind = 'INPUT' ORDER BY session_id, id`

func into(eventID string) string { return `{"event_id": "` + eventID + `"}` }

func (w *world) pair(changes ...string) (earlier, later string) {
	w.t.Helper()
	first := w.item(1, "S01")
	earlier = w.record("A", first, changes...)
	w.env.Clock.Advance(time.Minute)
	second := w.item(2, "S01")
	later = w.record("B", second, changes...)
	w.cards.taken()
	return earlier, later
}

func (w *world) input(sessionID, key string) {
	w.t.Helper()
	w.exec(`INSERT INTO tank.agent_messages (session_id, kind, dedup_key, content, created_at) VALUES ($1, 'INPUT', $2, '{}', $3)`,
		sessionID, key, w.env.Clock.Now())
}

func (w *world) card(eventID, token string) {
	w.t.Helper()
	w.exec(`INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at)
VALUES ($1, 1, 'FULL', 'MAJOR', ARRAY[$2], '{"text": "x"}', '{}', '{}', false, 'b', $3)`, eventID, token, w.env.Clock.Now())
}

func (w *world) openCall(eventID, token string) {
	w.t.Helper()
	w.exec(`INSERT INTO tank.calls (call_id, event_id, token_id, card_version, opened_at) VALUES ($1::text, $2, $3, 1, $4)`,
		"CAL-"+eventID, eventID, token, w.env.Clock.Now())
}

func TestMergeMovesWorkFactsAndContradictions(t *testing.T) {
	w := newWorld(t)
	earlier, later := w.pair(`"class": "MATERIAL"`)
	for n, id := range []string{earlier, later} {
		w.exec(`INSERT INTO tank.watches (watch_id, event_id, kind, origin, text, source_id, due_at, expires_at, status, created_at)
VALUES ($3, $1, 'MILESTONE', 'ANALYST', 'Vote', 'S15', $2::timestamptz + interval '6 days', $2::timestamptz + interval '7 days', 'ARMED',
 $2::timestamptz + make_interval(secs => $4))`, id, w.env.Clock.Now(), fmt.Sprint("CND-", n), n)
	}
	known, fresh, denial := w.item(3, "S01"), w.item(4, "S01"), w.item(5, "S01")
	w.exec(`UPDATE tank.items SET status = 'WITH_AGENT', session_id = 'B' WHERE item_id = ANY($1)`, []string{known, fresh})
	w.ok("B", denial, "report_event", more("NEW_FACT", `"class": "MATERIAL", "stage": "CANCELLED"`, quoted("It is false.", true)))
	w.input("A", "item:"+known)
	for _, key := range []string{"item:" + known, "item:" + fresh, "reminder:1", "telegram:7", "watch:X"} {
		w.input("B", key)
	}
	w.cards.taken()
	shown := w.ok("B", w.list(`SELECT 'ITM-00000000000000000000000002'`), "merge_into", into(earlier))
	same(t, shown["statement"], "Protocol launches.")
	same(t, shown["known_to_us_at"], "2026-12-24T00:00:00Z")

	same(t, w.list(waiting), strings.Join([]string{
		"A item:" + known, "A item:" + known + ":1", "A item:" + fresh, "A watch:X", "A merge:" + later, "B reminder:1",
		"B telegram:7",
	}, " | "))
	same(t, w.list(`SELECT session_id FROM tank.items WHERE item_id = ANY(@ids) ORDER BY item_id`,
		"ids", []string{known, fresh}), "A | A")
	same(t, w.list(`SELECT concat_ws(' ', status, event_id) FROM tank.agent_sessions ORDER BY session_id`),
		"OPEN "+earlier+" | OPEN "+later)
	s := w.load(earlier)
	same(t, len(s.Readings), 3)
	if !eventdom.Fatal(s, "uniswap:UNI") {
		t.Fatal("a FATAL contradiction moves with its reading")
	}
	same(t, w.list(`SELECT concat_ws(' ', status, text) FROM tank.watches WHERE event_id = @id ORDER BY created_at`, "id", earlier),
		"CANCELLED Vote | ARMED Vote")
	same(t, len(w.load(later).Readings), 0)
	absorbed := w.load(later).Event
	same(t, string(absorbed.Lifecycle)+" "+*absorbed.MergedInto, "MERGED "+earlier)
	same(t, w.cards.taken(), "merged "+earlier+" A,B")

	result, err := w.dispatch(w.call("B", "", "merge_into", into(earlier)))
	must(t, err)
	if !strings.Contains(result.Text, "EVENT_SCOPE") {
		t.Fatal(result.Text)
	}
	same(t, len(w.load(earlier).Readings), 3)
}

func (w *world) handle(sessionID, eventID, name string, args record.Record) error {
	w.t.Helper()
	for _, tool := range w.set.Tools() {
		if tool.Name == name {
			return w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
				_, err := tool.Handle(ctx, tx, contracts.ToolCall{Tool: name, SessionID: sessionID, EventID: eventID}, args, nil)
				return err
			})
		}
	}
	return errors.New("no tool " + name)
}

func TestMissingRowsAreNamed(t *testing.T) {
	w := newWorld(t)
	_, later := w.pair()
	const nobody = "EVT-00000000000000000000000099"
	same(t, w.handle("B", later, "merge_into", record.Record{"event_id": nobody}), "Missing evt.events: "+nobody)
	given, err := record.DecodeRecord([]byte(more("SAME_FACT", `"item_id": "ITM-9"`)))
	must(t, err)
	same(t, w.handle("B", later, "report_event", given), "Missing ingest.source_items: ITM-9")
	given["item_id"] = "ITM-00000000000000000000000002"
	same(t, w.handle("B", nobody, "report_event", given), "Missing evt.events: "+nobody)
	same(t, w.handle("B", nobody, "merge_into", record.Record{}), "Missing evt.events: "+nobody)
	same(t, w.handle("B", later, "merge_into", record.Record{"event_id": later}), nil)
}

func TestMergeRefusals(t *testing.T) {
	w := newWorld(t)
	earlier, later := w.pair(`"class": "LOW"`)
	w.refused("A", "", "merge_into", into(later), "Merge target must be the earlier event")
	for _, state := range []string{"CLOSED", "INVALIDATED"} {
		w.exec(`UPDATE tank.events SET lifecycle = $2 WHERE event_id = $1`, earlier, state)
		w.refused("B", "", "merge_into", into(earlier), "merge into an open event")
		same(t, w.handle("B", later, "merge_into", record.Record{"event_id": earlier}), "Merge target must be an open event")
	}
	w.exec(`UPDATE tank.events SET lifecycle = 'OPEN' WHERE event_id = $1`, earlier)
	const blocked = "The event has a card waiting to be sent"
	w.card(later, "uniswap:UNI")
	w.openCall(later, "uniswap:UNI")
	w.exec(`INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, card_version, status, created_at)
VALUES ('OUT', 'CARD', 'card', 1, $1, 1, 'PENDING', $2)`, later, w.env.Clock.Now())
	w.refused("B", "", "merge_into", into(earlier), blocked)
	same(t, w.load(later).Event.Lifecycle, "OPEN")
	same(t, w.list(waiting), "")
	w.exec(`UPDATE tank.telegram_messages SET status = 'SENT', message_id = 5`)
	w.ok("B", "", "merge_into", into(earlier))
	same(t, w.load(later).Event.Lifecycle, "MERGED")
}

func TestAMergeReachesAFreshSessionOfAFailedTargetOnce(t *testing.T) {
	w := newWorld(t)
	earlier, later := w.pair(`"class": "LOW"`)
	w.exec(`UPDATE tank.agent_sessions SET status = 'FAILED', closed_at = $1 WHERE session_id = 'A'`, w.env.Clock.Now())
	w.ok("B", "", "merge_into", into(earlier))
	fresh := w.list(`SELECT session_id FROM tank.agent_sessions WHERE event_id = @id AND status = 'OPEN'`, "id", earlier)
	if fresh == "" || fresh == "A" {
		t.Fatalf("no fresh session: %q", fresh)
	}
	same(t, w.list(waiting), fresh+" merge:"+later)
}

func TestTwoEventsMergedIntoEachOtherAtOnce(t *testing.T) {
	w := newWorld(t)
	earlier, later := w.pair(`"class": "LOW"`)
	w.exec(`UPDATE tank.events SET known_at = $1`, testkit.Now())
	calls := []contracts.ToolCall{
		w.call("A", "", "merge_into", into(later)), w.call("B", "", "merge_into", into(earlier)),
	}
	failures := make([]error, len(calls))
	var group sync.WaitGroup
	for i, call := range calls {
		group.Go(func() { _, failures[i] = w.dispatch(call) })
	}
	group.Wait()
	must(t, errors.Join(failures...))
	same(t, w.list(`SELECT count(*)::text FROM tank.events WHERE lifecycle = 'MERGED'`), "1")
	same(t, w.list(`SELECT count(*)::text FROM tank.event_items r JOIN tank.events e USING (event_id) WHERE e.lifecycle = 'OPEN'`), "2")
	same(t, w.list(`SELECT count(*)::text FROM tank.agent_messages WHERE tool = 'merge_into' AND tool_status = 'ERROR'`), "0")
}

func TestAReportWaitsForAMergeAndIsRefused(t *testing.T) {
	w := newWorld(t)
	earlier, later := w.pair()
	extra := w.item(3, "S01")
	var result contracts.ToolResult
	var failure error
	done := make(chan struct{})
	must(t, w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE tank.events SET lifecycle = 'MERGED', merged_into = $2 WHERE event_id = $1`, later, earlier); err != nil {
			return err
		}
		call := w.call("B", extra, "report_event", more("SAME_FACT"))
		go func() {
			defer close(done)
			result, failure = w.dispatch(call)
		}()
		testkit.Eventually(t, patience, func() bool {
			return w.list(`SELECT 'yes' FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock' LIMIT 1`) != ""
		})
		return nil
	}))
	<-done
	must(t, failure)
	if !strings.Contains(result.Text, "The current event was merged into another event") {
		t.Fatal(result.Text)
	}
	same(t, len(w.load(later).Readings), 1)
}

func TestMergeShowsWhatTheReaderWasNotTold(t *testing.T) {
	w := newWorld(t)
	earlier, later := w.pair(`"class": "LOW"`)
	w.card(earlier, "uniswap:UNI")
	w.exec(`INSERT INTO tank.watches (watch_id, event_id, kind, origin, text, source_id, due_at, expires_at, status, fired_at, created_at)
VALUES ('CND-9', $1, 'MILESTONE', 'ANALYST', 'Vote', 'S15', $2, $2, 'CONFIRMED', $2, $2)`, later, w.env.Clock.Now())
	same(t, w.ok("B", "", "merge_into", into(earlier))["milestone_resolved"], true)
}
