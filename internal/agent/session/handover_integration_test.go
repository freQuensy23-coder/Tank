//go:build integration

package session

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
)

func (w *world) handOver(s *Service, item, from, to string, whole bool) error {
	return w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
		if whole {
			if err := eventsdb.Merge(ctx, tx, to, from); err != nil {
				return err
			}
		}
		return s.HandOver(ctx, tx, item, from, to, whole)
	})
}

func (w *world) story(item string) string {
	w.t.Helper()
	return w.list(`SELECT concat_ws(' ', event_id, route->>'handed_from') FROM tank.items WHERE item_id = @id`, pgx.NamedArgs{"id": item})
}

func (w *world) openSession(event string) string {
	w.t.Helper()
	return w.list(`SELECT session_id FROM tank.agent_sessions WHERE event_id = @id AND status = 'OPEN'`, pgx.NamedArgs{"id": event})
}

func TestADoubleStoryIsHandedOverWithWhatWaits(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F")
	w.item("A")
	old := w.postItem(s, "E", "A", contracts.NewItem).SessionID
	w.mustPost(s, milestone("E", "M"))
	w.onRun(func(ctx context.Context, turn contracts.Turn) (string, error) {
		if turn.Session.SessionID != old || turn.Kind == contracts.UserQuestion {
			return w.deciding("answer")(ctx, turn)
		}
		w.mustPost(s, question(old, 1))
		return "", w.handOver(s, "A", "E", "F", true)
	})
	w.settle(s)
	target := w.openSession("F")
	same(t, w.read(old), "item:A | telegram:1")
	same(t, w.read(target), "milestone:M | item:A")
	same(t, w.list(`SELECT content->>'payload' FROM tank.agent_messages WHERE session_id = @id AND dedup_key = 'item:A'`,
		pgx.NamedArgs{"id": target}), `{"kind":"ITEM_ADDED","item_id":"A","event_id":"F"}`)
	same(t, w.itemState("A"), "DONE - "+target)
	same(t, w.story("A"), "F E")
	same(t, w.recorded(), "[1 true answer]")
	same(t, len(w.notices), 0)
}

func TestOneArticleIsHandedOverAlone(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F")
	w.item("A", "B")
	old := w.postItem(s, "E", "A", contracts.ItemAdded).SessionID
	w.postItem(s, "E", "B", contracts.ItemAdded)
	closed := w.mustPost(s, milestone("F", "M"))
	w.exec(`DELETE FROM tank.agent_messages WHERE session_id = $1`, closed)
	w.exec(`UPDATE tank.agent_sessions SET status = 'CLOSED', closed_at = opened_at WHERE session_id = $1`, closed)
	w.exec(`UPDATE tank.events SET last_news_at = last_news_at - interval '1 day' WHERE event_id = 'F'`)
	w.onRun(func(ctx context.Context, turn contracts.Turn) (string, error) {
		if turn.Session.SessionID == old && turn.ItemID == "A" {
			return "", w.handOver(s, "A", "E", "F", false)
		}
		return w.deciding("")(ctx, turn)
	})
	w.settle(s)
	target := w.openSession("F")
	if target == closed || target == "" {
		t.Fatalf("the article went to the session %q", target)
	}
	same(t, w.read(old), "item:A | item:B")
	same(t, w.read(target), "item:A")
	same(t, w.story("A")+" / "+w.story("B"), "F E / E")
	same(t, w.itemState("A")+" / "+w.itemState("B"), "DONE - "+target+" / DONE - "+old)
	same(t, w.list(`SELECT (last_news_at = @now)::text FROM tank.events WHERE event_id = 'F'`,
		pgx.NamedArgs{"now": w.clock.Now()}), "true")
	same(t, len(w.notices), 0)
}

func TestTwoStoriesHandOverToEachOtherAtOnce(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F")
	w.item("A", "B")
	e := w.postItem(s, "E", "A", contracts.ItemAdded).SessionID
	f := w.postItem(s, "F", "B", contracts.ItemAdded).SessionID
	done := make(chan error, 2)
	go func() { done <- w.handOver(s, "A", "E", "F", false) }()
	go func() { done <- w.handOver(s, "B", "F", "E", false) }()
	must(t, errors.Join(<-done, <-done))
	same(t, w.itemState("A")+" / "+w.itemState("B"), "WITH_AGENT - "+f+" / WITH_AGENT - "+e)
	same(t, w.story("A")+" / "+w.story("B"), "F E / E F")
}

func TestAnArticleThatComesBackIsANewInput(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F")
	w.item("A")
	e := w.postItem(s, "E", "A", contracts.ItemAdded).SessionID
	must(t, w.handOver(s, "A", "E", "F", false))
	must(t, w.handOver(s, "A", "F", "E", false))
	if waiting := w.waiting(e); !strings.HasSuffix(waiting, "item:A:1") {
		t.Fatal(waiting)
	}
}
