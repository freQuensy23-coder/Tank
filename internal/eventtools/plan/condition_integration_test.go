//go:build integration

package plan_test

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	conditionTool = "set_watch_condition"
	tooMany       = "At most 10 agent rules may be ARMED per event; DISARM one first"
)

func watchOf(kind rows.WatchKind, id string) rows.Watch {
	watch := rows.Watch{
		WatchID: id, EventID: event, Kind: kind, Origin: eventdom.OriginAnalyst, Text: id, Status: rows.WatchArmed,
		ExpiresAt: testkit.Now().Add(72 * time.Hour), CreatedAt: testkit.Now(),
	}
	uniswap, due, source := token, testkit.Now().Add(time.Hour), "S14"
	switch kind {
	case rows.WatchMetric:
		watch.TokenID = &uniswap
		watch.Expr = record.Record{"metric": "event.state", "op": "==", "value": "LIVE"}
	case rows.WatchReview:
		watch.DueAt = &due
	case rows.WatchMilestone:
		watch.DueAt, watch.SourceID = &due, &source
	}
	return watch
}

func TestPort_test_agent_watch_rules_arm_and_disarm(t *testing.T) {
	w := newWorld(t)
	asked := arm(record.Record{"metric": "deriv.native_oi_chg_pct", "op": ">", "value": 5, "persist_count": 2})
	asked["text"], asked["expires_in_hours"] = "Wake me if OI jumps", 24
	w.accepted(conditionTool, asked)
	armed := w.rules()[0]
	count, _ := record.Int(record.Map(armed.Expr, "persist"), "count")
	if armed.Origin != eventdom.OriginAnalyst || count != 2 ||
		!armed.ExpiresAt.Equal(testkit.Now().Add(24*time.Hour)) {
		t.Fatalf("%+v", armed)
	}
	w.accepted(conditionTool, disarm(armed.WatchID))
	if got := w.rules()[0].Status; got != rows.WatchCancelled {
		t.Fatal(got)
	}
}

func TestPort_test_agent_rules_are_coalesced_and_capped_per_event(t *testing.T) {
	w := newWorld(t)
	w.accepted(conditionTool, arm(leaf(1)))
	if again := w.accepted(conditionTool, arm(leaf(1))); again["existing"] != true || len(w.rules()) != 1 {
		t.Fatal(again)
	}
	for value := 2; value <= 10; value++ {
		w.accepted(conditionTool, arm(leaf(value)))
	}
	w.refused(tooMany, conditionTool, arm(leaf(99)))
	if len(w.rules()) != 10 {
		t.Fatal(len(w.rules()))
	}
}

func TestPort_test_metric_and_timed_watches_share_deduplication_and_capacity(t *testing.T) {
	w := newWorld(t)
	metric := arm(record.Record{"metric": "event.state", "op": "==", "value": "APPROVED"})
	due := testkit.Now().Add(6 * time.Hour)
	w.accepted(conditionTool, metric)
	for minute := range 9 {
		w.accepted(conditionTool, review(due.Add(time.Duration(minute)*time.Minute), "Confirmed?"))
	}
	for _, known := range []record.Record{metric, review(due, "Confirmed?")} {
		if again := w.accepted(conditionTool, known); again["existing"] != true {
			t.Fatal(again)
		}
	}
	late := review(due.Add(time.Hour), "Confirmed?")
	w.refused(tooMany, conditionTool, late)
	w.accepted(conditionTool, disarm(w.rules()[0].WatchID))
	w.accepted(conditionTool, late)
	active := 0
	for _, watch := range w.rules() {
		if watch.Status == rows.WatchArmed {
			active++
		}
	}
	if active != 10 {
		t.Fatal(active)
	}
}

