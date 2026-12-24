//go:build integration

package compute_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/publish/scenario"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func watches(w *scenario.World) map[string]rows.Watch {
	w.T.Helper()
	snapshot, err := eventsdb.Load(testkit.Context(w.T), w.Store, scenario.Event)
	scenario.Must(w.T, err)
	found := map[string]rows.Watch{}
	for _, watch := range snapshot.Watches {
		found[watch.WatchID] = watch
	}
	return found
}

func armed(w *scenario.World, role string) rows.Watch {
	w.T.Helper()
	for _, watch := range watches(w) {
		if watch.Status == rows.WatchArmed && watch.Role != nil && *watch.Role == role {
			return watch
		}
	}
	w.T.Fatalf("no armed %s", role)
	return rows.Watch{}
}

func newest(w *scenario.World) rows.Analysis {
	w.T.Helper()
	found, err := eventsdb.NewestDecision(testkit.Context(w.T), w.Store, scenario.Event, scenario.Token)
	scenario.Must(w.T, err)
	return *found
}

func call(w *scenario.World) contracts.ToolCall {
	return w.Call("get_decision", record.Record{"token_id": scenario.Token})
}

func behindLock(w *scenario.World, dispatched contracts.ToolCall, change func()) contracts.ToolResult {
	w.T.Helper()
	type outcome struct {
		result contracts.ToolResult
		err    error
	}
	done := make(chan outcome, 1)
	ctx := testkit.Context(w.T)
	w.InTx(func(txCtx context.Context, tx store.Tx) error {
		if _, err := eventsdb.Lock(txCtx, tx, scenario.Event); err != nil {
			return err
		}
		go func() {
			result, err := w.Tools.Dispatch(ctx, dispatched, scenario.Write(dispatched))
			done <- outcome{result, err}
		}()
		testkit.Eventually(w.T, 10*time.Second, w.Waiting)
		change()
		return nil
	})
	finished := <-done
	scenario.Must(w.T, finished.err)
	return finished.result
}

func TestPort_test_real_decision_condition_reuse_expiry_and_consumption(t *testing.T) {
	w := scenario.Begin(t)
	w.OpenCall(testkit.Now())
	if first := w.Decide(); first["action"] != "HOLD" {
		t.Fatal(first)
	}
	upgrade, before := armed(w, "UPGRADE"), watches(w)
	w.Decide()
	if after := watches(w); len(after) != len(before) || armed(w, "UPGRADE").WatchID != upgrade.WatchID {
		t.Fatalf("%d watches became %d", len(before), len(after))
	}
	w.Fire(scenario.Token, "UPGRADE")
	if fired := w.Decide(); fired["action"] != "ADD" {
		t.Fatal(fired)
	}
	if used := watches(w)[upgrade.WatchID]; used.ConsumedAt == nil || used.Status != rows.WatchFired {
		t.Fatalf("%+v", used)
	}
	if again := w.Decide(); again["action"] != "HOLD" {
		t.Fatal(again)
	}
	next := armed(w, "UPGRADE")
	if next.WatchID == upgrade.WatchID || !next.NeedsClear || len(watches(w)) != len(before)+1 {
		t.Fatalf("%+v", next)
	}
	if kept := armed(w, "DOWNGRADE"); kept.NeedsClear {
		t.Fatalf("%+v", kept)
	}
	w.Fire(scenario.Token, "UPGRADE")
	if second := w.Decide(); second["action"] != "ADD" {
		t.Fatal(second)
	}
}

