//go:build integration

package attack_test

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/scenario"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	deadlocks = `SELECT deadlocks::text FROM pg_stat_database WHERE datname = current_database()`
	closed    = "This story is closed. Decide about the news here"
)

func (w *world) deadlocks() string {
	w.t.Helper()
	w.exec("SELECT pg_stat_force_next_flush()")
	time.Sleep(time.Second)
	return w.list(deadlocks)
}

func (w *world) story(n int) (eventID, sessionID string) {
	w.t.Helper()
	eventID = w.event(n)
	return eventID, w.session(fmt.Sprint("S", n), eventID)
}

func TestTenSessionsNeverDeadlock(t *testing.T) {
	w := newWorld(t)
	const count = 10
	events, sessions := make([]string, count), make([]string, count)
	for n := range count {
		events[n], sessions[n] = w.story(100 + n)
	}
	tools := []func(n int) (string, string){
		func(n int) (string, string) { return "decide", alert(fmt.Sprint("Step ", n)) },
		func(int) (string, string) { return "decide", silence() },
		func(n int) (string, string) { return "decide", sameStory(events[(n*3+1)%count]) },
		func(n int) (string, string) {
			return "schedule_milestone", milestone(fmt.Sprint("Vote ", n%3), testkit.Now().Add(time.Duration(n+6)*time.Hour))
		},
		func(int) (string, string) { return "get_market_truth", every()["get_market_truth"] },
	}
	for round := range 24 {
		var calls []contracts.ToolCall
		for n := range count {
			item := w.item(1000+round*count+n, events[n])
			owner := w.list(`SELECT session_id FROM tank.items WHERE item_id = $1`, item)
			tool, raw := tools[(round+n*3)%len(tools)](n + round)
			calls = append(calls, w.about(item, owner, tool, raw))
		}
		for i, result := range w.together(calls...) {
			if result.Status == rows.ToolError {
				t.Errorf("round %d, %s: %s", round, calls[i].Tool, result.Text)
			}
		}
		same(t, w.list(wrongs), "")
	}
	same(t, w.deadlocks(), "0")
	same(t, w.list(`SELECT event_id FROM tank.agent_sessions WHERE status = 'OPEN' GROUP BY 1 HAVING count(*) > 1`), "")
}

func TestCrossingHandOversLeaveOneStory(t *testing.T) {
	w := newWorld(t)
	for round := range 15 {
		first, a := w.story(200 + 2*round)
		second, b := w.story(201 + 2*round)
		one, two := w.item(200+2*round, first), w.item(201+2*round, second)
		handed := 0
		for _, result := range w.together(
			w.about(one, a, "decide", sameStory(second)), w.about(two, b, "decide", sameStory(first)),
		) {
			switch {
			case result.Status == rows.ToolOK && strings.Contains(result.Text, `"handed_to"`):
				handed++
			case result.Reason != closed:
				t.Errorf("%s %s", result.Status, result.Text)
			}
		}
		same(t, handed, 1)
		same(t, w.list(`SELECT count(*)::text FROM tank.events e JOIN tank.events s ON s.event_id = e.merged_into
WHERE e.event_id = ANY($1) AND s.lifecycle = 'OPEN'`, []string{first, second}), "1")
		same(t, w.list(`SELECT count(*)::text || '/' || count(DISTINCT event_id)::text FROM tank.items WHERE item_id = ANY($1)`,
			[]string{one, two}), "2/1")
	}
	same(t, w.list(wrongs), "")
	same(t, w.deadlocks(), "0")
}

func TestHandOversToOneStoryNeverDeadlock(t *testing.T) {
	w := newWorld(t)
	for round := range 8 {
		base := 1000 + round*100
		target, owner := w.story(base)
		var calls []contracts.ToolCall
		for n := range 5 {
			event, session := w.story(base + 1 + n)
			calls = append(calls, w.about(w.item(base+n, event), session, "decide", sameStory(target)),
				w.about(w.item(base+50+n, target), owner, "decide", alert(fmt.Sprint("Step ", n))))
		}
		for i, result := range w.together(calls...) {
			if result.Status != rows.ToolOK || !result.EndsTurn {
				t.Errorf("round %d, %s: %s", round, calls[i].Raw, result.Text)
			}
		}
		same(t, w.list(`SELECT concat(status, ' ', count(*)) FROM tank.items WHERE event_id = $1 GROUP BY status ORDER BY 1`, target),
			"DONE 5 | WITH_AGENT 5")
	}
	same(t, w.list(wrongs), "")
	same(t, w.deadlocks(), "0")
}

func ten(w *world, item, tool string, raw func(n int) string) []contracts.ToolCall {
	var calls []contracts.ToolCall
	for n := range 10 {
		calls = append(calls, w.about(item, scenario.Session, tool, raw(n)))
	}
	return calls
}

func TestTenDecisionsAboutOneNewsSendOneAlert(t *testing.T) {
	w := newWorld(t)
	item := w.item(50, bound)
	queued := 0
	for _, result := range w.together(ten(w, item, "decide", func(n int) string { return alert(fmt.Sprint("Text ", n)) })...) {
		if strings.Contains(result.Text, `"QUEUED"`) {
			queued++
		} else if !strings.Contains(result.Text, "A decision about this news is already recorded") {
			t.Error(result.Text)
		}
		same(t, result.EndsTurn, true)
	}
	same(t, queued, 1)
	same(t, w.list(`SELECT concat(status, count(*)) FROM tank.telegram_messages WHERE kind = 'ALERT' GROUP BY status`), "PENDING1")
	same(t, w.list(`SELECT concat(status, outcome) FROM tank.items WHERE item_id = $1`, item), "DONE")
}

func TestTheNameOfAMilestoneHoldsAtOnce(t *testing.T) {
	w := newWorld(t)
	w.together(ten(w, w.item(50, bound), "schedule_milestone", func(n int) string {
		return milestone([]string{"Vote", " vote"}[n%2], testkit.Now().Add(time.Duration(n+1)*time.Hour))
	})...)
	same(t, w.list(`SELECT concat(status, ' ', count(*)) FROM tank.milestones GROUP BY status ORDER BY 1`), "ARMED 1 | CANCELLED 9")
}

func TestNewsThatComesDuringAHandOverIsNotLost(t *testing.T) {
	w := newWorld(t)
	for round := range 8 {
		target, _ := w.story(300 + 2*round)
		event, session := w.story(301 + 2*round)
		items := []string{w.item(400+10*round, event)}
		for n := range 5 {
			items = append(items, w.fresh(401+10*round+n))
		}
		var coming sync.WaitGroup
		for _, item := range items[1:] {
			coming.Go(func() {
				if err := w.post(event, item); err != nil {
					t.Error(err)
				}
			})
		}
		result := w.together(w.about(items[0], session, "decide", sameStory(target)))[0]
		coming.Wait()
		if result.Status != rows.ToolOK || !strings.Contains(result.Text, `"handed_to"`) {
			t.Fatalf("%+v", result)
		}
		same(t, w.list(`SELECT i.item_id FROM tank.items i JOIN tank.events e USING (event_id) JOIN tank.agent_sessions s
 ON s.session_id = i.session_id AND s.event_id = i.event_id
WHERE i.item_id = ANY($1) AND i.status = 'WITH_AGENT' AND e.lifecycle = 'OPEN' ORDER BY 1`, items),
			strings.Join(slices.Sorted(slices.Values(items)), " | "))
	}
	same(t, w.list(wrongs), "")
	same(t, w.deadlocks(), "0")
}
