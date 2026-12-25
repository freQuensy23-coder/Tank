//go:build integration

package session

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func (w *world) reading(id, event, item string, seconds int) {
	w.t.Helper()
	w.exec(`INSERT INTO tank.event_items (reading_id, event_id, item_id, link, created_at)
VALUES ($1, $2, $3, 'CORROBORATION', $4::timestamptz + make_interval(secs => $5))`, id, event, item, testkit.Now(), seconds)
}

func (s *Service) merge(ctx context.Context, tx store.Tx, survivor, absorbed string) error {
	readings, err := eventsdb.Merge(ctx, tx, survivor, absorbed)
	if err != nil {
		return err
	}
	return s.Merge(ctx, tx, survivor, absorbed, readings)
}

func TestAMergeMovesTheWorkToTheSurvivor(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F")
	w.item("A", "B", "C")
	absorbed := w.postItem(s, contracts.Address{EventID: "E"}, "A", contracts.ItemAdded).SessionID
	w.onRun(func(context.Context, contracts.Turn) (string, error) { w.finishItem("A"); return "", nil })
	w.settle(s)
	survivor := w.mustPost(s, fired("F", "W1"))
	w.postItem(s, contracts.Address{EventID: "E"}, "B", contracts.ItemAdded)
	w.mustPost(s, fired("E", "W2"))
	w.mustPost(s, question(absorbed, 1))
	w.exec(`INSERT INTO tank.agent_messages (session_id, kind, dedup_key, content, created_at) VALUES ($1, 'INPUT', 'reminder:1', '{}', now())`, absorbed)
	w.reading("R1", "E", "A", 1)
	w.reading("R2", "E", "C", 2)
	w.reading("R3", "E", "A", 3)
	w.tx(func(ctx context.Context, tx store.Tx) error { return s.merge(ctx, tx, "F", "E") })

	same(t, w.waiting(absorbed), "telegram:1 | reminder:1")
	same(t, w.waiting(survivor), "watch:W1 | item:B | watch:W2 | merge:E")
	same(t, w.itemState("A"), "DONE - "+absorbed)
	same(t, w.itemState("B"), "WITH_AGENT - "+survivor)
	same(t, w.session(absorbed).Status, "OPEN")
	same(t, w.list(`SELECT content->>'payload' FROM tank.agent_messages WHERE dedup_key = 'merge:E'`, nil),
		`{"kind":"ITEM_ADDED","event_id":"F","absorbed_event_id":"E","item_ids":["A","C"],"reading_ids":["R1","R2","R3"]}`)

	w.tx(func(ctx context.Context, tx store.Tx) error { return s.Merge(ctx, tx, "F", "E", []string{"R1"}) })
	same(t, w.waiting(survivor), "watch:W1 | item:B | watch:W2 | merge:E")
}

func TestAMergeDropsTheWaitingBackgroundWorkOfTheAbsorbedEvent(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F")
	absorbed := w.mustPost(s, research("E"))
	posted, err := w.post(s, contracts.Input{
		To: contracts.Address{EventID: "E"}, Kind: contracts.ScheduleWake, Key: contracts.KeyScheduleWake("W", testkit.Now()),
		Priority: contracts.WakePriority, Payload: []byte(`{"kind":"SCHEDULE_WAKE","event_id":"E"}`),
	})
	must(t, err)
	same(t, posted.SessionID, absorbed)
	w.mustPost(s, fired("E", "W2"))
	survivor := w.mustPost(s, research("F"))
	same(t, w.waiting(absorbed), "watch:W2 | wake:W:20261224T0000 | research:E")
	w.tx(func(ctx context.Context, tx store.Tx) error { return s.merge(ctx, tx, "F", "E") })
	same(t, w.waiting(absorbed), "")
	same(t, w.waiting(survivor), "watch:W2 | merge:E | research:F")
}

