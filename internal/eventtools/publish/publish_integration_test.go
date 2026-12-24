//go:build integration

package publish_test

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
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func stored(w *scenario.World, token, action string, more record.Record) {
	w.T.Helper()
	decision := record.Record{"token_id": token, "action": action, "grades": record.Record{}, "conditions": []any{}}
	for key, value := range more {
		decision[key] = value
	}
	w.AddStored(record.Record{
		"token": token, "cutoff": timeprec.ISO(w.Clock.Now()), "truth": w.Truths(), "decision": decision,
	})
}

func fatal(id string) record.Record {
	return record.Record{
		"id": id, "item": "ITM-" + id, "source": "S01", "link": "DENIAL", "freshness": "FRESH", "facts": []any{},
		"contradictions": []any{record.Record{"type": "FATAL", "token_id": nil, "description": "The approval is fake " + id}},
	}
}

func statuses(w *scenario.World) []rows.TelegramStatus {
	var found []rows.TelegramStatus
	for _, message := range w.Messages() {
		found = append(found, message.Status)
	}
	return found
}

func ready(t *testing.T) *scenario.World {
	w := scenario.Begin(t)
	w.Decide()
	return w
}

func sent(t *testing.T) *scenario.World {
	w := ready(t)
	w.Published("FULL", "GENERATED")
	w.Send()
	return w
}

func TestCardRowMessageAndResultAreOneTransaction(t *testing.T) {
	for name, broken := range map[string]func(*scenario.World, error){
		"outbox":   func(w *scenario.World, err error) { w.Outbox.Err = err },
		"ops card": func(w *scenario.World, err error) { w.Ops.Err = err },
	} {
		t.Run(name, func(t *testing.T) {
			w := ready(t)
			broken(w, errors.New("lost"))
			before := len(w.Logs.Lines)
			if result := w.Dispatch("publish_card", scenario.Card("FULL")); result.Status != rows.ToolError {
				t.Fatal(result)
			}
			if w.Count("cards") != 0 || w.Count("telegram_messages") != 0 || w.Outbox.Woken != 0 || len(w.Logs.Lines) != before {
				t.Fatal(w.Cards(), w.Messages(), w.Logs.Lines)
			}
			broken(w, nil)
			w.Published("FULL", "GENERATED")
			if w.Count("cards") != 1 || w.Count("telegram_messages") != 1 || w.Outbox.Woken != 1 {
				t.Fatal(w.Cards(), w.Messages())
			}
		})
	}
	t.Run("result", func(t *testing.T) {
		w := ready(t)
		call := w.Call("publish_card", scenario.Card("FULL"))
		lost := errors.New("lost")
		result, err := w.Tools.Dispatch(testkit.Context(t), call, func(
			ctx context.Context, tx store.Tx, r contracts.ToolResult,
		) error {
			if r.Status == rows.ToolOK {
				return lost
			}
			return scenario.Write(call)(ctx, tx, r)
		})
		if err == nil && result.Status == rows.ToolOK || w.Count("cards") != 0 || w.Count("telegram_messages") != 0 ||
			w.Outbox.Woken != 0 {
			t.Fatal(result, err, w.Cards())
		}
	})
}

func TestPublicationIsReportedAfterTheCommit(t *testing.T) {
	w := ready(t)
	w.Published("FULL", "GENERATED")
	w.Withheld("PARTIAL", "FIRST_CARD_ALREADY_GENERATED")
	lines := w.Logs.Lines
	if len(lines) != 2 || lines[0]["disposition"] != "PUBLISHED" || lines[1]["disposition"] != "SUPPRESSED" ||
		lines[1]["reason"] != "FIRST_CARD_ALREADY_GENERATED" || lines[0]["event_id"] != scenario.Event {
		t.Fatal(lines)
	}
	if !slices.Equal(w.Ops.Events, []string{scenario.Event, scenario.Event, scenario.Event}) {
		t.Fatal(w.Ops.Events)
	}
}