func TestPort_test_start_condition_is_rearmed_for_the_open_call(t *testing.T) {
	w := scenario.New(t)
	start := scenario.Start(t)
	truth := record.Map(record.List(start, "truths")[0].(record.Record), "truth")
	truth["move_class"], truth["data_confidence"] = "ORGANIC_MIXED", record.Record{"class": "MEDIUM"}
	w.Build(start)
	if watching := w.Decide(); watching["action"] != "WATCH_TO_START" {
		t.Fatal(watching)
	}
	upgrade := armed(w, "UPGRADE")
	w.Fire(scenario.Token, "UPGRADE")
	truth["data_confidence"] = record.Record{"class": "HIGH"}
	w.AddTruth(scenario.Token, testkit.Now(), truth)
	if started := w.Decide(); started["action"] != "START" {
		t.Fatal(started)
	}
	w.OpenCall(testkit.Now())
	if held := w.Decide(); held["action"] != "HOLD" {
		t.Fatal(held)
	}
	if next := armed(w, "UPGRADE"); next.WatchID == upgrade.WatchID || !record.Equal(next.Expr, upgrade.Expr) {
		t.Fatalf("%+v", next)
	}
}

func TestDecisionIsStoredOnTheCalculationItRead(t *testing.T) {
	w := scenario.Begin(t)
	var later rows.Analysis
	behindLock(w, call(w), func() {
		truth := w.Truths()
		truth["data_confidence"] = record.Record{"class": "LOW"}
		later = w.AddTruth(scenario.Token, testkit.Now(), truth)
	})
	stored := newest(w)
	if stored.AnalysisID != later.AnalysisID || record.Str(stored.Decision, "mta_id") != later.AnalysisID ||
		*stored.Action != record.Str(stored.Decision, "action") || *stored.Action == "START" {
		t.Fatalf("%s %+v", later.AnalysisID, stored.Decision)
	}
	first, err := eventsdb.Analysis(testkit.Context(t), w.Store, "MTA-1")
	scenario.Must(t, err)
	if first.Decision != nil {
		t.Fatal(first.Decision)
	}
	if record.Path(stored.Decision, "provenance", "session_id") != scenario.Session ||
		record.Path(stored.Decision, "provenance", "build") != w.Gen.CodeVersion() {
		t.Fatal(stored.Decision["provenance"])
	}
}

func TestConditionFiredWhileWaitingForTheLockIsLeftForTheNextDecision(t *testing.T) {
	w := scenario.Begin(t)
	w.OpenCall(testkit.Now())
	w.Decide()
	upgrade := armed(w, "UPGRADE")
	result := behindLock(w, call(w), func() { w.Fire(scenario.Token, "UPGRADE") })
	if result.Status != rows.ToolOK || newest(w).Action == nil || *newest(w).Action != "HOLD" {
		t.Fatal(result.Text)
	}
	if left := watches(w)[upgrade.WatchID]; left.ConsumedAt != nil {
		t.Fatalf("%+v", left)
	}
	if next := w.Decide(); next["action"] != "ADD" {
		t.Fatal(next)
	}
}

func TestDecisionAfterAnExpiredCallIsTheNewestEvenOnOlderNumbers(t *testing.T) {
	w := scenario.Begin(t)
	w.OpenCall(testkit.Now())
	w.Decide()
	w.Expire(scenario.Token)
	w.Wait(1)
	if ended := w.Decide(); ended["actionable"] != false || ended["tracking_ended"] != true {
		t.Fatal(ended)
	}
	frozen := newest(w)
	if ids := record.Strings(frozen.Decision, "expired_call_ids"); len(ids) != 1 || ids[0] != "CAL-1" ||
		frozen.Decision["previous_decision_id"] == nil {
		t.Fatal(frozen.Decision)
	}
	for id, watch := range watches(w) {
		if watch.Status == rows.WatchArmed {
			t.Fatalf("%s stays armed", id)
		}
	}
	w.Wait(1)
	reading := record.List(scenario.Start(t), "readings")[0].(record.Record)
	reading["id"], reading["item"], reading["link"] = "OBS-2", "ITM-2", "STATE_UPDATE"
	w.AddReading(reading)
	if next := w.Decide(); next["action"] != "START" || next["tracking_ended"] != nil {
		t.Fatal(next)
	}
	if stored := newest(w); stored.Decision["tracking_ended"] != nil {
		t.Fatal(stored.Decision)
	}
}

