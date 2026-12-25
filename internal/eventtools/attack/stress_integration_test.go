//go:build integration

package attack_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const deadlocks = `SELECT deadlocks::text FROM pg_stat_database WHERE datname = current_database()`

func (w *world) deadlocks() string {
	w.t.Helper()
	w.exec("SELECT pg_stat_force_next_flush()")
	time.Sleep(time.Second)
	return w.list(deadlocks)
}

func (w *world) linked(eventID string, items ...string) {
	w.t.Helper()
	for _, item := range items {
		w.exec(`INSERT INTO tank.event_items (reading_id, item_id, event_id, link, created_at)
VALUES ($1, $2, $3, CASE WHEN EXISTS (SELECT 1 FROM tank.event_items r WHERE r.item_id = $2 AND r.link = 'ORIGIN')
 THEN 'CORROBORATION' ELSE 'ORIGIN' END, $4)`,
			w.ids.NewID(rows.PrefixReading), item, eventID, w.base.Clock.Now())
	}
}

func TestTenSessionsWithSharedNewsNeverDeadlock(t *testing.T) {
	w := newWorld(t)
	const count = 10
	var items []string
	for n := range count {
		id := w.session(fmt.Sprint("S", n), "")
		must(t, os.MkdirAll(filepath.Join(w.work.Folder(id), "workspace"), 0o755))
		items = append(items, w.item(100+n, fmt.Sprint("S", n)))
	}
	var events []string
	for n := range count {
		events = append(events, w.event(100+n, token))
		w.exec(`UPDATE tank.agent_sessions SET event_id = $2 WHERE session_id = $1`, fmt.Sprint("S", n), events[n])
		w.linked(events[n], items[n], items[(n*7+3)%count], items[(n*3+5)%count])
	}
	tools := []func(n int) (string, string){
		func(int) (string, string) { return "report_event", repeated() },
		func(n int) (string, string) {
			return "report_event", report(`"NEW_FACT"`, []string{"MATERIAL", "MAJOR", "SHOCK"}[n%3], fmt.Sprint("Step ", n))
		},
		func(n int) (string, string) { return "set_watch_condition", metric(n) },
		func(n int) (string, string) {
			return "schedule_milestone", milestone(fmt.Sprint("Vote ", n), testkit.Now().Add(6*time.Hour))
		},
		func(int) (string, string) { return "get_market_truth", every()["get_market_truth"] },
		func(n int) (string, string) { return "merge_into", merge(events[(n*3+1)%count]) },
	}
	for round := range 24 {
		w.exec(`UPDATE tank.telegram_messages SET status = 'SENT', message_id = id, sent_at = created_at
WHERE kind = 'ITEM' AND status = 'PENDING'`)
		w.exec(`UPDATE tank.items SET status = 'DONE', outcome = 'SESSION_FAILED'`)
		var calls []contracts.ToolCall
		for n := range count {
			tool, raw := tools[(round+n*5)%(len(tools)-1)](n)
			if round%6 == 5 && n%5 == 0 {
				tool, raw = tools[len(tools)-1](n + round)
			}
			calls = append(calls, w.call(fmt.Sprint("S", n), tool, raw, items[(n+round)%count]))
		}
		for i, result := range w.together(calls...) {
			if result.Status == rows.ToolError {
				t.Errorf("round %d, %s: %s", round, calls[i].Tool, result.Text)
			}
		}
	}
	same(t, w.deadlocks(), "0")
	same(t, w.list(`SELECT event_id FROM tank.events WHERE lifecycle = 'MERGED' AND merged_into IS NULL`), "")
	same(t, w.list(`SELECT event_id FROM tank.agent_sessions WHERE status = 'OPEN' GROUP BY 1 HAVING count(*) > 1`), "")
	same(t, w.list(`SELECT r.event_id FROM tank.event_items r JOIN tank.events e USING (event_id) WHERE e.lifecycle = 'MERGED'`), "")
}

func TestCrossingMergesLeaveOneSurvivor(t *testing.T) {
	w := newWorld(t)
	for round := range 15 {
		first, second := w.event(200+2*round), w.event(201+2*round)
		a, b := w.session(fmt.Sprint("A", round), first), w.session(fmt.Sprint("B", round), second)
		one, two := w.item(200+2*round, a), w.item(201+2*round, b)
		w.linked(first, one)
		w.linked(second, two)
		w.linked(first, two)
		results := w.together(w.call(a, "merge_into", merge(second), one), w.call(b, "merge_into", merge(first), two))
		var accepted int
		for _, result := range results {
			switch {
			case result.Status == rows.ToolOK && !strings.Contains(result.Text, "EVENT_SCOPE"):
				accepted++
			case strings.Contains(result.Text, "Merge requires a bound source event"),
				strings.Contains(result.Text, "Merge target must be an open event"):
			default:
				t.Errorf("%s %s", result.Status, result.Text)
			}
		}
		same(t, accepted, 1)
		same(t, w.list(`SELECT count(*)::text FROM tank.events e JOIN tank.events s ON s.event_id = e.merged_into
WHERE e.event_id = ANY($1) AND s.lifecycle = 'OPEN'`, []string{first, second}), "1")
		same(t, w.list(`SELECT count(DISTINCT r.item_id)::text || '/' || count(DISTINCT r.event_id)::text FROM tank.event_items r
WHERE r.event_id = ANY($1)`, []string{first, second}), "2/1")
	}
	same(t, w.deadlocks(), "0")
}

