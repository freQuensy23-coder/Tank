//go:build integration

package session

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const week = 7 * day

func (w *world) quietSession(s *Service, event string) string {
	w.t.Helper()
	w.event(event)
	var id string
	w.tx(func(ctx context.Context, tx store.Tx) (err error) {
		id, err = s.EnsureOpen(ctx, tx, event)
		return err
	})
	w.exec(`UPDATE tank.events SET lifecycle = 'CLOSED' WHERE event_id = $1`, event)
	return id
}

const telegramRow = `INSERT INTO tank.telegram_messages
(direction, kind, dedup_key, chat_id, message_id, session_id, content, status, created_at, sent_at) `

const cardRow = `INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at)
VALUES ('E', 1, 'FULL', 'LOW', '{}', '{}', '{}', '{}', false, 'b', now())`

func TestWhatKeepsASessionOpen(t *testing.T) {
	for name, c := range map[string]struct {
		setup  []string
		closed bool
		reason string
	}{
		"nothing":                {closed: true, reason: "RETENTION"},
		"an open event":          {setup: []string{`UPDATE tank.events SET lifecycle = 'OPEN'`}},
		"an invalidated event":   {setup: []string{`UPDATE tank.events SET lifecycle = 'INVALIDATED'`}, closed: true, reason: "RETENTION"},
		"no event":               {setup: []string{`UPDATE tank.agent_sessions SET event_id = NULL`}, closed: true, reason: "RETENTION"},
		"a recent input":         {setup: []string{`UPDATE tank.agent_sessions SET last_input_at = last_input_at + interval '1 second'`}},
		"a running turn":         {setup: []string{`UPDATE tank.agent_sessions SET turn_started_at = opened_at`}},
		"an input that was read": {setup: []string{`INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, content) SELECT session_id, 1, 'INPUT', 'k', '{}' FROM tank.agent_sessions`}, closed: true, reason: "RETENTION"},
		"a waiting input":        {setup: []string{`INSERT INTO tank.agent_messages (session_id, kind, dedup_key, content) SELECT session_id, 'INPUT', 'k', '{}' FROM tank.agent_sessions`}},
		"an item with the agent": {setup: []string{`INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status, session_id) SELECT 'A', 'S14', 'A', now(), 'WITH_AGENT', session_id FROM tank.agent_sessions`}},
		"a finished item":        {setup: []string{`INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status, session_id) SELECT 'A', 'S14', 'A', now(), 'DONE', session_id FROM tank.agent_sessions`}, closed: true, reason: "RETENTION"},
		"a question of a reader": {setup: []string{telegramRow + `SELECT 'IN', 'QUESTION', 'in:1:1', 1, 1, session_id, '{}', 'HANDLED', now(), NULL FROM tank.agent_sessions`}},
		"an answer alone":        {setup: []string{telegramRow + `SELECT 'OUT', 'ANSWER', 'answer:1:1', 1, 1, session_id, '{}', 'SENT', now(), now() FROM tank.agent_sessions`}, closed: true, reason: "RETENTION"},
		"a card without message": {setup: []string{cardRow}, closed: true, reason: "RETENTION"},
		"a sent card":            {setup: []string{cardRow, cardMessage + `'SENT', 1, now())`}},
		"a waiting card":         {setup: []string{cardRow, cardMessage + `'PENDING', NULL, NULL)`}},
		"a superseded card":      {setup: []string{cardRow, cardMessage + `'SUPERSEDED', NULL, NULL)`}, closed: true, reason: "RETENTION"},
		"an old open call":       {setup: []string{cardRow, openCall}, closed: true, reason: "RETENTION"},
		"an armed watch":         {setup: []string{armedWatch}},
		"a failed session":       {setup: []string{failedSession, `UPDATE tank.events SET lifecycle = 'OPEN'`, cardRow, armedWatch}, closed: true, reason: "overloaded"},
		"a failed session with a sent card": {setup: []string{failedSession, cardRow,
			cardMessage + `'SENT', 1, now())`}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			s := w.service()
			id := w.quietSession(s, "E")
			for _, sql := range c.setup {
				w.exec(sql)
			}
			now := testkit.Now().Add(week)
			must(t, s.closeStep(w.ctx(), now))
			session := w.session(id)
			if got := session.Status == rows.SessionClosed; got != c.closed {
				t.Fatalf("%+v", session)
			}
			if c.closed {
				same(t, *session.StatusReason, c.reason)
				same(t, session.ClosedAt.UTC(), now)
				same(t, w.removed, []string{id})
			} else {
				same(t, len(w.removed), 0)
			}
		})
	}
}

