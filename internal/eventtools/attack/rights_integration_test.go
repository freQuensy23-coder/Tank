//go:build integration

package attack_test

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/freQuensy23-coder/Tank/internal/eventtools/scenario"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func ownEventOnly() []string {
	return []string{"get_market_truth", "schedule_milestone", "propose_token_context_edit", "decide"}
}

func withoutResults(state string) string {
	return strings.Join(slices.DeleteFunc(strings.Split(state, "\n"), func(line string) bool {
		return strings.HasPrefix(line, "agent_messages: ")
	}), "\n")
}

func TestNoToolChangesAnotherEventOrAMergedOne(t *testing.T) {
	for _, one := range []struct{ name, status, shown string }{
		{"another event in the arguments", "REFUSED", "unknown fields ['event_id']"}, {"merged", "OK", `"EVENT_SCOPE"`},
	} {
		t.Run(one.name, func(t *testing.T) {
			w := newWorld(t)
			item := w.item(50, bound)
			if one.name == "merged" {
				w.exec(`UPDATE tank.events SET lifecycle = 'MERGED', merged_into = $2 WHERE event_id = $1`, bound, foreign)
			}
			before := withoutResults(w.state())
			for _, tool := range ownEventOnly() {
				raw := every()[tool]
				if one.name != "merged" {
					raw = strings.Replace(raw, "{", `{"event_id": "`+foreign+`", `, 1)
				}
				result := w.dispatch(w.about(item, scenario.Session, tool, raw))
				if string(result.Status) != one.status || !strings.Contains(result.Text, one.shown) {
					t.Errorf("%s: %s %s", tool, result.Status, result.Text)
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
	w.item(51, foreign)
	item := w.item(50, bound)
	theirs := func() string {
		return w.list(`SELECT to_jsonb(e)::text FROM tank.events e WHERE event_id = $1
UNION ALL SELECT to_jsonb(i)::text FROM tank.items i WHERE event_id = $1
UNION ALL SELECT to_jsonb(m)::text FROM tank.milestones m WHERE event_id = $1
UNION ALL SELECT to_jsonb(d)::text FROM tank.decisions d WHERE event_id = $1
UNION ALL SELECT to_jsonb(s)::text FROM tank.agent_sessions s WHERE event_id = $1`, foreign)
	}
	before := theirs()
	for _, tool := range slices.Sorted(maps.Keys(every())) {
		w.dispatch(w.about(item, scenario.Session, tool, every()[tool]))
	}
	same(t, theirs(), before)
}

func TestACallOfAnUnknownSessionIsAnError(t *testing.T) {
	w := newWorld(t)
	call := w.call("SES-9", "get_event", `{}`)
	_, err := w.tools.Dispatch(w.ctx(), call, scenario.Write(call))
	if err == nil || err.Error() != "Agent session SES-9 does not exist" {
		t.Fatal(err)
	}
}

func TestTheAgentReadsDecisionsAndDatesAndCannotWriteThem(t *testing.T) {
	w := newWorld(t)
	w.dispatch(w.about(w.item(50, bound), scenario.Session, "decide", every()["decide"]))
	agent, err := pgx.Connect(w.ctx(), testkit.AgentRoleURL(t, w.base.Store))
	must(t, err)
	defer func() { must(t, agent.Close(w.ctx())) }()
	var decisions, milestones int
	must(t, agent.QueryRow(w.ctx(), `SELECT (SELECT count(*) FROM tank.decisions), (SELECT count(*) FROM tank.milestones)`).
		Scan(&decisions, &milestones))
	same(t, []int{decisions, milestones}, []int{1, 0})
	_, err = agent.Exec(w.ctx(), "SET default_transaction_read_only = off")
	must(t, err)
	for _, statement := range []string{
		"DELETE FROM tank.decisions", "UPDATE tank.decisions SET send = false", "DELETE FROM tank.milestones",
		"INSERT INTO tank.milestones SELECT * FROM tank.milestones",
	} {
		_, err := agent.Exec(w.ctx(), statement)
		var refused *pgconn.PgError
		if !errors.As(err, &refused) || refused.Code != "42501" {
			t.Errorf("%s: %v", statement, err)
		}
	}
}
