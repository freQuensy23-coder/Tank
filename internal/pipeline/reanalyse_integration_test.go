//go:build integration

package pipeline

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

func (w *world) failed(id, outcome string) {
	w.t.Helper()
	w.exec(`UPDATE tank.items SET status = 'FAILED', outcome = $2 WHERE item_id = $1`, id, outcome)
}

func (w *world) taken() {
	w.t.Helper()
	w.exec(`UPDATE tank.agent_messages m SET seq = t.n FROM (
	SELECT id, row_number() OVER (PARTITION BY session_id ORDER BY id) AS n FROM tank.agent_messages) t WHERE t.id = m.id`)
}

func (w *world) reanalyse(id, reason string) contracts.Reanalysis {
	w.t.Helper()
	var result contracts.Reanalysis
	must(w.t, w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) (err error) {
		result, err = w.p.Reanalyse(ctx, tx, id, reason)
		return err
	}))
	return result
}

func (w *world) session(id string) string {
	w.t.Helper()
	return w.list(`SELECT concat_ws(' ', status, status_reason) FROM tank.agent_sessions WHERE session_id = '`+id+`'`, nil)
}

func TestPort_reanalyse_lists_and_requeues_only_incomplete_items(t *testing.T) {
	w := newWorld(t)
	for i, row := range []struct {
		id, outcome string
		status      rows.ItemStatus
	}{
		{"incomplete", "AGENT_INCOMPLETE", rows.ItemFailed}, {"session-failed", "SESSION_FAILED", rows.ItemFailed},
		{"rejected", "NO_EVENT: x", rows.ItemDone}, {"filtered", "BELOW_CUTOFF", rows.ItemFilteredOut},
		{"unread", "HTTPStatusError", rows.ItemFailed}, {"done", "SESSION_FAILED", rows.ItemDone},
		{"pending", "", rows.ItemWithAgent}, {"earlier", "SESSION_FAILED", rows.ItemFailed},
	} {
		w.item(row.id, "S30", row.id, func(item *rows.Item) {
			item.ObservedAt = item.ObservedAt.Add(time.Duration(i) * time.Minute)
			if row.id == "earlier" {
				item.ObservedAt = item.ObservedAt.Add(-time.Hour)
			}
			item.Status, item.Outcome = row.status, &row.outcome
		})
	}
	found := func(ids []string, limit int) string {
		t.Helper()
		listed, err := UnfinishedItems(w.ctx(), w.env.Store, ids, limit)
		must(t, err)
		var text []string
		for _, row := range listed {
			text = append(text, fmt.Sprint(row.ItemID, " ", row.Outcome, " ", row.Number))
		}
		return strings.Join(text, ", ")
	}
	same(t, found(nil, 100), "earlier SESSION_FAILED 1, incomplete AGENT_INCOMPLETE 1, session-failed SESSION_FAILED 1")
	same(t, found([]string{}, 1), "earlier SESSION_FAILED 1")
	same(t, found([]string{"rejected", "session-failed", "nobody"}, 100), "session-failed SESSION_FAILED 1")
	for _, id := range []string{"rejected", "filtered", "unread", "done", "pending"} {
		before := w.state(id)
		if got := w.reanalyse(id, ""); got.Number != 0 {
			t.Error(id, got)
		}
		same(t, w.state(id), before)
	}
	same(t, w.cards.take(), "")
	if got := w.reanalyse("incomplete", ""); got != (contracts.Reanalysis{ItemID: "incomplete", Number: 1}) {
		t.Fatal(got)
	}
	same(t, w.state("incomplete"), "NEW - - - 0")
	same(t, w.cards.take(), "incomplete")
	if got := w.reanalyse("incomplete", ""); got.Number != 0 {
		t.Fatal(got)
	}
	same(t, found(nil, 100), "earlier SESSION_FAILED 1, session-failed SESSION_FAILED 1")
	err := w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
		_, err := w.p.Reanalyse(ctx, tx, "nobody", "")
		return err
	})
	if fault.KindOf(err) != "KeyError" {
		t.Fatal(err)
	}
}