func TestTwoPublicationsAtOnceMakeOneCard(t *testing.T) {
	w := ready(t)
	type outcome struct {
		result contracts.ToolResult
		err    error
	}
	done := make(chan outcome, 2)
	for range 2 {
		call := w.Call("publish_card", scenario.Card("FULL"))
		go func() {
			result, err := w.Tools.Dispatch(testkit.Context(t), call, scenario.Write(call))
			done <- outcome{result, err}
		}()
	}
	reasons := []string{}
	for range 2 {
		finished := <-done
		scenario.Must(t, finished.err)
		shown, err := record.DecodeRecord([]byte(finished.result.Text))
		scenario.Must(t, err)
		reasons = append(reasons, record.Str(shown, "reason"))
	}
	slices.Sort(reasons)
	if !slices.Equal(reasons, []string{"GENERATED", "NO_MATERIAL_CHANGE"}) || w.Count("cards") != 1 ||
		w.Count("telegram_messages") != 1 {
		t.Fatal(reasons, w.Cards())
	}
}

func TestExitQueuesBehindAStartThatWaitsForARetry(t *testing.T) {
	w := scenario.Begin(t)
	stored(w, scenario.Token, "WAIT", nil)
	w.Published("FULL", "GENERATED")
	w.Send()
	w.Wait(60)
	stored(w, scenario.Token, "START", record.Record{"entry_ref_price": "10", "invalidation_price": "9"})
	w.Published("UPDATE", "GENERATED")
	w.SQL(`UPDATE tank.telegram_messages SET attempts = 1, next_attempt_at = $1 WHERE card_version = 2`,
		w.Clock.Now().Add(time.Minute))
	w.Wait(10)
	stored(w, scenario.Token, "EXIT", nil)
	w.Published("UPDATE", "GENERATED")
	want := []rows.TelegramStatus{rows.TelegramSent, rows.TelegramPending, rows.TelegramPending}
	if got := statuses(w); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	last := w.Cards()[2]
	if !last.Immediate || record.Path(last.Evidence, "gate", "compared_version") == nil ||
		record.Path(last.Evidence, "decisions", scenario.Token, "action") != "EXIT" {
		t.Fatal(last.Evidence["gate"])
	}
	if start := record.Map(record.Map(w.Cards()[1].Evidence, "decisions"), scenario.Token); start["entry_price"] != "10" ||
		start["invalidation_price"] != "9" || start["actionable"] != true {
		t.Fatal(start)
	}
}

func TestConfirmedMilestoneIsToldOnce(t *testing.T) {
	w := sent(t)
	w.Wait(3600)
	w.Withheld("UPDATE", "NO_MATERIAL_CHANGE")
	w.ConfirmMilestone()
	w.Published("UPDATE", "GENERATED")
	if ids := record.Strings(w.Cards()[1].Evidence, "milestone_watch_ids"); len(ids) != 1 {
		t.Fatal(ids)
	}
	w.Send()
	w.Wait(3600)
	w.Withheld("UPDATE", "NO_MATERIAL_CHANGE")
}

func TestPort_test_real_expiry_to_update_delivery_never_reopens_call(t *testing.T) {
	w := scenario.Begin(t)
	w.OpenCall(testkit.Now())
	w.Decide()
	w.Published("FULL", "GENERATED")
	w.Send()
	w.Wait(3600)
	w.Expire(scenario.Token)
	w.Wait(1)
	if ended := w.Decide(); ended["tracking_ended"] != true {
		t.Fatal(ended)
	}
	w.Published("UPDATE", "GENERATED")
	last := w.Cards()[1]
	if ids := record.Strings(last.Evidence, "expired_call_ids"); !slices.Equal(ids, []string{"CAL-1"}) {
		t.Fatal(ids)
	}
	frozen := record.Map(record.Map(last.Evidence, "decisions"), scenario.Token)
	if frozen["tracking_ended"] != true || frozen["actionable"] != false {
		t.Fatal(frozen)
	}
	w.Send()
	var open int
	scenario.Must(t, w.Admin.QueryRow(testkit.Context(t), "SELECT count(*) FROM tank.calls WHERE closed_at IS NULL").Scan(&open))
	if open != 0 {
		t.Fatal(open)
	}
	w.Wait(3600)
	w.Withheld("UPDATE", "NO_MATERIAL_CHANGE")
}

