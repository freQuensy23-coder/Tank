//go:build integration

package eventsdb_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func addAlert(t *testing.T, s *store.Store, d rows.Decision, status rows.TelegramStatus, sent *time.Time) {
	t.Helper()
	exec(t, s, `INSERT INTO tank.telegram_messages
	(direction, kind, dedup_key, chat_id, message_id, event_id, decision_id, session_id, status, created_at, sent_at)
VALUES ('OUT', 'ALERT', $1, -100, CASE WHEN $5 = 'SENT' THEN (SELECT 500 + count(*) FROM tank.telegram_messages) END, $2, $3, $4, $5,
	$6::timestamptz, $7::timestamptz)`,
		rows.TelegramKeyAlert(d.DecisionID), d.EventID, d.DecisionID, d.SessionID, string(status), d.CreatedAt, sent)
}

func decisionIDs(t *testing.T, s *store.Store, eventID string) string {
	t.Helper()
	found, err := eventsdb.Decisions(testkit.Context(t), s, eventID)
	must(t, err)
	ids := make([]string, len(found))
	for i, d := range found {
		ids[i] = d.DecisionID
	}
	return strings.Join(ids, " ")
}

func TestADecisionIsFoundByItsNews(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1", "EVT-2")
	addSession(t, s, "SES-1", "EVT-1")
	addSession(t, s, "SES-2", "EVT-2")
	addItem(t, s, "ITM-1", "EVT-1", at)
	addMilestones(t, s, milestone("MST-1", "EVT-1", "VOTE_END", at))
	article, date := decision("DEC-1", "EVT-1", "SES-1", true, at), decision("DEC-2", "EVT-1", "SES-1", false, at)
	article.NewsKey, article.ItemID = "item:ITM-1", ptr("ITM-1")
	date.NewsKey, date.MilestoneID = "milestone:MST-1", ptr("MST-1")
	addDecisions(t, s, article, date)
	for key, want := range map[string]rows.Decision{"item:ITM-1": article, "milestone:MST-1": date} {
		stored, err := eventsdb.DecisionOn(ctx, s, "SES-1", key)
		must(t, err)
		same(t, key, stored, want)
	}
	for _, c := range [][2]string{{"SES-1", "item:ITM-1:1"}, {"SES-2", "item:ITM-1"}} {
		if none, err := eventsdb.DecisionOn(ctx, s, c[0], c[1]); none != nil || err != nil {
			t.Fatalf("%v: %v %v", c, none, err)
		}
	}
}

func TestAStorySaysWhatWasDelivered(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1")
	addSession(t, s, "SES-1", "EVT-1")
	sent, pending, silent := decision("DEC-3", "EVT-1", "SES-1", true, at), decision("DEC-2", "EVT-1", "SES-1", true, at.Add(time.Hour)),
		decision("DEC-1", "EVT-1", "SES-1", false, at.Add(2*time.Hour))
	addDecisions(t, s, silent, pending, sent)
	addAlert(t, s, sent, rows.TelegramSent, ptr(at.Add(time.Minute)))
	addAlert(t, s, pending, rows.TelegramPending, nil)
	found, err := eventsdb.Decisions(ctx, s, "EVT-1")
	must(t, err)
	same(t, "decisions in time", found, []eventsdb.StoryDecision{
		{Decision: sent, Delivery: ptr(rows.TelegramSent), DeliveredAt: ptr(at.Add(time.Minute))},
		{Decision: pending, Delivery: ptr(rows.TelegramPending)},
		{Decision: silent},
	})
}

func TestTheDecisionsOfAStoryIncludeEverythingMergedIntoIt(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1", "EVT-2", "EVT-3", "EVT-4")
	for i, id := range []string{"1", "2", "3", "4"} {
		addSession(t, s, "SES-"+id, "EVT-"+id)
		addDecisions(t, s, decision("DEC-"+id, "EVT-"+id, "SES-"+id, i%2 == 0, at.Add(-time.Duration(i)*time.Hour)))
	}
	mergeInto(t, s, "EVT-2", "EVT-3")
	mergeInto(t, s, "EVT-1", "EVT-2")
	expect(t, "survivor", decisionIDs(t, s, "EVT-1"), "DEC-3 DEC-2 DEC-1")
	expect(t, "absorbed event", decisionIDs(t, s, "EVT-2"), "DEC-3 DEC-2")
	expect(t, "other story", decisionIDs(t, s, "EVT-4"), "DEC-4")
	expect(t, "rows", text(t, s, `SELECT decision_id || ' ' || event_id FROM tank.decisions ORDER BY decision_id COLLATE "C"`),
		"DEC-1 EVT-1, DEC-2 EVT-2, DEC-3 EVT-3, DEC-4 EVT-4")
}

func TestOnlyAnArticleWithNothingBesideItIsADouble(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1", "EVT-2", "EVT-3", "EVT-4", "EVT-5", "EVT-6")
	for _, id := range []string{"1", "2", "3", "4", "5"} {
		addItem(t, s, "ITM-"+id, "EVT-"+id, at)
		addSession(t, s, "SES-"+id, "EVT-"+id)
	}
	addItem(t, s, "ITM-page", "EVT-1", at)
	exec(t, s, "UPDATE tank.items SET status = 'EVIDENCE' WHERE item_id = 'ITM-page'")
	addItem(t, s, "ITM-second", "EVT-2", at)
	addDecisions(t, s, decision("DEC-3", "EVT-3", "SES-3", false, at))
	addMilestones(t, s, milestone("MST-4", "EVT-4", "x", at), milestone("MST-1", "EVT-1", "x", at))
	set(t, s, "MST-1", rows.MilestoneCancelled, at)
	addSession(t, s, "SES-6", "EVT-6")
	addDecisions(t, s, decision("DEC-6", "EVT-6", "SES-6", true, at))
	mergeInto(t, s, "EVT-5", "EVT-6")
	for id, want := range map[string]bool{"1": true, "2": false, "3": false, "4": false, "5": false} {
		only, err := eventsdb.OnlyArticle(ctx, s, "EVT-"+id, "ITM-"+id)
		must(t, err)
		expect(t, "EVT-"+id, only, want)
	}
	only, err := eventsdb.OnlyArticle(ctx, s, "EVT-1", "ITM-2")
	must(t, err)
	expect(t, "an article of another story", only, false)
}

func TestTwoDecisionsOnOneNewsGiveOne(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1")
	addSession(t, s, "SES-1", "EVT-1")
	second := decision("DEC-2", "EVT-1", "SES-1", true, at)
	second.NewsKey = "item:DEC-1"
	var other <-chan error
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		if err := eventsdb.AddDecision(ctx, tx, decision("DEC-1", "EVT-1", "SES-1", true, at)); err != nil {
			return err
		}
		other = background(t, s, func(ctx context.Context, tx store.Tx) error { return eventsdb.AddDecision(ctx, tx, second) })
		waiting(t, s, 1)
		return nil
	})
	refusedBy(t, <-other, "decisions_session_id_news_key_key")
}
