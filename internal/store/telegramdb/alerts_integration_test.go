//go:build integration

package telegramdb_test

import (
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func addStory(t *testing.T, s *store.Store, event, session string) {
	t.Helper()
	exec(t, s, `INSERT INTO tank.events (event_id, statement, lifecycle, known_at, last_news_at) VALUES ($1, 'x', 'OPEN', now(), now())`, event)
	exec(t, s, `INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
VALUES ($1, $2, 'OPEN', now(), now(), '{}', 'm', 'p')`, session, event)
}

func merge(t *testing.T, s *store.Store, gone, kept string) {
	t.Helper()
	exec(t, s, "UPDATE tank.events SET lifecycle = 'MERGED', merged_into = $2 WHERE event_id = $1", gone, kept)
}

func replyTo(row *rows.TelegramMessage) int64 {
	if row == nil || row.ReplyTo == nil {
		return 0
	}
	return *row.ReplyTo
}

func TestAlertsOfOneStoryGoInOrder(t *testing.T) {
	s := prepared(t)
	first := addAlert(t, s, "E1", "S1", "DEC-1", time.Minute)
	addAlert(t, s, "E1", "S1", "DEC-2", 0)
	equal(t, dueKey(t, s, telegramdb.LaneAlerts, now), "")
	other := addAlert(t, s, "E2", "S2", "DEC-3", 0)
	equal(t, dueKey(t, s, telegramdb.LaneAlerts, now), "alert:DEC-3")
	equal(t, dueKey(t, s, telegramdb.LaneOps, now.Add(time.Hour)), "")
	equal(t, dueKey(t, s, telegramdb.LaneRest, now.Add(time.Hour)), "")
	sent(t, s, other, 13, 1, now)
	equal(t, dueKey(t, s, telegramdb.LaneAlerts, now), "")
	later := now.Add(time.Minute)
	equal(t, dueKey(t, s, telegramdb.LaneAlerts, later), "alert:DEC-1")
	equal(t, failed(t, s, first, 1, "HTTP 400", true, 0), rows.TelegramFailed)
	equal(t, dueKey(t, s, telegramdb.LaneAlerts, later), "alert:DEC-2")
}

func TestAnAlertWaitsForThatOfAMergedStory(t *testing.T) {
	s := prepared(t)
	addAlert(t, s, "E2", "S2", "DEC-1", time.Minute)
	merge(t, s, "E2", "E1")
	addAlert(t, s, "E1", "S1", "DEC-2", 0)
	equal(t, dueKey(t, s, telegramdb.LaneAlerts, now), "")
	equal(t, dueKey(t, s, telegramdb.LaneAlerts, now.Add(time.Minute)), "alert:DEC-1")
}

func TestALaterAlertRepliesToTheFirstDeliveredOneOfTheStory(t *testing.T) {
	s, ctx := prepared(t), testkit.Context(t)
	addStory(t, s, "E3", "S3")
	deliver := func(decision string, message int64, at time.Time) {
		t.Helper()
		row, err := telegramdb.ByKey(ctx, s, rows.TelegramKeyAlert(decision))
		must(t, err)
		sent(t, s, row.ID, message, 1, at)
	}
	addAlert(t, s, "E1", "S1", "DEC-1", 0)
	equal(t, replyTo(due(t, s, telegramdb.LaneAlerts, now)), 0)
	deliver("DEC-1", 11, now.Add(time.Minute))
	addAlert(t, s, "E1", "S1", "DEC-2", 0)
	equal(t, replyTo(due(t, s, telegramdb.LaneAlerts, now)), 11)
	deliver("DEC-2", 12, now.Add(2*time.Minute))
	addAlert(t, s, "E3", "S3", "DEC-3", 0)
	equal(t, replyTo(due(t, s, telegramdb.LaneAlerts, now)), 0)
	deliver("DEC-3", 13, now)
	merge(t, s, "E3", "E2")
	merge(t, s, "E2", "E1")
	addAlert(t, s, "E1", "S1", "DEC-4", 0)
	equal(t, replyTo(due(t, s, telegramdb.LaneAlerts, now)), 13)
}

func TestAnAlertIsReadBackWithItsDecision(t *testing.T) {
	s := prepared(t)
	id := addAlert(t, s, "E1", "S1", "DEC-1", 0)
	row := get(t, s, id)
	equal(t, *row.DecisionID, "DEC-1")
	equal(t, *row.EventID, "E1")
	equal(t, *row.SessionID, "S1")
	equal(t, row.Content == nil, true)
}