func TestPort_test_material_update_is_queued_once_and_delivered_after_window(t *testing.T) {
	w := sent(t)
	delivered := w.Clock.Now()
	w.Wait(60)
	w.ChangeEvent(record.Record{"event_state": "LIVE"})
	w.Published("UPDATE", "QUEUED_RATE_LIMIT")
	due := w.Messages()[1].NextAttemptAt
	if !due.Equal(delivered.Add(15*time.Minute)) || w.Cards()[1].Immediate {
		t.Fatal(due)
	}
	w.Wait(30)
	w.Published("UPDATE", "IDENTICAL_PENDING")
	if w.Count("cards") != 2 || w.Count("telegram_messages") != 2 {
		t.Fatal(w.Cards())
	}
	changed := scenario.Card("UPDATE")
	changed["what"] = "World is live."
	if shown := w.Accepted("publish_card", changed); shown["reason"] != "QUEUED_RATE_LIMIT" {
		t.Fatal(shown)
	}
	want := []rows.TelegramStatus{rows.TelegramSent, rows.TelegramSuperseded, rows.TelegramPending}
	if got := statuses(w); !slices.Equal(got, want) || !w.Messages()[2].NextAttemptAt.Equal(due) {
		t.Fatal(got)
	}
	w.Send()
	w.Wait(3600)
	w.Withheld("UPDATE", "NO_MATERIAL_CHANGE")
}

func TestPort_test_structural_shock_completion_is_sent_at_once_and_later_updates_wait(t *testing.T) {
	for _, kind := range []string{"FULL", "UPDATE"} {
		t.Run(kind, func(t *testing.T) {
			w := scenario.Begin(t)
			w.ChangeEvent(record.Record{"class": "STRUCTURAL_SHOCK", "event_state": "ANNOUNCED"})
			w.Published("PARTIAL", "GENERATED")
			w.Send()
			w.Wait(60)
			w.ChangeEvent(record.Record{"event_state": "APPROVED"})
			stored(w, scenario.Token, "WAIT", nil)
			w.Published(kind, "GENERATED")
			if completed := w.Cards()[1]; !completed.Immediate || string(completed.Kind) != kind {
				t.Fatal(completed)
			}
			w.Send()
			w.Wait(60)
			w.ChangeEvent(record.Record{"event_state": "LIVE"})
			w.Published("UPDATE", "QUEUED_RATE_LIMIT")
		})
	}
}

func TestPort_test_structural_assessment_requires_agent_partial_without_parallel_publisher(t *testing.T) {
	w := scenario.Begin(t)
	w.Refused("PARTIAL requires STRUCTURAL_SHOCK", "publish_card", scenario.Card("PARTIAL"))
	w.ChangeEvent(record.Record{"class": "STRUCTURAL_SHOCK"})
	if w.Count("cards") != 0 {
		t.Fatal(w.Cards())
	}
	w.Published("PARTIAL", "GENERATED")
	w.Withheld("PARTIAL", "FIRST_CARD_ALREADY_GENERATED")
	if shown := w.Cards()[0]; len(shown.TokenIDs) != 0 {
		t.Fatal(shown.TokenIDs)
	}
}

func TestPort_test_terminal_event_cannot_publish_new_card(t *testing.T) {
	w := ready(t)
	w.ChangeEvent(record.Record{"lifecycle": "CLOSED"})
	w.Withheld("FULL", "TERMINAL_EVENT")
	w.ChangeEvent(record.Record{"lifecycle": "MERGED"})
	w.Withheld("FULL", "TERMINAL_EVENT")
	w.Withheld("PRELIMINARY", "TERMINAL_EVENT")
}

func TestPort_test_persistent_fatal_and_exit_publish_delivery_repeat_is_silent(t *testing.T) {
	w := scenario.Begin(t)
	w.OpenCall(testkit.Now())
	w.Decide()
	w.Published("FULL", "GENERATED")
	w.Send()
	w.Wait(60)
	w.AddReading(fatal("OBS-FATAL1"))
	if exit := w.Decide(); exit["action"] != "EXIT" {
		t.Fatal(exit)
	}
	w.Published("UPDATE", "GENERATED")
	if last := w.Cards()[1]; !last.Immediate || last.Evidence["terminal_correction"] != nil &&
		last.Evidence["terminal_correction"] != false {
		t.Fatal(last.Evidence["terminal_correction"])
	}
	w.Send()
	w.Wait(3600)
	w.Withheld("UPDATE", "NO_MATERIAL_CHANGE")
	w.AddReading(fatal("OBS-FATAL2"))
	w.Published("UPDATE", "GENERATED")
}

