//go:build integration

package session

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestANewSubjectOpensASessionForItsItem(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.item("A")
	posted := w.postItem(s, contracts.Address{NewSubject: true}, "A", contracts.NewItem)
	session := w.session(posted.SessionID)
	agent, err := w.env.Gen.Agent()
	must(t, err)
	if session.EventID != nil || session.Status != rows.SessionOpen || session.Model != agent.ModelID ||
		session.PromptVersion != agent.PromptVersion || !session.LastInputAt.Equal(testkit.Now()) {
		t.Fatalf("%+v", session)
	}
	same(t, session.SheetRevisions, map[string]int32{"T": 3})
	same(t, w.waiting(posted.SessionID), "item:A")
	same(t, w.itemState("A"), "WITH_AGENT - "+posted.SessionID)
	same(t, w.list(`SELECT content::text FROM tank.agent_messages`, nil), `{"payload":{"kind":"NEW_ITEM","item_id":"A"}}`)
	same(t, w.items, "[A]")
}

func TestAnItemOfAMergedEventJoinsTheSurvivor(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E1", "E2", "E3")
	w.item("A")
	w.mergeEvent("E1", "E2")
	w.mergeEvent("E2", "E3")
	posted := w.postItem(s, contracts.Address{EventID: "E1"}, "A", contracts.ItemAdded)
	same(t, *w.session(posted.SessionID).EventID, "E3")
	same(t, w.list(`SELECT content->'payload'->>'event_id' FROM tank.agent_messages`, nil), "E3")
}

func TestTheSameInputTwiceDoesNotChangeTheItem(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.item("A")
	first := w.postItem(s, contracts.Address{EventID: "E"}, "A", contracts.ItemAdded)
	w.finishItem("A")
	w.exec(`UPDATE tank.items SET outcome = 'NO_EVENT: x'`)
	before := w.itemState("A")
	for _, to := range []contracts.Address{{EventID: "E"}, {NewSubject: true}} {
		again := w.postItem(s, to, "A", contracts.ItemAdded)
		if !again.Duplicate || again.SessionID != first.SessionID {
			t.Fatal(again)
		}
	}
	same(t, w.itemState("A"), before)
	same(t, w.sessions(), first.SessionID)
	same(t, w.waiting(first.SessionID), "item:A")

	w.mustPost(s, fired("E", "W"))
	posted, err := w.post(s, fired("E", "W"))
	must(t, err)
	if !posted.Duplicate {
		t.Fatal(posted)
	}
	same(t, w.waiting(first.SessionID), "item:A | watch:W")
}

func TestASecondAnalysisInTheSameSessionIsANewInput(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.item("A")
	first := w.postItem(s, contracts.Address{EventID: "E"}, "A", contracts.ItemAdded)
	for n := 1; n <= 2; n++ {
		w.reopen("A")
		w.exec(`UPDATE tank.items SET route = jsonb_build_object('reanalysis', $1::int)`, n)
		again := w.postItem(s, contracts.Address{EventID: "E"}, "A", contracts.ItemAdded)
		if again.Duplicate || again.SessionID != first.SessionID {
			t.Fatal(again)
		}
	}
	same(t, w.waiting(first.SessionID), "item:A | item:A:1 | item:A:2")
	same(t, w.list(`SELECT coalesce(content->'payload'->>'reanalysis_attempt', '-') FROM tank.agent_messages ORDER BY id`, nil), "- | 1 | 2")
}

func TestAnUnknownItemIsAnError(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	err := w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
		_, err := s.PostItem(ctx, tx, contracts.Address{NewSubject: true}, rows.Item{ItemID: "nope"}, contracts.NewItem, 1)
		return err
	})
	same(t, fault.KindOf(err), "KeyError")
	same(t, w.sessions(), "")
	for _, to := range []contracts.Address{{}, {EventID: "nope"}, {SessionID: "nope"}} {
		if _, err := w.post(s, contracts.Input{To: to, Key: "k", Payload: json.RawMessage(`{}`)}); !fault.IsRefusal(err) {
			t.Fatal(to, err)
		}
	}
}

func TestTwoProducersOpenOneSession(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	var producers sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		producers.Go(func() {
			errs[i] = w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
				_, err := s.Post(ctx, tx, fired("E", string(rune('a'+i))))
				return err
			})
		})
	}
	producers.Wait()
	must(t, errors.Join(errs...))
	same(t, w.list(`SELECT count(*)::text FROM tank.agent_sessions`, nil), 1)
	same(t, w.list(`SELECT count(*)::text FROM tank.agent_messages`, nil), 8)
}

func TestAnInputForASessionThatIsNotOpenGoesToItsEvent(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	first := w.mustPost(s, fired("E", "W1"))
	in := fired("E", "W2")
	in.To = contracts.Address{SessionID: first}
	same(t, w.mustPost(s, in), first)
	w.exec(`UPDATE tank.agent_sessions SET status = 'FAILED', closed_at = opened_at`)
	in.Key = "watch:W3"
	second := w.mustPost(s, in)
	if second == first {
		t.Fatal("a failed session got an input")
	}
	same(t, *w.session(second).EventID, "E")

	w.exec(`UPDATE tank.agent_sessions SET status = 'FAILED', closed_at = opened_at, event_id = NULL`)
	if _, err := w.post(s, in); fault.KindOf(err) != "ValueError" {
		t.Fatal(err)
	}
}