func TestPort_test_identical_watches_on_different_tokens_are_disarmed_by_cond_id(t *testing.T) {
	for _, selected := range []string{"uniswap:UNI", "cow:COW"} {
		t.Run(selected, func(t *testing.T) {
			w := newWorld(t)
			for _, id := range []string{"uniswap:UNI", "cow:COW"} {
				asked := arm(record.Record{"metric": "dc.class", "op": "==", "value": "HIGH"})
				asked["token_id"] = id
				w.accepted(conditionTool, asked)
			}
			for _, watch := range w.rules() {
				if *watch.TokenID == selected {
					w.accepted(conditionTool, disarm(watch.WatchID))
				}
			}
			for _, watch := range w.rules() {
				if (*watch.TokenID == selected) != (watch.Status == rows.WatchCancelled) {
					t.Fatalf("%+v", watch)
				}
			}
		})
	}
}

func TestRulesOfTheDecisionDoNotCountAndCanBeDisarmed(t *testing.T) {
	w := newWorld(t)
	for value := range 10 {
		w.accepted(conditionTool, arm(leaf(value)))
	}
	w.execute(`UPDATE tank.watches SET origin = 'DECISION' WHERE event_id = $1`, event)
	w.accepted(conditionTool, arm(leaf(1)))
	if len(w.rules()) != 11 {
		t.Fatal(len(w.rules()))
	}
	w.accepted(conditionTool, disarm(w.rules()[0].WatchID))
	if got := w.rules()[0].Status; got != rows.WatchCancelled {
		t.Fatal(got)
	}
}

func TestOnlyArmedRulesCount(t *testing.T) {
	w := newWorld(t)
	for value := range 10 {
		w.accepted(conditionTool, arm(leaf(value)))
	}
	w.execute(`UPDATE tank.watches SET status = 'FIRED', fired_at = $2 WHERE watch_id = $1`, w.rules()[0].WatchID, testkit.Now())
	if again := w.accepted(conditionTool, arm(leaf(0))); again["existing"] != nil || len(w.rules()) != 11 {
		t.Fatal(again)
	}
}

func TestAFiredRuleIsNotDisarmed(t *testing.T) {
	w := newWorld(t)
	w.accepted(conditionTool, arm(leaf(1)))
	id := w.rules()[0].WatchID
	w.execute(`UPDATE tank.watches SET status = 'FIRED', fired_at = $2 WHERE watch_id = $1`, id, testkit.Now())
	answer := w.accepted(conditionTool, disarm(id))
	if answer["accepted"] != false || answer["reason"] != "NOT_ARMED" || answer["status"] != "FIRED" {
		t.Fatal(answer)
	}
	if got := w.rules()[0].Status; got != rows.WatchFired {
		t.Fatal(got)
	}
}

func TestAMilestoneIsNotACondition(t *testing.T) {
	w := newWorld(t)
	w.add(watchOf(rows.WatchMilestone, "CND-M"))
	if result := w.dispatch(conditionTool, disarm("CND-M")); result.Status == rows.ToolOK {
		t.Fatal(result.Text)
	}
	if got := w.watches(rows.WatchMilestone)[0].Status; got != rows.WatchArmed {
		t.Fatal(got)
	}
}

func TestTextWithANulIsStoredAndRecognisedAgain(t *testing.T) {
	w := newWorld(t)
	asked := review(testkit.Now().Add(time.Hour), "Is it\x00 live?")
	w.accepted(conditionTool, asked)
	if again := w.accepted(conditionTool, asked); again["existing"] != true || strings.Contains(w.rules()[0].Text, "\x00") {
		t.Fatal(again)
	}
}

func TestARuleIsRecognisedInTheFormTheDatabaseKeeps(t *testing.T) {
	for name, value := range map[string]any{
		"large": 1e22, "whole": 1e16, "small": 1e-7, "zero": math.Copysign(0, -1), "nul": "a\x00b",
		"list": []any{1e22, "a\x00"}, "object": record.Record{"b\x00": 1},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			asked := arm(record.Record{"metric": "dc.class", "op": "==", "value": value})
			w.accepted(conditionTool, asked)
			if again := w.accepted(conditionTool, asked); again["existing"] != true || len(w.rules()) != 1 {
				t.Fatal(again)
			}
		})
	}
}

