//go:build integration

package timer

import (
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/watch/watchtest"
)

func recurring(id, eventID string, minutes int32, first, until time.Time) rows.Watch {
	return rows.Watch{
		WatchID: id, EventID: eventID, Kind: rows.WatchSchedule, Origin: "ANALYST", Text: "question of " + id, DueAt: &first,
		ExpiresAt: until, Status: rows.WatchArmed, CreatedAt: first.Add(-time.Duration(minutes) * time.Minute), EveryMin: &minutes,
	}
}

func (f *fixture) nextTick(id, want string) {
	f.Helper()
	f.read(want, `SELECT to_char(due_at AT TIME ZONE 'UTC', 'HH24:MI') || ' ' || status FROM tank.watches WHERE watch_id = '`+id+`'`)
}

func (f *fixture) readInputs() {
	f.Helper()
	watchtest.Exec(f, f.env.Store, `UPDATE tank.agent_messages m SET seq = n.seq FROM (
  SELECT id, row_number() OVER (PARTITION BY session_id ORDER BY id) AS seq FROM tank.agent_messages) n
WHERE n.id = m.id AND m.seq IS NULL`)
}

func TestAScheduleWakesAnIdleSessionAtEveryTick(t *testing.T) {
	f := newFixture(t)
	watchtest.AddEvent(t, f.env.Store, "e", noon)
	watchtest.AddWatches(t, f.env.Store, recurring("w", "e", 20, noon.Add(20*time.Minute+30*time.Second), noon.Add(2*day)))
	f.ok(noon.Add(20 * time.Minute))
	f.messages()
	f.nextTick("w", "12:20 ARMED")

	f.ok(noon.Add(21*time.Minute + 14*time.Second))
	f.messages("wake:w:20261018T1221")
	f.nextTick("w", "12:41 ARMED")
	sent := watchtest.Messages(t, f.env.Store)[0]
	var payload rows.WakePayload
	strict(t, sent.Payload, &payload)
	want := rows.WakePayload{
		Kind: "SCHEDULE_WAKE", EventID: "e", WatchID: "w", Question: "question of w", EveryMinutes: 20,
		TickAt: "2026-10-18T12:21:00Z", EndsAt: "2026-10-20T12:00:00Z",
	}
	if payload != want || sent.Priority != contracts.WakePriority || sent.EventID != "e" {
		t.Fatalf("%+v priority %d", payload, sent.Priority)
	}

	f.ok(noon.Add(40 * time.Minute))
	f.nextTick("w", "12:41 ARMED")
	f.ok(noon.Add(41 * time.Minute))
	f.messages("wake:w:20261018T1221")
	f.nextTick("w", "13:01 ARMED")

	f.readInputs()
	watchtest.Exec(t, f.env.Store, `UPDATE tank.agent_sessions SET turn_started_at = $1`, noon)
	f.ok(noon.Add(61 * time.Minute))
	f.messages("wake:w:20261018T1221")
	f.nextTick("w", "13:21 ARMED")

	watchtest.Exec(t, f.env.Store, `UPDATE tank.agent_sessions SET turn_started_at = NULL`)
	f.ok(noon.Add(81 * time.Minute))
	f.messages("wake:w:20261018T1221", "wake:w:20261018T1321")
	f.nextTick("w", "13:41 ARMED")

	f.readInputs()
	f.ok(noon.Add(145 * time.Minute))
	f.messages("wake:w:20261018T1221", "wake:w:20261018T1321", "wake:w:20261018T1425")
	f.nextTick("w", "14:45 ARMED")
	f.readInputs()
	f.ok(noon.Add(160 * time.Minute))
	f.messages("wake:w:20261018T1221", "wake:w:20261018T1321", "wake:w:20261018T1425")
	f.ok(noon.Add(165 * time.Minute))
	f.messages("wake:w:20261018T1221", "wake:w:20261018T1321", "wake:w:20261018T1425", "wake:w:20261018T1445")
	f.nextTick("w", "15:05 ARMED")
	f.watches("w ARMED")
}

func TestAScheduleThatEndsTakesItsWaitingWakeAlong(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"closed", "kept", "open"} {
		watchtest.AddEvent(t, f.env.Store, id, noon)
	}
	first := noon.Add(20 * time.Minute)
	watchtest.AddWatches(t, f.env.Store,
		recurring("a", "closed", 20, first, noon.Add(2*day)), recurring("b", "kept", 20, first, noon.Add(2*day)),
		recurring("c", "open", 20, first, noon.Add(30*time.Minute)))
	f.ok(first)
	f.messages("wake:a:20261018T1220", "wake:b:20261018T1220", "wake:c:20261018T1220")
	watchtest.Exec(t, f.env.Store, `UPDATE tank.events SET lifecycle = 'CLOSED' WHERE event_id = 'closed'`)
	f.ok(noon.Add(30 * time.Minute))
	f.watches("a CANCELLED, b ARMED, c EXPIRED")
	f.messages("wake:b:20261018T1220")
}

func TestAScheduleEndsAtItsExpiryAndWithItsEvent(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"closed", "gone", "merged", "open", "survivor"} {
		watchtest.AddEvent(t, f.env.Store, id, noon)
	}
	later := noon.Add(day)
	watchtest.AddWatches(t, f.env.Store,
		recurring("a", "closed", 30, later, noon.Add(2*day)), recurring("b", "gone", 30, later, noon.Add(2*day)),
		recurring("c", "merged", 30, later, noon.Add(2*day)), recurring("d", "open", 30, noon.Add(time.Hour), noon.Add(time.Hour)),
		recurring("e", "survivor", 30, later, noon.Add(2*day)))
	f.ok(noon)
	f.watches("a ARMED, b ARMED, c ARMED, d ARMED, e ARMED")
	watchtest.Exec(t, f.env.Store, `UPDATE tank.events SET lifecycle = 'CLOSED' WHERE event_id = 'closed'`)
	watchtest.Exec(t, f.env.Store, `UPDATE tank.events SET lifecycle = 'INVALIDATED' WHERE event_id = 'gone'`)
	watchtest.Exec(t, f.env.Store, `UPDATE tank.events SET lifecycle = 'MERGED', merged_into = 'survivor' WHERE event_id = 'merged'`)
	f.ok(noon.Add(time.Minute))
	f.watches("a CANCELLED, b CANCELLED, c CANCELLED, d ARMED, e ARMED")
	f.ok(noon.Add(time.Hour))
	f.watches("a CANCELLED, b CANCELLED, c CANCELLED, d EXPIRED, e ARMED")
	f.messages()
	f.ok(noon.Add(day))
	f.messages("wake:e:20261019T1200")
}