func TestAQuestionToAnOpenSession(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F")
	id := w.mustPost(s, fired("E", "W"))
	same(t, w.mustPost(s, question(id, 1)), id)
	w.mergeEvent("E", "F")
	w.mustPost(s, fired("F", "W"))
	same(t, w.mustPost(s, question(id, 2)), id)
	same(t, w.waiting(id), "telegram:1 | telegram:2 | watch:W")
}

func TestAQuestionToAClosedOrUnknownSessionIsRefused(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, fired("E", "W"))
	w.exec(`UPDATE tank.agent_sessions SET status = 'CLOSED', closed_at = opened_at`)
	w.mustPost(s, fired("E", "W2"))
	before := w.sessions()
	_, err := w.post(s, question(id, 1))
	refusedWith(t, err, "Продолжить нельзя: сессия агента по этому сообщению закрыта после 7 дней без сообщений.")
	_, err = w.post(s, question("SES-none", 1))
	refusedWith(t, err, GoneText)
	same(t, w.sessions(), before)
	same(t, w.list(`SELECT count(*)::text FROM tank.agent_messages WHERE dedup_key LIKE 'telegram:%'`, nil), 0)
}

func TestAQuestionToAFailedSession(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F")
	old := w.mustPost(s, fired("E", "W"))
	fail := func(id string) {
		w.exec(`DELETE FROM tank.agent_messages WHERE session_id = $1 AND seq IS NULL`, id)
		w.exec(`UPDATE tank.agent_sessions SET status = 'FAILED', status_reason = 'x', closed_at = opened_at WHERE session_id = $1`, id)
	}
	fail(old)
	same(t, w.mustPost(s, question(old, 1)), old)
	session := w.session(old)
	if session.Status != rows.SessionOpen || session.ClosedAt != nil || session.StatusReason != nil {
		t.Fatalf("%+v", session)
	}

	fail(old)
	newer := w.mustPost(s, fired("E", "W2"))
	same(t, w.mustPost(s, question(old, 2)), newer)
	same(t, w.session(old).Status, "FAILED")

	w.mergeEvent("E", "F")
	same(t, w.mustPost(s, question(old, 3)), newer)
	survivor := w.mustPost(s, fired("F", "W3"))
	same(t, w.mustPost(s, question(old, 4)), survivor)
	same(t, w.sessions(), old+" | "+newer+" | "+survivor)
}

func TestTheSessionFailsBetweenFindingItAndPosting(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, fired("E", "W"))
	w.exec(`DELETE FROM tank.agent_messages`)
	posted := make(chan contracts.Posted, 1)
	failed := make(chan error, 1)
	w.tx(func(ctx context.Context, tx store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE tank.agent_sessions SET status = 'FAILED', closed_at = opened_at`)
		go func() {
			result, err := w.post(s, question(id, 1))
			posted <- result
			failed <- err
		}()
		w.waitForLock()
		return err
	})
	result := <-posted
	must(t, <-failed)
	same(t, result.SessionID, id)
	same(t, w.session(id).Status, "OPEN")
}

func TestTheSessionGetsItsEventWhileAQuestionWaits(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.item("A")
	id := w.postItem(s, contracts.Address{NewSubject: true}, "A", contracts.NewItem).SessionID
	newer := ""
	posted := make(chan contracts.Posted, 1)
	failed := make(chan error, 1)
	w.tx(func(ctx context.Context, tx store.Tx) error {
		if err := s.BindEvent(ctx, tx, id, "E"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE tank.agent_sessions SET status = 'FAILED', closed_at = opened_at`); err != nil {
			return err
		}
		var err error
		if newer, err = s.EnsureOpen(ctx, tx, "E"); err != nil {
			return err
		}
		go func() {
			result, err := w.post(s, question(id, 1))
			posted <- result
			failed <- err
		}()
		w.waitForLock()
		return nil
	})
	result := <-posted
	must(t, <-failed)
	same(t, result.SessionID, newer)
	same(t, w.session(id).Status, "FAILED")
}

func TestTwoQuestionsReopenOneFailedSessionOnce(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, fired("E", "W"))
	w.exec(`DELETE FROM tank.agent_messages`)
	w.exec(`UPDATE tank.agent_sessions SET status = 'FAILED', closed_at = opened_at`)
	var readers sync.WaitGroup
	posted := make([]contracts.Posted, 6)
	errs := make([]error, len(posted))
	for i := range posted {
		readers.Go(func() {
			errs[i] = w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) (err error) {
				posted[i], err = s.Post(ctx, tx, question(id, int64(i+1)))
				return err
			})
		})
	}
	readers.Wait()
	must(t, errors.Join(errs...))
	for _, result := range posted {
		same(t, result.SessionID, id)
	}
	same(t, w.sessions(), id)
	same(t, w.list(`SELECT count(*)::text FROM tank.agent_messages`, nil), len(posted))
}

func TestBindEvent(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F")
	w.item("A", "B")
	first := w.postItem(s, contracts.Address{NewSubject: true}, "A", contracts.NewItem).SessionID
	second := w.postItem(s, contracts.Address{NewSubject: true}, "B", contracts.NewItem).SessionID
	bind := func(session, event string) string {
		return fault.KindOf(w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
			return s.BindEvent(ctx, tx, session, event)
		}))
	}
	same(t, bind(first, "E"), "")
	same(t, bind(first, "E"), "")
	same(t, bind(first, "F"), "ValueError")
	same(t, bind(second, "E"), "UniqueViolation")
	same(t, bind("nope", "E"), "KeyError")
	w.exec(`UPDATE tank.agent_sessions SET status = 'FAILED', closed_at = opened_at WHERE session_id = $1`, second)
	same(t, bind(second, "F"), "ValueError")
	same(t, *w.session(first).EventID, "E")
}