func TestMergesAndReportsOfSharedNewsNeverDeadlock(t *testing.T) {
	w := newWorld(t)
	for round := range 8 {
		var calls []contracts.ToolCall
		var items []string
		base := 1000 + round*100
		for n := range 5 {
			first, second := w.event(base+2*n), w.event(base+2*n+1)
			a, b := w.session(fmt.Sprint("A", base+n), first), w.session(fmt.Sprint("B", base+n), second)
			late, early := w.item(base+50+n, a), w.item(base+n, b)
			items = append(items, late, early)
			w.linked(first, late)
			w.linked(second, early)
			calls = append(calls, w.call(b, "merge_into", merge(first), early))
		}
		for n := range 5 {
			event := w.event(base + 20 + n)
			w.linked(event, items...)
			calls = append(calls, w.call(w.session(fmt.Sprint("Z", base+n), event), "report_event", repeated(), items[0]))
		}
		for i, result := range w.together(calls...) {
			if result.Status != rows.ToolOK {
				t.Errorf("round %d, %s: %s", round, calls[i].Tool, result.Text)
			}
		}
	}
	same(t, w.deadlocks(), "0")
}

func ten(w *world, session, tool, item string, raw func(n int) string) []contracts.ToolCall {
	var calls []contracts.ToolCall
	for n := range 10 {
		calls = append(calls, w.call(session, tool, raw(n), item))
	}
	return calls
}

func TestTenReportsOfOneSessionMakeOneEvent(t *testing.T) {
	w := newWorld(t)
	item := w.item(50, w.session("SES-2", ""))
	w.exec(`UPDATE tank.agent_sessions SET opened_at = opened_at + interval '1 second' WHERE session_id = 'SES-2'`)
	accepted := 0
	for _, result := range w.together(ten(w, "SES-2", "report_event", item, func(n int) string {
		return report("null", "MAJOR", fmt.Sprint("Launch ", n))
	})...) {
		if !strings.Contains(result.Text, `"EVENT_ALREADY_BOUND"`) {
			accepted++
		}
		same(t, result.Status, rows.ToolOK)
	}
	same(t, accepted, 1)
	same(t, w.list(`SELECT count(*)::text FROM tank.events WHERE statement LIKE 'Launch %'`), "1")
	same(t, w.list(`SELECT concat(status, outcome) FROM tank.items WHERE item_id = $1`, item), "DONE")
}

func TestTenCardsAtOncePublishOne(t *testing.T) {
	w := newWorld(t)
	item := w.item(50, "SES-1")
	published := 0
	for _, result := range w.together(ten(w, "SES-1", "report_event", item, func(int) string { return repeated() })...) {
		if strings.Contains(result.Text, `"published":true`) {
			published++
		} else if !strings.Contains(result.Text, `"NO_MATERIAL_CHANGE"`) {
			t.Error(result.Text)
		}
	}
	same(t, published, 1)
	same(t, w.list(`SELECT concat(card_version, status) FROM tank.telegram_messages WHERE kind = 'CARD'`), "1PENDING")
}

func TestTheLimitOfRulesAndTheNameOfAMilestoneHoldAtOnce(t *testing.T) {
	w := newWorld(t)
	w.delivered("SES-1")
	w.together(append(ten(w, "SES-1", "set_watch_condition", "", metric),
		ten(w, "SES-1", "set_watch_condition", "", func(n int) string { return metric(n + 5) })...)...)
	w.together(append(ten(w, "SES-1", "schedule_milestone", "", func(n int) string {
		return milestone("Vote", testkit.Now().Add(time.Duration(n+1)*time.Hour))
	}), ten(w, "SES-1", "set_watch_condition", "", func(n int) string { return review(fmt.Sprint("Done ", n, "?")) })...)...)
	same(t, w.list(`SELECT concat(kind, ' ', count(*)) FROM tank.watches WHERE status = 'ARMED' GROUP BY kind ORDER BY kind`),
		"METRIC 10 | MILESTONE 1")
	same(t, w.list(`SELECT count(DISTINCT expr)::text FROM tank.watches WHERE kind = 'METRIC'`), "10")
}

func TestReportsDuringAMergeAreNotLost(t *testing.T) {
	w := newWorld(t)
	for round := range 8 {
		first, second := w.event(300+2*round), w.event(301+2*round)
		a, b := w.session(fmt.Sprint("A", round), first), w.session(fmt.Sprint("B", round), second)
		var calls []contracts.ToolCall
		for n := range 4 {
			calls = append(calls, w.call(b, "report_event", report(`"SAME_FACT"`, "LOW", "Protocol launches"), w.item(300+10*round+n, b)),
				w.call(a, "report_event", report(`"SAME_FACT"`, "LOW", "Protocol launches"), w.item(305+10*round+n, a)))
		}
		calls = append(calls, w.call(b, "merge_into", merge(first)))
		accepted := 0
		for i, result := range w.together(calls...) {
			if result.Status != rows.ToolOK {
				t.Fatal(result.Text)
			}
			if calls[i].Tool == "report_event" && !strings.Contains(result.Text, `"EVENT_SCOPE"`) {
				accepted++
			}
		}
		same(t, w.list(`SELECT concat(event_id, ' ', count(*)) FROM tank.event_items WHERE event_id = ANY($1) GROUP BY event_id`,
			[]string{first, second}), fmt.Sprint(first, " ", accepted))
	}
	same(t, w.deadlocks(), "0")
}
