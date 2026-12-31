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

const alertRow = `INSERT INTO tank.decisions
(decision_id, event_id, session_id, news_key, send, text, reason, model, prompt_version, build, created_at)
SELECT 'D', 'E', session_id, 'item:A', true, 'text', 'x', 'm', 'p', 'b', now() FROM tank.agent_sessions`

func TestWhatKeepsASessionOpen(t *testing.T) {
	for name, c := range map[string]struct {
		setup  []string
		closed bool
		reason string
	}{
		"nothing":       {closed: true, reason: "RETENTION"},
		"an open event": {setup: []string{`UPDATE tank.events SET lifecycle = 'OPEN'`}},
		"a merged event": {setup: []string{
			`INSERT INTO tank.events (event_id, statement, lifecycle, known_at, last_news_at) VALUES ('F', 'x', 'OPEN', now(), now())`,
			`UPDATE tank.events SET lifecycle = 'MERGED', merged_into = 'F' WHERE event_id = 'E'`}, closed: true, reason: "RETENTION"},
		"a recent input":           {setup: []string{`UPDATE tank.agent_sessions SET last_input_at = last_input_at + interval '1 second'`}},
		"a running turn":           {setup: []string{`UPDATE tank.agent_sessions SET turn_started_at = opened_at`}},
		"an input that was read":   {setup: []string{`INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, content) SELECT session_id, 1, 'INPUT', 'k', '{}' FROM tank.agent_sessions`}, closed: true, reason: "RETENTION"},
		"a waiting input":          {setup: []string{`INSERT INTO tank.agent_messages (session_id, kind, dedup_key, content) SELECT session_id, 'INPUT', 'k', '{}' FROM tank.agent_sessions`}},
		"an item with the agent":   {setup: []string{`INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status, session_id) SELECT 'A', 'S14', 'A', now(), 'WITH_AGENT', session_id FROM tank.agent_sessions`}},
		"a finished item":          {setup: []string{`INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status, session_id) SELECT 'A', 'S14', 'A', now(), 'DONE', session_id FROM tank.agent_sessions`}, closed: true, reason: "RETENTION"},
		"a question of a reader":   {setup: []string{telegramRow + `SELECT 'IN', 'QUESTION', 'in:1:1', 1, 1, session_id, '{}', 'HANDLED', now(), NULL FROM tank.agent_sessions`}},
		"an answer alone":          {setup: []string{telegramRow + `SELECT 'OUT', 'ANSWER', 'answer:1:1', 1, 1, session_id, '{}', 'SENT', now(), now() FROM tank.agent_sessions`}, closed: true, reason: "RETENTION"},
		"an alert without message": {setup: []string{alertRow}, closed: true, reason: "RETENTION"},
		"a sent alert":             {setup: []string{alertRow, alertMessage + `'SENT', 1, now())`}},
		"a waiting alert":          {setup: []string{alertRow, alertMessage + `'PENDING', NULL, NULL)`}},
		"an alert never delivered": {setup: []string{alertRow, alertMessage + `'FAILED', NULL, NULL)`}, closed: true, reason: "RETENTION"},
		"an armed date":            {setup: []string{armedDate}},
		"a failed session":         {setup: []string{failedSession, `UPDATE tank.events SET lifecycle = 'OPEN'`, alertRow, armedDate}, closed: true, reason: "overloaded"},
		"a failed session with a sent alert": {setup: []string{failedSession, alertRow,
			alertMessage + `'SENT', 1, now())`}},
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
	alertMessage = `INSERT INTO tank.telegram_messages
(direction, kind, dedup_key, chat_id, event_id, decision_id, created_at, status, message_id, sent_at)
VALUES ('OUT', 'ALERT', 'alert:D', 1, 'E', 'D', now(), `

	armedDate = `INSERT INTO tank.milestones (milestone_id, event_id, text, due_at, status, created_at)
VALUES ('W', 'E', 'x', now(), 'ARMED', now())`

	failedSession = `UPDATE tank.agent_sessions SET status = 'FAILED', status_reason = 'overloaded', closed_at = opened_at`
)

func TestClosingAndPostingAtOnce(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	id := w.quietSession(s, "E")
	now := testkit.Now().Add(week)
	w.clock.Set(now)
	w.tx(func(ctx context.Context, tx store.Tx) error {
		if _, err := s.Post(ctx, tx, milestone("E", "W")); err != nil {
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
			result, err := w.post(s, milestone("E", "W2"))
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
	w.exec(`INSERT INTO tank.events (event_id, statement, lifecycle, known_at, last_news_at)
SELECT 'EVT-' || n, 'x', 'CLOSED', $1, $1 FROM generate_series(1, 250) n`, testkit.Now())
	w.exec(`INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
SELECT 'SES-' || n, 'EVT-' || n, 'OPEN', $1, $1, '{}', 'm', 'p' FROM generate_series(1, 250) n`, testkit.Now())
	must(t, s.closeStep(w.ctx(), testkit.Now().Add(week)))
	same(t, w.list(`SELECT count(*)::text FROM tank.agent_sessions WHERE status = 'CLOSED'`, nil), 250)
	same(t, len(w.removed), 250)
}

func TestFoldersOfClosedSessionsAreSweptOnceADay(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F", "G")
	open := w.mustPost(s, milestone("E", "W"))
	failed := w.mustPost(s, milestone("F", "W"))
	closed := w.mustPost(s, milestone("G", "W"))
	w.exec(`UPDATE tank.agent_sessions SET status = 'FAILED', closed_at = opened_at WHERE session_id = $1`, failed)
	w.exec(`UPDATE tank.agent_sessions SET status = 'CLOSED', closed_at = opened_at WHERE session_id = $1`, closed)
	w.folders = []string{open, failed, closed, "SES-unknown"}
	steps := s.Steps()
	same(t, len(steps), 1)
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