func TestFailedDecisionChangesNothing(t *testing.T) {
	w := scenario.Begin(t)
	w.OpenCall(testkit.Now())
	w.Decide()
	before, upgrade := newest(w), armed(w, "UPGRADE")
	w.Fire(scenario.Token, "UPGRADE")
	w.Ops.Err = errors.New("lost")
	if result := w.Dispatch("get_decision", record.Record{"token_id": scenario.Token}); result.Status != rows.ToolError {
		t.Fatal(result)
	}
	if after := newest(w); after.Decision["dec_id"] != before.Decision["dec_id"] ||
		watches(w)[upgrade.WatchID].ConsumedAt != nil {
		t.Fatal(after.Decision)
	}
}

func TestRefreshFailureStopsTheDecision(t *testing.T) {
	w := scenario.Begin(t)
	w.OpenCall(testkit.Now())
	w.Decide()
	w.Wait(120)
	w.Fire(scenario.Token, "UPGRADE")
	w.Truth.Err = errors.New("ClickHouse is away")
	if result := w.Dispatch("get_decision", record.Record{"token_id": scenario.Token}); result.Status != rows.ToolError {
		t.Fatal(result)
	}
	w.Truth.Err, w.Market.Err = nil, errors.New("no targets")
	if result := w.Dispatch("get_decision", record.Record{"token_id": scenario.Token}); result.Status != rows.ToolError {
		t.Fatal(result)
	}
	if upgrades := newest(w); *upgrades.Action != "HOLD" || w.Count("token_analyses") != 1 {
		t.Fatal(upgrades)
	}
}

func TestAnalystConditionsSurviveADecision(t *testing.T) {
	w := scenario.Begin(t)
	token := scenario.Token
	w.InTx(func(ctx context.Context, tx store.Tx) error {
		return eventsdb.AddWatch(ctx, tx, rows.Watch{
			WatchID: "CND-OWN", EventID: scenario.Event, TokenID: &token, Kind: rows.WatchMetric, Origin: "ANALYST",
			Text: "Own rule", Expr: record.Record{"metric": "event.state", "op": "==", "value": "LIVE"},
			Status: rows.WatchArmed, ExpiresAt: testkit.Now().Add(time.Hour), CreatedAt: testkit.Now(),
		})
	})
	w.Decide()
	if own := watches(w)["CND-OWN"]; own.Status != rows.WatchArmed {
		t.Fatalf("%+v", own)
	}
}

func TestPort_test_numeric_map_version_ten_removes_old_token(t *testing.T) {
	w := scenario.New(t)
	start := scenario.Start(t)
	mapped := record.Map(start, "map")
	mapped["analysis_set"] = []any{}
	mapped["edges"].([]any)[0].(record.Record)["current"] = false
	w.Build(start)
	w.Refused("Decision for 'World (WLD) · world:WLD' requires a current-map beneficiary edge and Market Truth "+
		"(no edge); use a registry token_id from the analysis set: []",
		"get_decision", record.Record{"token_id": scenario.Token})
	w.Refused("token_ids outside analysis set", "get_market_truth", record.Record{"token_ids": []any{scenario.Token}})
}

func TestPort_test_assessment_tools_before_set_assessment_name_missing_step(t *testing.T) {
	w := scenario.New(t)
	w.Refused("get_decision needs set_assessment for this event first",
		"get_decision", record.Record{"token_id": scenario.Token})
	w.Refused("get_market_truth needs set_assessment for this event first",
		"get_market_truth", record.Record{"token_ids": []any{scenario.Token}})
	w.Refused("publish_card needs set_assessment for this event first", "publish_card", scenario.Card("FULL"))
}