func TestANumberThatJSONCannotHoldArrivesAsNullAndMeetsTheLimit(t *testing.T) {
	w := newWorld(t)
	for value := range 10 {
		w.accepted(conditionTool, arm(leaf(value)))
	}
	for _, raw := range []string{"1e999", "-1e999", "NaN"} {
		call := contracts.ToolCall{
			Tool: conditionTool, SessionID: session, CallID: "raw" + raw, CalledAt: w.clock.Now(),
			Raw: json.RawMessage(`{"action":"ARM","token_id":"uniswap:UNI","conditions":[{"metric":"dc.class","op":"==","value":` + raw + `}]}`),
		}
		result, err := w.tools.Dispatch(testkit.Context(t), call, write(call))
		must(t, err)
		if want := "At most 10 agent rules may be ARMED per event; DISARM one first"; result.Reason != want {
			t.Fatalf("%s, want %q", result.Text, want)
		}
	}
	if len(w.rules()) != 10 {
		t.Fatal(len(w.rules()))
	}
}

func TestFiringAndDisarmingAreSerialisedByTheEvent(t *testing.T) {
	for _, fires := range []bool{true, false} {
		w := newWorld(t)
		w.accepted(conditionTool, review(testkit.Now().Add(time.Hour), "Confirmed?"))
		id := w.rules()[0].WatchID
		done := make(chan contracts.ToolResult, 1)
		failed := make(chan error, 1)
		call := w.prepare(conditionTool, disarm(id))
		must(t, w.store.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
			if _, err := eventsdb.Lock(ctx, tx, event); err != nil {
				return err
			}
			go func() {
				result, err := call()
				failed <- err
				done <- result
			}()
			testkit.Eventually(t, time.Minute, w.waiting)
			if !fires {
				return nil
			}
			_, err := eventsdb.Fire(ctx, tx, id, testkit.Now())
			return err
		}))
		must(t, <-failed)
		result, want := <-done, rows.WatchCancelled
		if fires {
			want = rows.WatchFired
		}
		if got := w.rules()[0].Status; got != want || strings.Contains(result.Text, "NOT_ARMED") != fires {
			t.Fatalf("%s %s", got, result.Text)
		}
	}
}

func TestTheSameRuleAskedTwiceAtOnceIsStoredOnce(t *testing.T) {
	w := newWorld(t)
	calls := []func() (contracts.ToolResult, error){
		w.prepare(conditionTool, arm(leaf(1))), w.prepare(conditionTool, arm(leaf(1))),
	}
	texts := together(t, calls)
	existing := 0
	for _, text := range texts {
		if strings.Contains(text, `"existing":true`) {
			existing++
		}
	}
	if existing != 1 || len(w.rules()) != 1 {
		t.Fatalf("%v", texts)
	}
}

func together(t *testing.T, calls []func() (contracts.ToolResult, error)) []string {
	t.Helper()
	results, failures := make([]contracts.ToolResult, len(calls)), make([]error, len(calls))
	finished := make(chan struct{})
	for i, call := range calls {
		go func() {
			defer func() { finished <- struct{}{} }()
			results[i], failures[i] = call()
		}()
	}
	for range calls {
		<-finished
	}
	texts := make([]string, len(calls))
	for i, result := range results {
		must(t, failures[i])
		texts[i] = result.Text
	}
	return texts
}

func TestARuleNeedsNoKnownDirection(t *testing.T) {
	w := newWorld(t)
	leaf := record.Record{"metric": directedMetric, "op": "==", "value": "NOT_REPRICED"}
	w.refused("metric is not evaluated by the watch scheduler; use one of "+strings.Join(undirected(), ", "),
		conditionTool, arm(leaf))
	if rules := w.rules(); len(rules) != 0 {
		t.Fatalf("%+v", rules)
	}
}

func undirected() []string {
	return slices.DeleteFunc(condexpr.SupportedMetrics(), func(m string) bool { return m == directedMetric })
}
