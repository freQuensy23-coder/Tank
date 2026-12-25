//go:build integration

package plan_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/plan"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const scheduleTool = "set_wake_schedule"

func every(minutes int, question string) record.Record {
	return record.Record{"action": "SET", "every_minutes": minutes, "question": question}
}

func off() record.Record { return record.Record{"action": "OFF"} }

func (w *world) schedules() []rows.Watch { return w.watches(rows.WatchSchedule) }

func (w *world) refusedLike(part, tool string, args any) {
	w.t.Helper()
	if result := w.dispatch(tool, args); result.Status == rows.ToolOK || !strings.Contains(result.Reason+result.Text, part) {
		w.t.Fatalf("%s %q %s, want %q", result.Status, result.Reason, result.Text, part)
	}
}

func TestAWakeUpIsArmedOnlyAfterTheFirstDeliveredCard(t *testing.T) {
	w := newWorld(t)
	w.undeliver()
	w.add(watchOf(rows.WatchMetric, "CND-OLD"))
	w.add(scheduleOf("CND-SCHEDULE", 30))
	asks := map[string]record.Record{
		conditionTool + " metric": arm(leaf(5)),
		conditionTool + " review": review(testkit.Now().Add(time.Hour), "Why?"),
		scheduleTool:              every(30, "Did the counterparty confirm?"),
	}
	for name, args := range asks {
		w.refused(plan.NotDeliveredText, strings.Fields(name)[0], args)
	}
	w.execute(`INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate,
  build, created_at) VALUES ($1, 1, 'FULL', 'MAJOR', '{}', '{}', '{}', '{}', false, 'b', $2)`, event, testkit.Now())
	w.execute(`INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, card_version, status, created_at)
VALUES ('OUT', 'CARD', 'card:' || $1::text || ':1', -1001, $1, 1, 'PENDING', $2)`, event, testkit.Now())
	for name, args := range asks {
		w.refused(plan.NotDeliveredText, strings.Fields(name)[0], args)
	}
	if len(w.rules()) != 1 || len(w.schedules()) != 1 {
		t.Fatalf("%+v", w.snapshot().Watches)
	}
	w.accepted("schedule_milestone", milestone("Vote ends", testkit.Now().Add(time.Hour), "S14"))
	w.accepted(conditionTool, disarm("CND-OLD"))
	w.accepted(scheduleTool, off())

	w.execute(`UPDATE tank.telegram_messages SET status = 'SENT', sent_at = $1, message_id = 100`, testkit.Now())
	for name, args := range asks {
		w.accepted(strings.Fields(name)[0], args)
	}
}

func TestAWakeUpIsArmedAfterTheCardOfAnAbsorbedEvent(t *testing.T) {
	w := newWorld(t)
	w.undeliver()
	w.deliver(other)
	w.refused(plan.NotDeliveredText, scheduleTool, every(30, "Did the counterparty confirm?"))
	w.execute(`UPDATE tank.events SET lifecycle = 'MERGED', merged_into = $1 WHERE event_id = $2`, event, other)
	w.accepted(scheduleTool, every(30, "Did the counterparty confirm?"))
	w.accepted(conditionTool, review(testkit.Now().Add(time.Hour), "Why?"))
}

func TestAScheduleThatIsSwitchedOffOrReplacedTakesItsWaitingWakeAlong(t *testing.T) {
	w := newWorld(t)
	wake := func(watchID string) {
		t.Helper()
		w.execute(`INSERT INTO tank.agent_messages (session_id, kind, dedup_key, priority, content, created_at)
VALUES ($1, 'INPUT', $2, $3, '{}', $4)`, session, contracts.KeyScheduleWake(watchID, testkit.Now()), contracts.WakePriority, testkit.Now())
	}
	waits := func(want ...string) {
		t.Helper()
		found, err := store.Collect[string](testkit.Context(t), w.store,
			`SELECT split_part(dedup_key, ':', 2) FROM tank.agent_messages WHERE seq IS NULL ORDER BY id`, nil)
		must(t, err)
		if strings.Join(found, " ") != strings.Join(want, " ") {
			t.Fatalf("waiting wakes of %q, want %q", found, want)
		}
	}
	w.accepted(scheduleTool, every(20, "Did the counterparty confirm?"))
	first := w.schedules()[0].WatchID
	wake("CND-OTHER")
	wake(first)
	waits("CND-OTHER", first)
	w.accepted(scheduleTool, every(30, "Is the listing live?"))
	waits("CND-OTHER")
	second := w.schedules()[1].WatchID
	wake(second)
	w.accepted(scheduleTool, off())
	waits("CND-OTHER")
}

func TestAReplayArmsWithoutADeliveredCard(t *testing.T) {
	w := newWorld(t)
	w.undeliver()
	settings := testkit.Generation(t).Settings()
	settings.Replay = true
	gen, err := config.Resolve(settings)
	must(t, err)
	w.tools = newTools(t, w.store, gen, newSet(t, gen, w.clock, &sheets{}))
	w.accepted(conditionTool, arm(leaf(5)))
	w.accepted(scheduleTool, every(30, "Did the counterparty confirm?"))
}