func TestEveryUntoldExpiredCallIsNamed(t *testing.T) {
	w := scenario.Begin(t)
	w.OpenCall(testkit.Now())
	w.Decide()
	w.Expire(scenario.Token)
	w.Wait(60)
	w.AddCall(record.Record{
		"call_id": "CAL-2", "token_id": scenario.Token, "opened_at": w.Clock.Now().Format(time.RFC3339),
		"entry_ref_price": "10", "invalidation_price": "9",
	})
	w.Wait(60)
	w.Expire(scenario.Token)
	w.Wait(1)
	if ended := w.Decide(); ended["tracking_ended"] != true {
		t.Fatal(ended)
	}
	ids := record.Strings(newest(w).Decision, "expired_call_ids")
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"CAL-1", "CAL-2"}) {
		t.Fatal(ids)
	}
}

func TestPort_test_condition_refresh_keeps_the_current_minute(t *testing.T) {
	w := scenario.Begin(t)
	w.OpenCall(testkit.Now())
	w.Decide()
	early := call(w)
	w.Wait(20*60 + 30)
	w.Fire(scenario.Token, "UPGRADE")
	w.Wait(60)
	result, err := w.Tools.Dispatch(testkit.Context(t), early, scenario.Write(early))
	scenario.Must(t, err)
	if want := testkit.Now().Add(21 * time.Minute); result.Status != rows.ToolOK || len(w.Truth.Cutoffs) != 1 ||
		!w.Truth.Cutoffs[0].Equal(want) {
		t.Fatal(result.Text, w.Truth.Cutoffs)
	}
}

func TestPort_test_condition_firing_during_refresh_wait_is_deferred_until_its_own_refresh(t *testing.T) {
	w := scenario.Begin(t)
	w.OpenCall(testkit.Now())
	w.Decide()
	upgrade, downgrade := armed(w, "UPGRADE"), armed(w, "DOWNGRADE")
	w.Wait(120)
	w.Fire(scenario.Token, "UPGRADE")
	w.Wait(90)
	w.Truth.Before = func() { w.Fire(scenario.Token, "DOWNGRADE") }
	w.Decide()
	after := watches(w)
	if after[upgrade.WatchID].ConsumedAt == nil || after[downgrade.WatchID].ConsumedAt != nil {
		t.Fatalf("%+v %+v", after[upgrade.WatchID], after[downgrade.WatchID])
	}
	w.Truth.Before = nil
	w.Wait(60)
	w.Decide()
	if watches(w)[downgrade.WatchID].ConsumedAt == nil || len(w.Truth.Cutoffs) != 2 {
		t.Fatalf("%+v %v", watches(w)[downgrade.WatchID], w.Truth.Cutoffs)
	}
}

func TestPort_test_event_only_risk_watch_never_waits_for_market_refresh(t *testing.T) {
	for _, one := range []struct {
		role, metric string
		value        any
		action       string
	}{
		{"INVALIDATION", "event.contradiction_fatal", true, "EXIT"}, {"DOWNGRADE", "milestone.outcome", "FAILED", "REDUCE"},
	} {
		t.Run(one.role, func(t *testing.T) {
			w := scenario.Begin(t)
			w.OpenCall(testkit.Now())
			w.Wait(120)
			token, now := scenario.Token, w.Clock.Now()
			w.InTx(func(ctx context.Context, tx store.Tx) error {
				return eventsdb.AddWatch(ctx, tx, rows.Watch{
					WatchID: "CND-RISK", EventID: scenario.Event, TokenID: &token, Kind: rows.WatchMetric, Origin: "DECISION",
					Role: &one.role, Text: "Risk", Expr: record.Record{"metric": one.metric, "op": "==", "value": one.value},
					Status: rows.WatchFired, FiredAt: &now, ExpiresAt: now.Add(time.Hour), CreatedAt: now,
				})
			})
			w.Truth.Err = errors.New("ClickHouse is away")
			if shown := w.Decide(); shown["action"] != one.action {
				t.Fatal(shown["action"])
			}
			if len(w.Truth.Cutoffs) != 0 || len(w.Market.Captured) != 0 || watches(w)["CND-RISK"].ConsumedAt == nil {
				t.Fatal(w.Truth.Cutoffs, w.Market.Captured)
			}
		})
	}
}
