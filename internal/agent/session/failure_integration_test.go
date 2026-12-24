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
	first := w.mustPost(s, fired("E", "W1"))
	w.postItem(s, contracts.Address{EventID: "E"}, "A", contracts.ItemAdded)
	w.postItem(s, contracts.Address{EventID: "E"}, "B", contracts.ItemAdded)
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
	same(t, w.waiting(second), "watch:W1 | item:A | item:B")
	same(t, w.itemState("A"), "WITH_AGENT - "+second)

	w.clock.Advance(pauseAfterFailure)
	w.settle(s)
	third := strings.TrimPrefix(w.sessions(), first+" | "+second+" | ")
	same(t, w.session(second).Status, "FAILED")
	same(t, strings.Join(w.recorded(), " | "), "1 false "+FailedText+" | 2 false "+FailedText)
	same(t, w.read(third), "watch:W1")
	same(t, w.waiting(third), "item:A | item:B")
	same(t, w.itemState("A"), "WITH_AGENT - "+third)
	same(t, len(w.notices), 0)

	w.clock.Advance(pauseAfterFailure)
	w.onRun(failing("other"))
	w.settle(s)
	same(t, strings.Join(w.notices, ""), third+" CONDITION_FIRED other")
}

func TestAFailedSessionWithoutWaitingInputsOpensNoOther(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.item("A")
	id := w.postItem(s, contracts.Address{EventID: "E"}, "A", contracts.ItemAdded).SessionID
	w.settle(s)
	same(t, w.read(id), "item:A | reminder:1 | reminder:2 | reminder:3 | reminder:4 | reminder:5 | reminder:6 | reminder:7 | "+
		"reminder:8 | reminder:9 | reminder:10 | reminder:11 | reminder:12 | reminder:13 | reminder:14 | reminder:15 | "+
		"reminder:16 | reminder:17 | reminder:18 | reminder:19 | reminder:20")
	w.mustPost(s, question(id, 1))
	w.onRun(failing("x"))
	w.failTwice(s)
	same(t, w.sessions(), id)
	same(t, w.session(id).Status, "FAILED")
	same(t, w.itemState("A"), "FAILED AGENT_INCOMPLETE "+id)
}

func TestTheItemOfAFailedTurn(t *testing.T) {
	for state, want := range map[string]string{"WITH_AGENT": "FAILED", "DONE": "DONE"} {
		w := newWorld(t)
		s := w.service()
		w.event("E")
		w.item("A")
		id := w.postItem(s, contracts.Address{EventID: "E"}, "A", contracts.ItemAdded).SessionID
		w.exec(`UPDATE tank.items SET status = $1`, state)
		w.onRun(failing("x"))
		w.failTwice(s)
		same(t, w.itemState("A"), want+" SESSION_FAILED "+id)
	}
}

func TestAWaitingReminderIsNotMoved(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.item("A")
	id := w.postItem(s, contracts.Address{EventID: "E"}, "A", contracts.ItemAdded).SessionID
	turns := 0
	w.onRun(func(ctx context.Context, turn contracts.Turn) (string, error) {
		if turns++; turns == 1 {
			w.exec(`UPDATE tank.items SET status = 'WITH_AGENT'`)
			return "", nil
		}
		w.exec(`INSERT INTO tank.agent_messages (session_id, kind, dedup_key, content, created_at)
SELECT $1, 'INPUT', 'reminder:9', content, created_at FROM tank.agent_messages WHERE dedup_key = 'reminder:1'
ON CONFLICT DO NOTHING`, id)
		return failing("x")(ctx, turn)
	})
	w.failTwice(s)
	same(t, w.sessions(), id)
	same(t, w.waiting(id), "")
	same(t, w.itemState("A"), "FAILED SESSION_FAILED "+id)
}