func TestPort_test_full_requires_entire_analysis_then_pins_diverse_three_tokens(t *testing.T) {
	w := scenario.New(t)
	start := scenario.Start(t)
	mapped := record.Map(start, "map")
	pattern := mapped["edges"].([]any)[0].(record.Record)
	tokens, edges := []any{}, []any{}
	for i, name := range []string{
		"world:WLD", "ethereum:ETH", "solana:SOL", "uniswap:UNI", "aave:AAVE", "chainlink:LINK", "arbitrum:ARB",
	} {
		edge := record.CloneRecord(pattern)
		edge["edge_id"], edge["token_id"], edge["exposure_score"] = "EDG-"+name, name, 10-i
		edge["role"] = []string{"PRIMARY", "PRIMARY", "PRIMARY", "SECONDARY", "SECONDARY", "SECONDARY", "LOSER"}[i]
		tokens, edges = append(tokens, name), append(edges, edge)
	}
	mapped["edges"], mapped["analysis_set"], mapped["least_repriced_edge"] = edges, tokens, "EDG-aave:AAVE"
	start["truths"] = []any{}
	w.Build(start)
	for _, token := range tokens[:6] {
		stored(w, token.(string), "WAIT", nil)
	}
	w.Withheld("FULL", "ANALYSIS_INCOMPLETE")
	w.AddTruth("arbitrum:ARB", w.Clock.Now(), w.Truths())
	w.Withheld("FULL", "ANALYSIS_INCOMPLETE")
	stored(w, "arbitrum:ARB", "WAIT", nil)
	w.Published("FULL", "GENERATED")
	pinned := []string{"world:WLD", "aave:AAVE", "uniswap:UNI"}
	first := w.Cards()[0]
	if !slices.Equal(first.TokenIDs, pinned) || len(record.Map(first.Evidence, "decisions")) != 3 || len(first.AnalysisIDs) != 7 {
		t.Fatal(first.TokenIDs, first.AnalysisIDs)
	}
	w.Send()
	w.Wait(3600)
	next := record.CloneRecord(mapped)
	next["analysis_set"], next["edges"], next["least_repriced_edge"] = []any{"ethereum:ETH"}, []any{edges[1]}, nil
	w.SetMap(next)
	w.ChangeEvent(record.Record{"event_state": "LIVE"})
	w.Published("UPDATE", "GENERATED")
	if last := w.Cards()[1]; !slices.Equal(last.TokenIDs, pinned) {
		t.Fatal(last.TokenIDs)
	}
}

func TestPort_test_full_card_blocks_only_analysis_tokens_with_decisions(t *testing.T) {
	w := scenario.New(t)
	start := scenario.Start(t)
	mapped := record.Map(start, "map")
	other := record.CloneRecord(mapped["edges"].([]any)[0].(record.Record))
	other["edge_id"], other["token_id"], other["exposure_score"] = "EDG-eth", "ethereum:ETH", 10
	mapped["edges"] = append(mapped["edges"].([]any), other)
	w.Build(start)
	w.Decide()
	w.Published("FULL", "GENERATED")
	if shown := w.Cards()[0]; !slices.Equal(shown.TokenIDs, []string{scenario.Token}) ||
		len(record.List(record.Map(shown.Evidence, "beneficiaries"), "edges")) != 2 {
		t.Fatal(shown.TokenIDs)
	}
}

func TestPort_test_old_trigger_updates_stage_but_does_not_publish_or_resurface_on_timer(t *testing.T) {
	w := sent(t)
	w.Wait(3600)
	old := record.List(scenario.Start(t), "readings")[0].(record.Record)
	old["id"], old["item"], old["link"], old["freshness"] = "OBS-OLD", "ITM-OLD", "STATE_UPDATE", "STALE"
	old["facts"].([]any)[0].(record.Record)["state_claim"] = "LIVE"
	w.AddReading(old)
	w.ChangeEvent(record.Record{"event_state": "LIVE"})
	shown := w.Accepted("publish_card", scenario.Card("UPDATE"), string(contracts.ItemAdded), "ITM-OLD")
	if shown["published"] != false || shown["reason"] != "STALE_STATE_CHANGE" {
		t.Fatal(shown)
	}
	timer := w.Accepted("publish_card", scenario.Card("UPDATE"), "WATCH")
	if timer["published"] != false || timer["reason"] != "NO_MATERIAL_CHANGE" || w.Count("cards") != 1 {
		t.Fatal(timer)
	}
}

