//go:build integration

package attack_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/eventtools/publish/scenario"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

func ownEventOnly() []string {
	return []string{
		"add_observation", "set_assessment", "set_beneficiaries", "get_market_truth", "get_decision", "publish_card",
		"schedule_milestone", "set_watch_condition", "propose_token_context_edit", "merge_into",
		"set_wake_schedule", "post_finding", "publish_research",
	}
}

func withoutResults(state string) string {
	return strings.Join(slices.DeleteFunc(strings.Split(state, "\n"), func(line string) bool {
		return strings.HasPrefix(line, "agent_messages: ")
	}), "\n")
}

func TestNoToolChangesAnotherEventOrAMergedOne(t *testing.T) {
	for _, one := range []struct {
		name, session, want string
		prepare             func(w *world)
	}{
		{"unbound", "SES-2", "REFUSED", func(w *world) { w.session("SES-2", "") }},
		{"another event in the arguments", "SES-1", "REFUSED", func(*world) {}},
		{"merged", "SES-1", "OK", func(w *world) {
			w.exec(`UPDATE tank.events SET lifecycle = 'MERGED', merged_into = $2 WHERE event_id = $1`, bound, foreign)
		}},
	} {
		t.Run(one.name, func(t *testing.T) {
			w := newWorld(t)
			w.exec(`UPDATE tank.events SET known_at = known_at - interval '1 day' WHERE event_id = $1`, foreign)
			w.session("SES-3", foreign)
			item := w.item(50, "SES-3")
			one.prepare(w)
			before := withoutResults(w.state())
			for _, tool := range ownEventOnly() {
				raw := every()[tool]
				if one.want == "REFUSED" && one.session == "SES-1" {
					if tool == "merge_into" {
						continue
					}
					raw = strings.Replace(raw, "{", `{"event_id": "`+foreign+`", `, 1)
				}
				result := w.dispatch(w.call(one.session, tool, raw, item))
				if string(result.Status) != one.want {
					t.Errorf("%s: %s %s", tool, result.Status, result.Text)
				}
				if one.want == "OK" && !strings.Contains(result.Text, `"EVENT_SCOPE"`) && !strings.Contains(result.Text, `"TERMINAL_EVENT"`) {
					t.Errorf("%s: %s", tool, result.Text)
				}
				if withoutResults(w.state()) != before {
					t.Fatalf("%s changed the database", tool)
				}
			}
		})
	}
}

func TestToolsOfASessionLeaveOtherEventsAlone(t *testing.T) {
	w := newWorld(t)
	w.session("SES-3", foreign)
	w.linked(foreign, w.item(50, "SES-3"))
	theirs := func() string {
		return w.list(`SELECT to_jsonb(e)::text FROM tank.events e WHERE event_id = $1
UNION ALL SELECT to_jsonb(r)::text FROM tank.event_items r WHERE event_id = $1
UNION ALL SELECT to_jsonb(s)::text FROM tank.agent_sessions s WHERE event_id = $1`, foreign)
	}
	before := theirs()
	for _, tool := range slices.Sorted(maps.Keys(every())) {
		if tool != "merge_into" {
			w.dispatch(w.call("SES-1", tool, every()[tool]))
		}
	}
	same(t, theirs(), before)
	same(t, w.list(`SELECT count(*)::text FROM tank.watches WHERE event_id = $1`, foreign), "0")
}

func TestAClosedSessionWithoutAnEventRecordsNothing(t *testing.T) {
	w := newWorld(t)
	w.session("SES-2", "")
	item := w.item(50, "SES-2")
	w.exec(`UPDATE tank.agent_sessions SET status = 'CLOSED', closed_at = opened_at WHERE session_id = 'SES-2'`)
	before := withoutResults(w.state())
	result := w.dispatch(w.call("SES-2", "record_event", extraction("Launch"), item))
	same(t, string(result.Status)+" "+result.Reason, "REFUSED Agent session SES-2 is not open")
	same(t, withoutResults(w.state()), before)
	call := w.call("SES-9", "get_event", `{}`)
	if _, err := w.tools.Dispatch(w.ctx(), call, scenario.Write(call)); err == nil || err.Error() != "Agent session SES-9 does not exist" {
		t.Fatal(err)
	}
}

func TestADisarmDuringTheFiringEndsInOneState(t *testing.T) {
	w := newWorld(t)
	w.delivered("SES-1")
	for round := range 12 {
		w.dispatch(w.call("SES-1", "set_watch_condition", metric(round)))
		id := w.list(`SELECT watch_id FROM tank.watches WHERE status = 'ARMED'`)
		fired := make(chan bool, 1)
		go func() { fired <- w.fire(id) }()
		result := w.together(w.call("SES-1", "set_watch_condition", disarm(id)))[0]
		status := w.list(`SELECT status FROM tank.watches WHERE watch_id = $1`, id)
		switch {
		case <-fired:
			same(t, status, rows.WatchFired)
			if !strings.Contains(result.Text, `"reason":"NOT_ARMED"`) || !strings.Contains(result.Text, `"FIRED"`) {
				t.Fatal(result.Text)
			}
		default:
			same(t, status, rows.WatchCancelled)
			if !strings.Contains(result.Text, `"accepted":true`) {
				t.Fatal(result.Text)
			}
		}
	}
}

func TestNewsThatTheAgentLeftUnfinishedIsDoneOnceItIsRecorded(t *testing.T) {
	w := newWorld(t)
	item := w.item(50, "SES-1")
	w.exec(`UPDATE tank.items SET status = 'FAILED', outcome = 'AGENT_INCOMPLETE' WHERE item_id = $1`, item)
	raw := strings.Replace(observation("CORROBORATION"), "{", `{"item_id": "`+item+`", `, 1)
	same(t, w.dispatch(w.call("SES-1", "add_observation", raw)).Status, rows.ToolOK)
	same(t, w.list(`SELECT concat(status, outcome) FROM tank.items WHERE item_id = $1`, item), "DONE")
}