const (
	cardMessage = `INSERT INTO tank.telegram_messages
(direction, kind, dedup_key, chat_id, event_id, card_version, created_at, status, message_id, sent_at)
VALUES ('OUT', 'CARD', 'card:E:1', 1, 'E', 1, now(), `

	openCall = `INSERT INTO tank.calls (call_id, event_id, token_id, card_version, opened_at) VALUES ('C', 'E', 'T', 1, now())`

	armedWatch = `INSERT INTO tank.watches (watch_id, event_id, kind, origin, text, due_at, expires_at, status, created_at)
VALUES ('W', 'E', 'REVIEW', 'ANALYST', 'x', now(), now(), 'ARMED', now())`

	failedSession = `UPDATE tank.agent_sessions SET status = 'FAILED', status_reason = 'overloaded', closed_at = opened_at`
)

func TestClosingAndPostingAtOnce(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	id := w.quietSession(s, "E")
	now := testkit.Now().Add(week)
	w.clock.Set(now)
	w.tx(func(ctx context.Context, tx store.Tx) error {
		if _, err := s.Post(ctx, tx, fired("E", "W")); err != nil {
			return err
		}
		return s.closeStep(store.Detached(ctx), now)
	})
	same(t, w.session(id).Status, "OPEN")
	must(t, s.closeStep(w.ctx(), now))
	same(t, w.session(id).Status, "OPEN")

	w.exec(`DELETE FROM tank.agent_messages`)
	later := now.Add(week)
	posted := make(chan contracts.Posted, 1)
	failed := make(chan error, 1)
	w.tx(func(ctx context.Context, tx store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE tank.agent_sessions SET status = 'CLOSED', closed_at = $1`, later)
		go func() {
			result, err := w.post(s, fired("E", "W2"))
			posted <- result
			failed <- err
		}()
		w.waitForLock()
		return err
	})
	result := <-posted
	must(t, <-failed)
	if result.SessionID == id {
		t.Fatal("a closed session got an input")
	}
	same(t, w.session(id).Status, "CLOSED")
}

func TestManySessionsAreClosedInOneStep(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.exec(`INSERT INTO tank.agent_sessions (session_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
SELECT 'SES-' || n, 'OPEN', $1, $1, '{}', 'm', 'p' FROM generate_series(1, 250) n`, testkit.Now())
	must(t, s.closeStep(w.ctx(), testkit.Now().Add(week)))
	same(t, w.list(`SELECT count(*)::text FROM tank.agent_sessions WHERE status = 'CLOSED'`, nil), 250)
	same(t, len(w.removed), 250)
}

func TestFoldersOfClosedSessionsAreSweptOnceADay(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F", "G")
	open := w.mustPost(s, fired("E", "W"))
	failed := w.mustPost(s, fired("F", "W"))
	closed := w.mustPost(s, fired("G", "W"))
	w.exec(`UPDATE tank.agent_sessions SET status = 'FAILED', closed_at = opened_at WHERE session_id = $1`, failed)
	w.exec(`UPDATE tank.agent_sessions SET status = 'CLOSED', closed_at = opened_at WHERE session_id = $1`, closed)
	w.folders = []string{open, failed, closed, "SES-unknown"}
	steps := s.Steps()
	same(t, len(steps), 2)
	same(t, steps[0].Every, 5*time.Minute)
	now := testkit.Now()
	must(t, steps[0].Run(w.ctx(), now))
	same(t, strings.Join(w.removed, " | "), "swept "+closed+" | swept SES-unknown")
	must(t, steps[0].Run(w.ctx(), now.Add(23*time.Hour)))
	same(t, len(w.removed), 2)
	must(t, steps[0].Run(w.ctx(), now.Add(24*time.Hour)))
	same(t, len(w.removed), 4)
	must(t, steps[0].Run(w.ctx(), now.Add(-time.Hour)))
	same(t, len(w.removed), 6)
	must(t, steps[0].Run(w.ctx(), now.Add(22*time.Hour)))
	same(t, len(w.removed), 6)
	same(t, s.Folder(open), filepath.Join(w.env.Gen.Settings().DataDir, "agent-sessions", open))
}
