//go:build integration

package attack_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const volumes = `SELECT json_build_object(
  'events', (SELECT count(*) FROM tank.events),
  'merged', (SELECT count(*) FROM tank.events WHERE lifecycle = 'MERGED'),
  'readings', (SELECT count(*) FROM tank.event_items),
  'watches', (SELECT count(*) FROM tank.watches),
  'cards', (SELECT count(*) FROM tank.cards),
  'analyses', (SELECT count(*) FROM tank.token_analyses),
  'decided', (SELECT count(*) FROM tank.token_analyses WHERE decided_at IS NOT NULL),
  'sessions', (SELECT count(*) FROM tank.agent_sessions),
  'inputs', (SELECT count(*) FROM tank.agent_messages WHERE kind <> 'TOOL_RESULT'),
  'results', (SELECT count(*) FROM tank.agent_messages WHERE kind = 'TOOL_RESULT'),
  'sheets', (SELECT count(*) FROM tank.token_sheets),
  'items', (SELECT count(*) FROM tank.items),
  'messages', (SELECT count(*) FROM tank.telegram_messages))::text`

func (w *world) counted() map[string]int {
	w.t.Helper()
	var found map[string]int
	must(w.t, json.Unmarshal([]byte(w.list(volumes)), &found))
	return found
}

func ready(t *testing.T, tool string) (*world, contracts.ToolCall) {
	t.Helper()
	w := newWorld(t)
	w.exec(`UPDATE tank.events SET known_at = known_at - interval '1 day' WHERE event_id = $1`, foreign)
	w.session("SES-3", foreign)
	holder := "SES-1"
	if tool == "record_event" {
		holder = w.session("SES-2", "")
	}
	item := w.item(50, holder)
	if tool == "publish_card" {
		if r := w.dispatch(w.call(holder, "get_decision", every()["get_decision"])); r.Status != rows.ToolOK {
			t.Fatal(r.Text)
		}
	}
	if afterTheCard(tool) {
		w.delivered(holder)
	}
	return w, w.call(holder, tool, every()[tool], item, triggerOf(tool))
}

func triggerOf(tool string) string {
	if tool == "publish_research" {
		return string(contracts.Research)
	}
	return ""
}

func eachTool(t *testing.T, check func(t *testing.T, tool string)) {
	t.Helper()
	for _, tool := range slices.Sorted(maps.Keys(every())) {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			check(t, tool)
		})
	}
}

func TestEveryToolActsOnceAfterACrashUnderTenConnections(t *testing.T) {
	eachTool(t, func(t *testing.T, tool string) {
		alone, once := ready(t, tool)
		first := alone.dispatch(once)
		if afterTheCard(tool) && first.Status != rows.ToolOK {
			t.Fatalf("%s %s", first.Status, first.Text)
		}
		want, state := alone.counted(), alone.state()
		same(t, alone.dispatch(once), first)
		same(t, alone.state(), state)

		w, call := ready(t, tool)
		before := w.state()
		_, err := w.tools.Dispatch(w.ctx(), call, func(ctx context.Context, tx store.Tx, _ contracts.ToolResult) error {
			if _, err := tx.Exec(ctx, "SELECT pg_terminate_backend(pg_backend_pid())"); err != nil {
				return err
			}
			return fmt.Errorf("the backend is alive")
		})
		if err == nil || !store.Outage(err) {
			t.Fatalf("%v is not an outage", err)
		}
		if tool != "get_market_truth" {
			same(t, w.state(), before)
		}

		results := w.together(slices.Repeat([]contracts.ToolCall{call}, 10)...)
		for _, result := range results {
			same(t, result, results[0])
		}
		same(t, results[0].Status, first.Status)
		got := w.counted()
		if tool == "get_market_truth" {
			got["analyses"] = want["analyses"]
		}
		same(t, got, want)
	})
}
