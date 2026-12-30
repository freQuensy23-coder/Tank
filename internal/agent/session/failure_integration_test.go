//go:build integration

package session

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestASessionThatFailedTwiceMovesItsInputsEachTime(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	s.loop.Slots = 1
	w.event("E")
	w.item("A", "B")
	first := w.mustPost(s, milestone("E", "W1"))
	w.postItem(s, "E", "A", contracts.ItemAdded)
	w.postItem(s, "E", "B", contracts.ItemAdded)
	w.mustPost(s, question(first, 1))
	w.mustPost(s, question(first, 2))
	w.onRun(failing("overloaded"))

	w.failTwice(s)
	session := w.session(first)
	if session.Status != rows.SessionFailed || *session.StatusReason != "overloaded" || session.ClosedAt == nil ||
		session.TurnStartedAt != nil || session.TurnAttempts != 0 || session.NextTurnAt != nil {
		t.Fatalf("%+v", session)
	}
	same(t, strings.Join(w.recorded(), " | "), "1 false "+FailedText)
	same(t, w.waiting(first), "")
	same(t, w.read(first), "telegram:1")
	second := strings.TrimPrefix(w.sessions(), first+" | ")
	same(t, w.read(second), "telegram:2")
	same(t, w.waiting(second), "milestone:W1 | item:A | item:B")
	same(t, w.itemState("A"), "WITH_AGENT - "+second)

	w.clock.Advance(pauseAfterFailure)
	w.settle(s)
	third := strings.TrimPrefix(w.sessions(), first+" | "+second+" | ")
	same(t, w.session(second).Status, "FAILED")
	same(t, strings.Join(w.recorded(), " | "), "1 false "+FailedText+" | 2 false "+FailedText)
	same(t, w.read(third), "milestone:W1")
	same(t, w.waiting(third), "item:A | item:B")
	same(t, w.itemState("A"), "WITH_AGENT - "+third)
	same(t, len(w.notices), 0)

	w.clock.Advance(pauseAfterFailure)
	w.onRun(failing("other"))
	w.settle(s)
	same(t, strings.Join(w.notices, ""), third+" MILESTONE other")
}

func TestAFailedSessionWithoutWaitingInputsOpensNoOther(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.item("A")
	id := w.postItem(s, "E", "A", contracts.ItemAdded).SessionID
	w.settle(s)
	same(t, w.read(id), "item:A")
	w.mustPost(s, question(id, 1))
	w.onRun(failing("x"))
	w.failTwice(s)
	same(t, w.sessions(), id)
	same(t, w.session(id).Status, "FAILED")
	same(t, w.itemState("A"), "DONE - "+id)
	same(t, len(w.notices), 0)
}

func TestTheItemOfAFailedTurn(t *testing.T) {
	for state, want := range map[string]string{"WITH_AGENT": "FAILED SESSION_FAILED ", "DONE": "DONE - "} {
		w := newWorld(t)
		s := w.service()
		w.event("E")
		w.item("A")
		id := w.postItem(s, "E", "A", contracts.ItemAdded).SessionID
		w.exec(`UPDATE tank.items SET status = $1`, state)
		w.onRun(failing("x"))
		w.failTwice(s)
		same(t, w.itemState("A"), want+id)
		same(t, strings.Join(w.notices, ""), id+" ITEM_ADDED x")
	}
}

func TestTheNextArticleAfterAFailedSessionGetsANewOne(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.item("A", "B")
	old := w.postItem(s, "E", "A", contracts.NewItem).SessionID
	w.onRun(failing("x"))
	w.failTwice(s)
	w.onRun(w.deciding(""))
	next := w.postItem(s, "E", "B", contracts.ItemAdded).SessionID
	w.settle(s)
	if next == old {
		t.Fatal("a failed session got an article")
	}
	same(t, w.itemState("A"), "FAILED SESSION_FAILED "+old)
	same(t, w.itemState("B"), "DONE - "+next)
}

func TestAContinuationMovesWithItsArticle(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.item("A")
	old := w.postItem(s, "E", "A", contracts.ItemAdded).SessionID
	w.onRun(func(ctx context.Context, turn contracts.Turn) (string, error) {
		if turn.Kind == contracts.UserQuestion {
			return failing("x")(ctx, turn)
		}
		return "no decision", nil
	})
	must(t, s.turn(w.ctx(), &job{sessionID: old}))
	same(t, w.waiting(old), "continue")
	w.mustPost(s, question(old, 1))
	w.failTwice(s)
	next := strings.TrimPrefix(w.sessions(), old+" | ")
	same(t, w.session(old).Status, "FAILED")
	same(t, w.read(old), "item:A | telegram:1")
	same(t, w.read(next), "continue")
	last := w.ran()[len(w.ran())-1]
	same(t, last.ItemID+" "+last.NewsKey+" "+string(last.Kind), "A item:A ITEM_ADDED")
	same(t, w.itemState("A"), "FAILED AGENT_INCOMPLETE "+next)
	same(t, strings.Join(w.notices, ""), next+" CONTINUE AGENT_INCOMPLETE")
}

