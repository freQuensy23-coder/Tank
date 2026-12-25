//go:build integration

package session

import (
	"context"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func (w *world) firstCard(event string, sent time.Time) {
	w.t.Helper()
	w.exec(`INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at)
VALUES ($1, 1, 'FIRST', 'MAJOR', '{}', '{}', '{}', '{}', true, 'b', $2)`, event, sent)
	w.exec(`INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, event_id, card_version, status, sent_at, created_at)
SELECT 'OUT', 'CARD', 'card:' || $1::text || ':1', -100, count(*) + 1, $1::text, 1, 'SENT', $2, $2 FROM tank.telegram_messages`, event, sent)
}

func (w *world) reviveNow(s *Service) string {
	w.t.Helper()
	must(w.t, s.reviveStep(w.ctx(), w.clock.Now()))
	return w.list(`SELECT `+keyBySeq+` || ' ' || (content->'payload')::text FROM tank.agent_messages
WHERE seq IS NULL AND dedup_key LIKE 'research:%' ORDER BY id`, nil)
}

func TestALostResearchIsAskedForAgain(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "OLD", "CLOSED", "TOLD", "NOCARD")
	w.exec(`UPDATE tank.events SET lifecycle = 'CLOSED' WHERE event_id = 'CLOSED'`)
	now := testkit.Now()
	w.firstCard("E", now.Add(-time.Hour))
	w.firstCard("OLD", now.Add(-25*time.Hour))
	w.firstCard("CLOSED", now.Add(-time.Hour))
	w.firstCard("TOLD", now.Add(-time.Hour))
	w.telegramReport("TOLD")
	const asked = `research:E {"kind":"RESEARCH","event_id":"E","card_kind":"FIRST","card_sent_at":"2026-12-23T23:00:00Z"}`
	same(t, w.reviveNow(s), asked)
	same(t, w.reviveNow(s), asked)

	id := w.list(`SELECT session_id FROM tank.agent_sessions WHERE event_id = 'E'`, nil)
	w.onRun(holdResearch)
	stop := w.start(s)
	w.heldTurn(s, id, "research:E")
	same(t, w.reviveNow(s), "")
	w.clock.Advance(10 * time.Minute)
	w.mustPost(s, fired("E", "1"))
	w.heldTurn(s, id, "research:E:1")
	stop()
	w.exec(`UPDATE tank.agent_sessions SET turn_started_at = NULL, turn_attempts = 0, next_turn_at = NULL WHERE session_id = $1`, id)
	same(t, w.reviveNow(s), `research:E:3 {"kind":"RESEARCH","event_id":"E","card_kind":"FIRST","card_sent_at":"2026-12-23T23:00:00Z",`+
		`"resumed":true,"turn_minutes":30,"spent_minutes":10,"interruptions":1}`)

	w.onRun(func(context.Context, contracts.Turn) (string, error) { return "", nil })
	w.settle(s)
	same(t, w.read(id), "research:E | watch:1 | research:E:1 | research:E:3 | research:E:4")
	same(t, w.reviveNow(s), "")
}

func TestTheSessionStepsAskForALostResearch(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.firstCard("E", testkit.Now())
	for _, step := range s.Steps() {
		must(t, step.Run(w.ctx(), testkit.Now()))
	}
	same(t, w.list(`SELECT dedup_key FROM tank.agent_messages`, nil), "research:E")
}

func TestAResearchThatFailedTwiceKeepsItsPromise(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.firstCard("E", testkit.Now())
	id := w.mustPost(s, research("E"))
	w.onRun(failing("overloaded"))
	w.failTwice(s)
	session := w.session(id)
	same(t, []any{session.Status, session.TurnStartedAt == nil, session.TurnAttempts, *session.NextTurnAt, w.notices},
		[]any{"OPEN", true, 0, w.clock.Now().Add(pauseAfterResearch), []string{}})
	same(t, w.list(researchTurns, nil), "research:E - 0 | research:E:1 5 0 final undisturbed")

	w.settle(s)
	same(t, len(w.ran()), 2)
	w.onRun(func(context.Context, contracts.Turn) (string, error) { return "", nil })
	w.clock.Advance(pauseAfterResearch)
	w.settle(s)
	same(t, w.read(id), "research:E | research:E:1")
}

func TestAnUrgentInputDoesNotWaitForThePauseOfAFailedResearch(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, research("E"))
	w.onRun(failing("overloaded"))
	w.failTwice(s)
	w.onRun(func(context.Context, contracts.Turn) (string, error) { return "", nil })
	w.mustPost(s, question(id, 7))
	w.settle(s)
	same(t, w.read(id), "research:E | telegram:7 | research:E:1")
}

func TestAFailedFinalResearchTurnIsReportedToOps(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.firstCard("E", testkit.Now())
	id := w.mustPost(s, research("E"))
	w.onRun(failing("overloaded"))
	w.failTwice(s)
	w.clock.Advance(pauseAfterResearch)
	w.failTwice(s)
	same(t, w.session(id).Status, "FAILED")
	same(t, w.notices, "["+id+" RESEARCH overloaded]")
	same(t, w.reviveNow(s), "")
}

func TestAFailedResearchThatOwesNoReportFailsTheSession(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, research("E"))
	w.telegramReport("E")
	w.onRun(failing("overloaded"))
	w.failTwice(s)
	same(t, w.session(id).Status, "FAILED")
	same(t, w.waiting(id), "")
}

func TestAResearchHandedToANewSessionStillGetsItsFinalTurn(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.firstCard("E", testkit.Now())
	id := w.mustPost(s, research("E"))
	overloaded := &contracts.TurnFailure{Type: "overloaded", Reason: "x"}
	w.onRun(func(ctx context.Context, turn contracts.Turn) (string, error) {
		if turn.Kind == contracts.Research {
			return holdResearch(ctx, turn)
		}
		return "", overloaded
	})
	stop := w.start(s)
	w.heldTurn(s, id, "research:E")
	w.mustPost(s, fired("E", "1"))
	testkit.Eventually(t, patience, func() bool { return w.session(id).TurnAttempts == 1 })
	stop()
	w.onRun(func(_ context.Context, turn contracts.Turn) (string, error) {
		if turn.Kind == contracts.Research {
			return "", nil
		}
		return "", overloaded
	})
	w.clock.Advance(pauseAfterFailure)
	w.settle(s)
	same(t, w.session(id).Status, "FAILED")
	same(t, w.list(`SELECT m.seq || ' ' || coalesce(m.content->'payload'->>'final', '-') FROM tank.agent_messages m
JOIN tank.agent_sessions s USING (session_id) WHERE s.status = 'OPEN' AND m.kind = 'INPUT' ORDER BY m.seq`, nil), "1 - | 2 true")
}