func TestAMergeOpensASessionForTheSurvivor(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F")
	w.tx(func(ctx context.Context, tx store.Tx) error { return s.merge(ctx, tx, "F", "E") })
	id := w.sessions()
	same(t, *w.session(id).EventID, "F")
	same(t, w.waiting(id), "merge:E")
	same(t, w.list(`SELECT content->'payload'->>'item_ids' FROM tank.agent_messages`, nil), "[]")
	err := w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
		return s.Merge(ctx, tx, "F", "E", []string{"none"})
	})
	same(t, fault.KindOf(err), "KeyError")
}

func TestAMergeInsideATurn(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F")
	w.item("A")
	absorbed := w.postItem(s, contracts.Address{EventID: "E"}, "A", contracts.ItemAdded).SessionID
	w.reading("R1", "E", "A", 1)
	w.onRun(func(_ context.Context, turn contracts.Turn) (string, error) {
		if turn.Session.SessionID == absorbed {
			w.tx(func(ctx context.Context, tx store.Tx) error { return s.merge(ctx, tx, "F", "E") })
			w.finishItem("A")
		}
		return "", nil
	})
	w.settle(s)
	turns := w.ran()
	if len(turns) != 2 || turns[1].Kind != contracts.ItemAdded || turns[1].ItemID != "A" || *turns[1].Session.EventID != "F" {
		t.Fatalf("%+v", turns)
	}
	same(t, w.read(absorbed), "item:A")
	same(t, w.session(absorbed).Status, "OPEN")
	same(t, w.read(turns[1].Session.SessionID), "merge:E")
}

func TestAFailedMergeInputMarksItsItems(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F")
	w.item("A", "B")
	w.exec(`UPDATE tank.items SET status = 'DONE'`)
	w.reading("R1", "E", "A", 1)
	w.reading("R2", "E", "B", 2)
	w.tx(func(ctx context.Context, tx store.Tx) error { return s.merge(ctx, tx, "F", "E") })
	w.onRun(failing("x"))
	w.failTwice(s)
	same(t, w.itemState("A")+" | "+w.itemState("B"), "DONE SESSION_FAILED - | DONE SESSION_FAILED -")
	same(t, len(w.notices), 0)
}

func TestPostsAndMergesAtOnceLoseNoInput(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F")
	w.mustPost(s, fired("F", "first"))
	w.mustPost(s, fired("E", "first-e"))
	var workers sync.WaitGroup
	errs := make([]error, 11)
	for i := range 10 {
		workers.Go(func() {
			errs[i] = w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
				_, err := s.Post(ctx, tx, fired("E", string(rune('a'+i))))
				return err
			})
		})
	}
	workers.Go(func() {
		errs[10] = w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error { return s.merge(ctx, tx, "F", "E") })
	})
	workers.Wait()
	must(t, errors.Join(errs...))
	target := w.list(`SELECT session_id FROM tank.agent_sessions WHERE event_id = 'F'`, nil)
	same(t, len(strings.Split(w.waiting(target), " | ")), 13)
	same(t, w.list(`SELECT count(*)::text FROM tank.agent_messages`, nil), 13)
}

func TestANewsItemLeftUnfinishedByAMergeGoesToTheSurvivor(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F")
	w.item("A")
	absorbed := w.postItem(s, contracts.Address{EventID: "E"}, "A", contracts.ItemAdded).SessionID
	w.onRun(func(_ context.Context, turn contracts.Turn) (string, error) {
		if turn.Session.SessionID == absorbed && len(w.ran()) == 1 {
			w.tx(func(ctx context.Context, tx store.Tx) error { return s.merge(ctx, tx, "F", "E") })
		}
		return "", nil
	})
	w.settle(s)
	same(t, w.itemState("A"), "NEW - -")
	same(t, w.read(absorbed)+w.waiting(absorbed), "item:A")
	same(t, w.session(absorbed).RemindersSent, 0)
	same(t, len(w.ran()), 2)
}