func TestTheInputsOfAFailedSessionOfAMergedEventGoToTheSurvivor(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F")
	old := w.mustPost(s, milestone("E", "W"))
	w.settle(s)
	target := w.mustPost(s, milestone("F", "W"))
	w.settle(s)
	w.mergeEvent("E", "F")
	w.mustPost(s, question(old, 1))
	w.mustPost(s, question(old, 2))
	w.onRun(func(ctx context.Context, turn contracts.Turn) (string, error) {
		if turn.Session.SessionID == old {
			return failing("x")(ctx, turn)
		}
		return "fine", nil
	})
	w.failTwice(s)
	same(t, w.sessions(), old+" | "+target)
	same(t, w.read(target), "milestone:W | telegram:2")
	same(t, strings.Join(w.recorded(), " | "), "1 false "+FailedText+" | 2 true fine")
}

func TestAPostDuringTheFinalFailureReachesTheNewSession(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	old := w.mustPost(s, milestone("E", "W"))
	w.onRun(failing("x"))
	w.settle(s)
	posted := make(chan contracts.Posted, 1)
	failed := make(chan error, 1)
	w.tx(func(ctx context.Context, tx store.Tx) error {
		if err := s.failOnce(ctx, tx, &job{sessionID: old, attempts: 1}, "x", false); err != nil {
			return err
		}
		go func() {
			result, err := w.post(s, milestone("E", "W2"))
			posted <- result
			failed <- err
		}()
		w.waitForLock()
		return nil
	})
	result := <-posted
	must(t, <-failed)
	if result.SessionID == old {
		t.Fatal("the input is in the failed session")
	}
	same(t, w.waiting(result.SessionID), "milestone:W2")
}

func TestAFailureIsRecordedOnce(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, milestone("E", "W"))
	w.onRun(failing("x"))
	w.settle(s)
	first := &job{sessionID: id}
	must(t, source{s}.Fail(w.ctx(), first, "x", false, 0))
	same(t, w.session(id).TurnAttempts, 1)
	same(t, w.session(id).Status, "OPEN")
	last := &job{sessionID: id, attempts: 1}
	must(t, source{s}.Fail(w.ctx(), last, "x", false, 0))
	must(t, source{s}.Fail(w.ctx(), last, "y", false, 0))
	must(t, source{s}.Fail(w.ctx(), &job{sessionID: "none"}, "y", false, 0))
	must(t, source{s}.Later(w.ctx(), last, testkit.Now()))
	same(t, *w.session(id).StatusReason, "x")
	same(t, len(w.notices), 1)
}

func TestAReplayAnswersNoReaderAndClosesAtOnce(t *testing.T) {
	w := newWorld(t)
	s := w.serviceWith(func(settings *config.Settings) { settings.Replay = true })
	w.event("E")
	w.item("A")
	id := w.postItem(s, "E", "A", contracts.NewItem).SessionID
	w.settle(s)
	same(t, w.read(id), "item:A")
	_, err := w.post(s, question(id, 1))
	refusedWith(t, err, GoneText)
	w.exec(`UPDATE tank.events SET lifecycle = 'CLOSED'`)
	must(t, s.closeStep(w.ctx(), testkit.Now()))
	session := w.session(id)
	same(t, session.Status+" "+rows.SessionStatus(*session.StatusReason), "CLOSED REPLAY")
}

func TestAMovedQuestionNamesItsNewSession(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	s.loop.Slots = 1
	w.event("E")
	old := w.mustPost(s, milestone("E", "W"))
	ask := func(message int64) int64 {
		var id int64
		w.tx(func(ctx context.Context, tx store.Tx) (err error) {
			id, _, err = store.One[int64](ctx, tx, `INSERT INTO tank.telegram_messages
(direction, kind, dedup_key, chat_id, message_id, session_id, content, status, created_at)
VALUES ('IN', 'QUESTION', 'in:1:' || @message::bigint, 1, @message::bigint, @session, '{}', 'HANDLED', now()) RETURNING id`,
				pgx.NamedArgs{"message": message, "session": old})
			return err
		})
		w.mustPost(s, question(old, id))
		return id
	}
	ask(1)
	ask(2)
	w.onRun(failing("x"))
	w.failTwice(s)
	next := strings.TrimPrefix(w.sessions(), old+" | ")
	same(t, w.list(`SELECT session_id FROM tank.telegram_messages ORDER BY id`, nil), old+" | "+next)

	w.exec(`UPDATE tank.agent_sessions SET turn_attempts = 0, turn_started_at = NULL, next_turn_at = NULL WHERE session_id = $1`, next)
	w.onRun(w.deciding("fine"))
	w.settle(s)
	w.exec(`UPDATE tank.events SET lifecycle = 'CLOSED'`)
	must(t, s.closeStep(w.ctx(), testkit.Now().Add(2*week)))
	same(t, w.session(next).Status, "OPEN")
}