func TestARuleLivesFortyEightHoursByDefault(t *testing.T) {
	w := newWorld(t)
	w.accepted(conditionTool, arm(leaf(5)))
	w.accepted(conditionTool, review(testkit.Now().Add(47*time.Hour), "Why?"))
	w.refused("review_at must be in the future and before the condition expiry", conditionTool,
		review(testkit.Now().Add(49*time.Hour), "Why later?"))
	w.accepted(scheduleTool, every(30, "Did the counterparty confirm?"))
	watches := append(w.rules(), w.schedules()...)
	if len(watches) != 3 {
		t.Fatalf("%+v", watches)
	}
	for _, watch := range watches {
		if !watch.ExpiresAt.Equal(testkit.Now().Add(48 * time.Hour)) {
			t.Fatalf("%s %s expires at %s", watch.Kind, watch.WatchID, watch.ExpiresAt)
		}
	}
	long := every(60, "Still open?")
	long["expires_in_hours"] = 168
	w.accepted(scheduleTool, long)
	if last := w.schedules()[1]; !last.ExpiresAt.Equal(testkit.Now().Add(168 * time.Hour)) {
		t.Fatalf("%+v", last)
	}
	for _, hours := range []int{0, 169} {
		long["expires_in_hours"] = hours
		w.refusedLike("expires_in_hours", scheduleTool, long)
	}
}

func scheduleOf(id string, minutes int32) rows.Watch {
	watch := watchOf(rows.WatchReview, id)
	watch.Kind, watch.EveryMin = rows.WatchSchedule, &minutes
	return watch
}

func TestTheWakeScheduleOfAnEvent(t *testing.T) {
	w := newWorld(t)
	w.refusedLike("every_minutes", scheduleTool, every(19, "Too often?"))
	w.refused("SET requires every_minutes and question", scheduleTool, record.Record{"action": "SET", "every_minutes": 30})
	w.refused("SET requires every_minutes and question", scheduleTool, record.Record{"action": "SET", "question": "When?"})
	short := every(60, "Too rare?")
	short["expires_in_hours"] = 1
	w.refused("every_minutes must be shorter than the lifetime of the schedule", scheduleTool, short)
	shown := w.accepted(scheduleTool, off())
	if shown["accepted"] != false || shown["reason"] != "NO_SCHEDULE" || len(w.schedules()) != 0 {
		t.Fatalf("%v", shown)
	}

	shown = w.accepted(scheduleTool, every(20, "  Did the counterparty confirm the deal?  "))
	first := w.schedules()[0]
	if first.Status != rows.WatchArmed || *first.EveryMin != 20 || first.Text != "Did the counterparty confirm the deal?" ||
		!first.DueAt.Equal(testkit.Now().Add(20*time.Minute)) || first.TokenID != nil || first.Expr != nil {
		t.Fatalf("%+v", first)
	}
	view := record.Map(shown, "schedule")
	if shown["accepted"] != true || shown["replaced_previous"] != nil || view["question"] != first.Text ||
		view["every_minutes"] != float64(20) || view["next_wake_at"] != "2026-12-24T00:20:00Z" ||
		view["expires_at"] != "2026-12-26T00:00:00Z" || view["status"] != "ARMED" {
		t.Fatalf("%v", shown)
	}

	w.clock.Advance(5 * time.Minute)
	shown = w.accepted(scheduleTool, every(45, "Is the listing live?"))
	all := w.schedules()
	if len(all) != 2 || all[0].Status != rows.WatchCancelled || all[1].Status != rows.WatchArmed ||
		*all[1].EveryMin != 45 || !all[1].DueAt.Equal(testkit.Now().Add(50*time.Minute)) || shown["replaced_previous"] != true {
		t.Fatalf("%+v %v", all, shown)
	}
	err := w.store.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		return eventsdb.AddWatch(ctx, tx, scheduleOf("CND-SECOND", 30))
	})
	if err == nil || !strings.Contains(err.Error(), "watches_one_schedule_idx") {
		t.Fatalf("a second armed schedule: %v", err)
	}
	w.refused("cond_id does not name a watch condition of this event", conditionTool, disarm(all[1].WatchID))

	shown = w.accepted(scheduleTool, off())
	if all = w.schedules(); shown["accepted"] != true || shown["status"] != "CANCELLED" || all[1].Status != rows.WatchCancelled {
		t.Fatalf("%+v %v", all, shown)
	}
	w.execute(`UPDATE tank.events SET lifecycle = 'CLOSED' WHERE event_id = $1`, event)
	w.refused("Cannot set a wake schedule for a terminal event", scheduleTool, every(30, "Anything?"))
}

func TestTheScheduleIsNotOneOfTheTenRules(t *testing.T) {
	w := newWorld(t)
	w.accepted(scheduleTool, every(30, "Did the counterparty confirm?"))
	for n := range 10 {
		w.accepted(conditionTool, arm(leaf(n)))
	}
	w.refused(tooMany, conditionTool, arm(leaf(99)))
	w.accepted(scheduleTool, every(40, "And now?"))
	if armed := w.schedules(); len(armed) != 2 || armed[1].Status != rows.WatchArmed {
		t.Fatalf("%+v", armed)
	}
}

func TestTheDatabaseRefusesAWrongSchedule(t *testing.T) {
	w := newWorld(t)
	for name, change := range map[string]func(watch *rows.Watch){
		"too often":             func(watch *rows.Watch) { *watch.EveryMin = 19 },
		"no interval":           func(watch *rows.Watch) { watch.EveryMin = nil },
		"fired":                 func(watch *rows.Watch) { at := testkit.Now(); watch.Status, watch.FiredAt = rows.WatchFired, &at },
		"a review with a cycle": func(watch *rows.Watch) { watch.Kind = rows.WatchReview },
	} {
		watch := scheduleOf("CND-"+name, 30)
		change(&watch)
		err := w.store.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
			return eventsdb.AddWatch(ctx, tx, watch)
		})
		if err == nil || !strings.Contains(err.Error(), "watches_schedule_check") {
			t.Fatalf("%s: %v", name, err)
		}
	}
}
