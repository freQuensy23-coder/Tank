//go:build integration

package session

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/agent/modelctx"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

func (w *world) continuation(id string) string {
	w.t.Helper()
	return w.list(`SELECT concat_ws(' ', p->>'why', round((p->>'spent_seconds')::numeric),
  (SELECT string_agg(used, ',') FROM json_array_elements_text(p->'used') used))
FROM (SELECT content->'payload' AS p, id FROM tank.agent_messages WHERE session_id = @id AND dedup_key LIKE 'continue:%') c ORDER BY id`,
		pgx.NamedArgs{"id": id})
}

func (w *world) texts() []string {
	w.t.Helper()
	var texts []string
	for _, turn := range w.ran() {
		var content rows.InputContent
		must(w.t, json.Unmarshal(turn.Input.Content, &content))
		texts = append(texts, *content.Text)
	}
	return texts
}

func (w *world) untilStopped(minutes time.Duration) func(context.Context, contracts.Turn) (string, error) {
	return func(ctx context.Context, _ contracts.Turn) (string, error) {
		w.clock.Advance(minutes * time.Minute)
		<-ctx.Done()
		return "", ctx.Err()
	}
}

func (w *world) inTurn(runs ...func(context.Context, contracts.Turn) (string, error)) {
	next := 0
	w.onRun(func(ctx context.Context, turn contracts.Turn) (string, error) {
		next++
		if next > len(runs) {
			w.t.Errorf("turn %d was not expected", next)
			return "", nil
		}
		return runs[next-1](ctx, turn)
	})
}

func silent(context.Context, contracts.Turn) (string, error) { return "no decision", nil }

func TestNewsWithoutADecisionIsContinuedOnceAndThenGivenUp(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.item("A")
	id := w.postItem(s, "E", "A", contracts.ItemAdded).SessionID
	w.inTurn(silent, silent)
	w.settle(s)
	turns := w.ran()
	same(t, w.list(`SELECT dedup_key FROM tank.agent_messages WHERE kind = 'INPUT' ORDER BY seq`, nil),
		"item:A | "+contracts.KeyContinue(turns[0].Input.ID))
	same(t, w.continuation(id), "NO_DECISION 0 NO_DECISION")
	same(t, string(turns[1].Kind)+" "+turns[1].ItemID+" "+turns[1].NewsKey, "ITEM_ADDED A item:A")
	same(t, w.itemState("A"), "FAILED AGENT_INCOMPLETE "+id)
	same(t, strings.Join(w.notices, ""), id+" CONTINUE AGENT_INCOMPLETE")
	same(t, w.session(id).Status, "OPEN")
	same(t, len(w.recorded()), 0)
}

func TestADateWithoutADecisionIsGivenUpToo(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, milestone("E", "M"))
	w.inTurn(silent, silent)
	w.settle(s)
	same(t, w.read(id), "milestone:M | continue")
	same(t, w.ran()[1].MilestoneID, "M")
	same(t, strings.Join(w.notices, ""), id+" CONTINUE AGENT_INCOMPLETE")
}

func TestADecisionInTheContinuationIsEnough(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.item("A")
	id := w.postItem(s, "E", "A", contracts.ItemAdded).SessionID
	w.inTurn(silent, w.deciding(""))
	w.settle(s)
	same(t, w.itemState("A"), "DONE - "+id)
	same(t, len(w.notices), 0)
}

func TestAfterTheTimeLimitThereAreFiveMinutesToDecide(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.item("A")
	id := w.postItem(s, "E", "A", contracts.NewItem).SessionID
	began := w.clock.Now()
	w.inTurn(w.untilStopped(30), w.untilStopped(5))
	w.settle(s)
	same(t, w.read(id), "item:A | continue")
	same(t, w.continuation(id), "TIME_LIMIT 1800 TIME_LIMIT")
	for i, minutes := range []time.Duration{30, 35} {
		if end := modelctx.EndsAt(began.Add(minutes * time.Minute)); !strings.HasSuffix(w.texts()[i], " until "+end) {
			t.Errorf("turn %d was told %s, want %s", i, w.texts()[i], end)
		}
	}
	same(t, w.itemState("A"), "FAILED AGENT_INCOMPLETE "+id)
	same(t, strings.Join(w.notices, ""), id+" CONTINUE AGENT_INCOMPLETE")
}