func TestPort_reanalysed_item_is_routed_as_a_new_agent_input(t *testing.T) {
	w := newWorld(t)
	w.item("i", "S30", "nothing known")
	w.settle()
	first := *w.get("i").SessionID
	w.taken()
	w.failed("i", "AGENT_INCOMPLETE")
	w.env.Clock.Advance(48 * time.Hour)
	if got := w.reanalyse("i", "operator"); got.Number != 1 {
		t.Fatal(got)
	}
	same(t, w.session(first), "CLOSED operator")
	w.settle()
	same(t, w.state("i"), "WITH_AGENT - NEW_SESSION - 0")
	second := *w.get("i").SessionID
	if second == first || w.get("i").Route.Reanalysis != 1 {
		t.Fatal(second, w.get("i").Route)
	}
	same(t, string(w.message("i")), `{"kind":"NEW_ITEM","item_id":"i","reanalysis_attempt":1}`)
	w.taken()
	w.failed("i", "SESSION_FAILED")
	w.exec(`UPDATE tank.agent_sessions SET status = 'FAILED', status_reason = 'x', closed_at = $2 WHERE session_id = $1`, second, w.env.Clock.Now())
	if got := w.reanalyse("i", ""); got.Number != 2 {
		t.Fatal(got)
	}
	same(t, w.session(second), "FAILED x")
}

func TestReanalysedItemReturnsToTheOpenSessionOfItsEvent(t *testing.T) {
	w := newWorld(t)
	w.scores(map[string]float64{"e": 0.9})
	w.event("e", "aave", time.Hour)
	w.item("i", "S30", "Aave")
	w.settle()
	w.taken()
	w.failed("i", "AGENT_INCOMPLETE")
	w.env.Clock.Advance(24 * time.Hour)
	w.reanalyse("i", "")
	same(t, w.session("s-e"), "OPEN")
	w.settle()
	same(t, w.state("i"), "WITH_AGENT - ADDED e 0")
	same(t, string(w.message("i")), `{"kind":"ITEM_ADDED","item_id":"i","event_id":"e","reanalysis_attempt":1}`)
	same(t, w.list(`SELECT dedup_key FROM tank.agent_messages WHERE session_id = 's-e' ORDER BY id`, nil), "item:i | item:i:1")
}

func TestReanalysisLeavesASessionWithWaitingOrRunningWork(t *testing.T) {
	w := newWorld(t)
	w.item("waiting", "S30", "x")
	w.item("running", "S30", "y")
	w.settle()
	waiting, running := *w.get("waiting").SessionID, *w.get("running").SessionID
	w.taken()
	w.exec(`INSERT INTO tank.agent_messages (session_id, kind, dedup_key, content) VALUES ($1, 'INPUT', 'telegram:1', '{}')`, waiting)
	w.exec(`UPDATE tank.agent_sessions SET turn_started_at = $2 WHERE session_id = $1`, running, w.env.Clock.Now())
	for _, id := range []string{"waiting", "running"} {
		w.failed(id, "AGENT_INCOMPLETE")
		if got := w.reanalyse(id, ""); got.Number != 1 {
			t.Fatal(got)
		}
	}
	same(t, w.session(waiting), "OPEN")
	same(t, w.session(running), "OPEN")
	w.settle()
	if again := *w.get("waiting").SessionID; again == waiting {
		t.Fatal("the item returned to its old session")
	}
}

func TestTwoReanalysesOfOneItemQueueItOnce(t *testing.T) {
	w := newWorld(t)
	w.item("i", "S30", "x")
	w.settle()
	w.taken()
	w.failed("i", "AGENT_INCOMPLETE")
	numbers := make([]int, 8)
	var group sync.WaitGroup
	for i := range numbers {
		group.Go(func() { numbers[i] = w.reanalyse("i", "").Number })
	}
	group.Wait()
	sum := 0
	for _, number := range numbers {
		sum += number
	}
	if sum != 1 || w.get("i").Route.Reanalysis != 1 {
		t.Fatal(numbers)
	}
}

func TestReanalysisThatCannotTouchTheCardChangesNothing(t *testing.T) {
	w := newWorld(t)
	w.item("i", "S30", "x")
	w.settle()
	w.taken()
	w.failed("i", "AGENT_INCOMPLETE")
	w.cards.refuse(errors.New("private text"))
	if err := w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
		_, err := w.p.Reanalyse(ctx, tx, "i", "")
		return err
	}); err == nil {
		t.Fatal("no error")
	}
	same(t, w.state("i"), "FAILED AGENT_INCOMPLETE NEW_SESSION - 0")
	same(t, w.session(*w.get("i").SessionID), "OPEN")
}