func TestAFailedSessionWithoutAnEventGivesItsItemsBack(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.item("A", "B")
	id := w.postItem(s, contracts.Address{NewSubject: true}, "A", contracts.NewItem).SessionID
	w.postItem(s, contracts.Address{SessionID: id}, "B", contracts.ItemAdded)
	w.onRun(func(ctx context.Context, turn contracts.Turn) (string, error) {
		if w.waiting(id) == "item:B" {
			w.mustPost(s, question(id, 5))
		}
		return failing("x")(ctx, turn)
	})
	w.failTwice(s)
	same(t, w.sessions(), id)
	same(t, w.itemState("A"), "FAILED SESSION_FAILED "+id)
	same(t, w.itemState("B"), "NEW - -")
	same(t, strings.Join(w.recorded(), " | "), "5 false "+FailedText)
	same(t, w.waiting(id), "")
	same(t, w.read(id), "item:A")
}

func TestTheInputsOfAFailedSessionOfAMergedEventGoToTheSurvivor(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F")
	old := w.mustPost(s, fired("E", "W"))
	w.settle(s)
	target := w.mustPost(s, fired("F", "W"))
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
	same(t, w.read(target), "watch:W | telegram:2")
	same(t, strings.Join(w.recorded(), " | "), "1 false "+FailedText+" | 2 true fine")
}

func TestAPostDuringTheFinalFailureReachesTheNewSession(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	old := w.mustPost(s, fired("E", "W"))
	w.onRun(failing("x"))
	w.settle(s)
	posted := make(chan contracts.Posted, 1)
	failed := make(chan error, 1)
	w.tx(func(ctx context.Context, tx store.Tx) error {
		if err := s.failOnce(ctx, tx, &job{sessionID: old, attempts: 1}, "x", false); err != nil {
			return err
		}
		go func() {
			result, err := w.post(s, fired("E", "W2"))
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
	same(t, w.waiting(result.SessionID), "watch:W2")
}

func TestAFailureIsRecordedOnce(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, fired("E", "W"))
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

func TestTheAssessmentReminder(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	s.reminders = 2
	w.event("E")
	w.exec(`UPDATE tank.events SET class = NULL`)
	w.item("A")
	id := w.postItem(s, contracts.Address{EventID: "E"}, "A", contracts.ItemAdded).SessionID
	w.onRun(func(context.Context, contracts.Turn) (string, error) { w.finishItem("A"); return "", nil })
	w.settle(s)
	same(t, w.read(id), "item:A | reminder:1 | reminder:2")
	same(t, w.session(id).RemindersSent, 2)
	same(t, w.itemState("A"), "DONE ASSESSMENT_INCOMPLETE "+id)
	last := w.ran()[2]
	if last.Kind != contracts.ItemAdded || last.ItemID != "A" {
		t.Fatalf("%+v", last)
	}
	same(t, w.list(`SELECT content->>'payload' FROM tank.agent_messages WHERE dedup_key = 'reminder:2'`, nil),
		`{"kind":"COMPLETION_REMINDER","session_id":"`+id+`","item_id":"A","event_id":"E","reminded_kind":"ITEM_ADDED",`+
			`"missing":"ASSESSMENT","attempt":2,"reminder":2,"reminder_limit":2,"turn_seq":2}`)
}

func TestAReplaySendsNoReminderAndAnswersNoReader(t *testing.T) {
	w := newWorld(t)
	s := w.serviceWith(func(settings *config.Settings) { settings.Replay = true })
	w.item("A")
	id := w.postItem(s, contracts.Address{NewSubject: true}, "A", contracts.NewItem).SessionID
	w.settle(s)
	same(t, w.read(id), "item:A")
	same(t, w.itemState("A"), "FAILED AGENT_INCOMPLETE "+id)
	_, err := w.post(s, question(id, 1))
	refusedWith(t, err, GoneText)
	must(t, s.closeStep(w.ctx(), testkit.Now()))
	session := w.session(id)
	same(t, session.Status+" "+rows.SessionStatus(*session.StatusReason), "CLOSED REPLAY")
}

func TestAMovedQuestionNamesItsNewSession(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	s.loop.Slots = 1
	w.event("E")
	old := w.mustPost(s, fired("E", "W"))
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
	w.onRun(func(context.Context, contracts.Turn) (string, error) { return "fine", nil })
	w.settle(s)
	w.exec(`UPDATE tank.events SET lifecycle = 'CLOSED'`)
	must(t, s.closeStep(w.ctx(), testkit.Now().Add(2*week)))
	same(t, w.session(next).Status, "OPEN")
}