func TestEachReasonContinuesTheNewsOnce(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.item("A")
	id := w.postItem(s, "E", "A", contracts.NewItem).SessionID
	w.inTurn(w.untilStopped(30), silent, silent)
	w.settle(s)
	same(t, w.read(id), "item:A | continue | continue")
	same(t, w.continuation(id), "TIME_LIMIT 1800 TIME_LIMIT | NO_DECISION 1800 TIME_LIMIT,NO_DECISION")
	same(t, w.itemState("A"), "FAILED AGENT_INCOMPLETE "+id)
}

func TestAQuestionInterruptsTheNewsAndTheTimeIsSummed(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.item("A", "B")
	id := w.postItem(s, "E", "A", contracts.NewItem).SessionID
	began := w.clock.Now()
	asked := func(number int64, minutes time.Duration) func(context.Context, contracts.Turn) (string, error) {
		return func(ctx context.Context, turn contracts.Turn) (string, error) {
			w.clock.Advance(minutes * time.Minute)
			w.mustPost(s, question(id, number))
			return w.untilStopped(0)(ctx, turn)
		}
	}
	answer := func(context.Context, contracts.Turn) (string, error) { return "answer", nil }
	w.postItem(s, "E", "B", contracts.ItemAdded)
	w.inTurn(asked(1, 10), answer, asked(2, 15), answer, w.deciding(""), w.deciding(""))
	w.settle(s)
	same(t, w.read(id), "item:A | telegram:1 | continue | telegram:2 | continue | item:B")
	same(t, w.continuation(id), "INTERRUPTED 600 | INTERRUPTED 1500")
	same(t, strings.Join(w.recorded(), " | "), "1 true answer | 2 true answer")
	for _, i := range []int{0, 2, 4} {
		if end := modelctx.EndsAt(began.Add(30 * time.Minute)); !strings.HasSuffix(w.texts()[i], " until "+end) {
			t.Errorf("turn %d was told %s, want %s", i, w.texts()[i], end)
		}
	}
	same(t, w.itemState("A")+" / "+w.itemState("B"), "DONE - "+id+" / DONE - "+id)
}

func TestAnInterruptionAfterTheLastMinuteIsTheTimeLimit(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, milestone("E", "M"))
	w.inTurn(func(ctx context.Context, _ contracts.Turn) (string, error) {
		w.mustPost(s, question(id, 1))
		<-ctx.Done()
		w.clock.Advance(31 * time.Minute)
		return "", ctx.Err()
	}, w.deciding("answer"), w.deciding(""))
	w.settle(s)
	same(t, w.read(id), "milestone:M | telegram:1 | continue")
	same(t, w.continuation(id), "TIME_LIMIT 1860 TIME_LIMIT")
}

func TestADecisionBeforeACrashEndsTheNews(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.item("A")
	id := w.postItem(s, "E", "A", contracts.NewItem).SessionID
	ctx, crash := context.WithCancel(w.ctx())
	w.inTurn(func(_ context.Context, turn contracts.Turn) (string, error) {
		w.decide(turn)
		crash()
		return "", context.Canceled
	}, silent)
	_ = s.Run(ctx)
	if w.session(id).TurnStartedAt == nil {
		t.Fatal("the turn ended with the crash")
	}
	w.settle(w.service())
	same(t, w.read(id), "item:A")
	same(t, w.waiting(id), "")
	same(t, w.itemState("A"), "DONE - "+id)
	same(t, len(w.notices), 0)
}