func TestCardArgumentsAreChecked(t *testing.T) {
	w := ready(t)
	w.Refused("UPDATE requires a published original", "publish_card", scenario.Card("UPDATE"))
	one := scenario.Card("FULL")
	one["why"] = []any{"Fees rise"}
	w.Refused("FULL/UPDATE require 2–3 WHY bullets", "publish_card", one)
	if w.Count("cards") != 0 || w.Count("telegram_messages") != 0 {
		t.Fatal(w.Cards())
	}
}

func TestFirstCardIsWithheld(t *testing.T) {
	for reason, change := range map[string]record.Record{
		"BELOW_MAJOR": {"class": "MATERIAL"}, "LOW_CERTAINTY": {"certainty": "LOW"}, "STALE": {"freshness": "STALE"},
		"INVALIDATED": {"lifecycle": "INVALIDATED"},
	} {
		t.Run(reason, func(t *testing.T) {
			w := ready(t)
			w.ChangeEvent(change)
			w.Withheld("FULL", reason)
		})
	}
}

func TestDeniedEventGetsATerminalCorrection(t *testing.T) {
	w := sent(t)
	w.Wait(60)
	w.AddReading(fatal("OBS-FATAL1"))
	w.ChangeEvent(record.Record{"lifecycle": "INVALIDATED"})
	w.Published("UPDATE", "GENERATED")
	if last := w.Cards()[1]; last.Evidence["terminal_correction"] != true || !last.Immediate {
		t.Fatal(last.Evidence["terminal_correction"])
	}
}

func TestCardFreezesWhatItSaid(t *testing.T) {
	w := ready(t)
	args := scenario.Card("FULL")
	w.Accepted("publish_card", args, string(contracts.NewItem), "ITM-00000000000000000000000001")
	w.ChangeEvent(record.Record{"statement": "Changed later", "event_state": "LIVE"})
	card, message := w.Cards()[0], w.Messages()[0]
	event, gate := record.Map(card.Evidence, "event"), record.Map(card.Evidence, "gate")
	if event["statement"] != "World opens access" || event["event_state"] != "APPROVED" || gate["reason"] != "INITIAL" ||
		event["public_precision"] != "EXACT" ||
		gate["trigger_item_id"] != "ITM-00000000000000000000000001" || gate["trigger_freshness"] != "FRESH" ||
		gate["compared_version"] != nil || record.Path(card.Evidence, "inputs", "what") != args["what"] {
		t.Fatal(event, gate)
	}
	if card.Version != 1 || *card.SessionID != scenario.Session || *card.Model != "model" || *card.PromptVersion != "prompt" ||
		card.Build != w.Gen.CodeVersion() || len(card.Reviews) != 0 || !slices.Equal(card.AnalysisIDs, []string{"MTA-1"}) {
		t.Fatalf("%+v", card)
	}
	if message.DedupKey != rows.TelegramKeyCard(scenario.Event, 1) || message.ChatID != scenario.AlertsChat ||
		message.Kind != rows.TelegramCard || !message.NextAttemptAt.Equal(w.Clock.Now()) {
		t.Fatalf("%+v", message)
	}
}

func TestMilestoneOutcomeIsNotAClaimOfTheCard(t *testing.T) {
	w := ready(t)
	w.AddReading(record.Record{
		"id": "OBS-OUTCOME", "item": "ITM-OUTCOME", "source": "S01", "link": "STATE_UPDATE", "freshness": "FRESH",
		"contradictions": []any{}, "facts": []any{record.Record{
			"type": "MILESTONE", "subject": "Vote", "predicate": "milestone_outcome", "object": "CONFIRMED", "quote": "The vote passed",
			"directionality": "NEUTRAL", "evidence_class": "PRIMARY", "verified": true,
			"milestone_id": "CND-VOTE",
		}},
	})
	w.Published("FULL", "GENERATED")
	if facts := record.List(w.Cards()[0].Evidence, "facts"); len(facts) != 1 {
		t.Fatal(facts)
	}
}
