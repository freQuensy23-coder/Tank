//go:build integration

package publish_test

import (
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/eventtools/publish/scenario"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const preliminary = "PRELIMINARY"

func lead(t *testing.T) *scenario.World {
	w := scenario.New(t)
	start := scenario.Start(t)
	event := record.Map(start, "event")
	event["class"], event["certainty"], event["certainty_reason"] = "MATERIAL", "LOW", "Integration is not confirmed"
	event["lifecycle"] = "TRACKED"
	delete(start, "map")
	start["truths"] = []any{}
	w.Build(start)
	return w
}

func early() record.Record {
	args := scenario.Card(preliminary)
	args["unconfirmed"] = "The counterparty has not confirmed adoption."
	return args
}

func offer(w *scenario.World, args record.Record, published bool, reason string) {
	w.T.Helper()
	if shown := w.Accepted("publish_card", args); shown["published"] != published || shown["reason"] != reason {
		w.T.Fatalf("%v, want %s", shown, reason)
	}
}

func deny(w *scenario.World) record.Record {
	w.Wait(2)
	w.AddReading(fatal("OBS-DENIAL"))
	w.ChangeEvent(record.Record{"lifecycle": "INVALIDATED", "certainty": "HIGH"})
	correction := scenario.Card(preliminary)
	correction["why"] = []any{"The partner officially denied any integration."}
	return correction
}

func TestPort_test_preliminary_without_market_analysis_preserves_ordinary_gate(t *testing.T) {
	w := lead(t)
	w.Withheld("FULL", "BELOW_MAJOR")
	offer(w, early(), true, "GENERATED")
	card := w.Cards()[0]
	if card.Class != "MATERIAL" || len(card.TokenIDs) != 0 || len(card.AnalysisIDs) != 0 ||
		len(record.Map(card.Evidence, "decisions")) != 0 {
		t.Fatalf("%+v", card)
	}
	if !strings.HasPrefix(card.Body.Text, "PRELIMINARY · MATERIAL") {
		t.Fatal(card.Body.Text)
	}
	for _, part := range []string{
		"NOT VERIFIED:", "WHY IT MATTERS", "Market analysis pending", "The counterparty has not confirmed adoption.",
	} {
		if !strings.Contains(card.Body.Text, part) {
			t.Fatalf("%s is missing: %s", part, card.Body.Text)
		}
	}
	if strings.Contains(card.Body.Text, "WHAT TO DO") || w.Count("token_analyses") != 0 || w.Count("calls") != 0 {
		t.Fatal(card.Body.Text)
	}
	offer(w, early(), false, "NO_MATERIAL_CHANGE")
	if w.Count("cards") != 1 {
		t.Fatal(w.Cards())
	}
}

func TestPort_test_preliminary_refuses_terminal_and_stale_events(t *testing.T) {
	for _, one := range []struct{ field, value, reason string }{
		{"freshness", "STALE", "STALE"}, {"lifecycle", "INVALIDATED", "TERMINAL_EVENT"},
		{"lifecycle", "CLOSED", "TERMINAL_EVENT"}, {"lifecycle", "MERGED", "TERMINAL_EVENT"},
		{"class", "MAJOR", "PRELIMINARY_REQUIRES_MATERIAL"},
	} {
		t.Run(one.value, func(t *testing.T) {
			w := lead(t)
			w.ChangeEvent(record.Record{one.field: one.value})
			offer(w, early(), false, one.reason)
			if w.Count("cards") != 0 {
				t.Fatal(w.Cards())
			}
		})
	}
}

func TestPreliminaryNeedsEvidence(t *testing.T) {
	w := lead(t)
	w.SQL("UPDATE tank.event_items SET facts = '[]'")
	offer(w, early(), false, "PRELIMINARY_REQUIRES_EVIDENCE")
}

func TestPort_test_preliminary_requires_explanation_and_uncertainty(t *testing.T) {
	w := lead(t)
	for key, value := range map[string]any{"unconfirmed": "", "why": []any{}, "what": " "} {
		args := early()
		args[key] = value
		if result := w.Dispatch("publish_card", args); result.Status != "REFUSED" {
			t.Fatal(key, result)
		}
	}
	missing := early()
	delete(missing, "unconfirmed")
	w.Refused("PRELIMINARY requires what, why and unconfirmed", "publish_card", missing)
	if w.Count("cards") != 0 {
		t.Fatal(w.Cards())
	}
}

func TestPort_test_preliminary_then_full_uses_ordinary_requirements_and_same_thread(t *testing.T) {
	w := lead(t)
	offer(w, early(), true, "GENERATED")
	w.Send()
	w.ChangeEvent(record.Record{"certainty": "MEDIUM", "class": "MAJOR"})
	w.Refused("UPDATE requires a published original", "publish_card", scenario.Card("UPDATE"))
	w.Withheld("FULL", "ANALYSIS_INCOMPLETE")
	w.SetMap(record.Map(scenario.Start(t), "map"))
	w.Withheld("FULL", "ANALYSIS_INCOMPLETE")
	stored(w, scenario.Token, "WAIT", nil)
	w.Published("FULL", "GENERATED")
	if full := w.Cards()[1]; full.Version != 2 {
		t.Fatal(full.Version)
	}
	offer(w, early(), false, "ORDINARY_CARD_EXISTS")
}

func TestPort_test_failed_preliminary_can_be_republished_without_new_evidence(t *testing.T) {
	w := lead(t)
	offer(w, early(), true, "GENERATED")
	w.Fail()
	offer(w, early(), true, "GENERATED")
	if w.Count("cards") != 2 {
		t.Fatal(w.Cards())
	}
}

func TestChangedPreliminaryWaitsForTheInterval(t *testing.T) {
	w := lead(t)
	offer(w, early(), true, "GENERATED")
	w.Send()
	w.Wait(60)
	changed := early()
	changed["what"] = "A second adapter appeared."
	offer(w, changed, true, "QUEUED_RATE_LIMIT")
}

func TestPort_test_denied_preliminary_gets_one_immediate_correction_in_its_thread(t *testing.T) {
	w := lead(t)
	offer(w, early(), true, "GENERATED")
	w.Send()
	correction := deny(w)
	w.Withheld("UPDATE", "BELOW_MAJOR")
	offer(w, correction, true, "GENERATED")
	last := w.Cards()[1]
	if !strings.HasPrefix(last.Body.Text, "PRELIMINARY · DENIED · MATERIAL") || !last.Immediate ||
		last.Evidence["terminal_correction"] != true {
		t.Fatal(last.Body.Text)
	}
	offer(w, correction, false, "TERMINAL_EVENT")
}

func TestPort_test_failed_denial_correction_can_be_republished_once_more(t *testing.T) {
	w := lead(t)
	offer(w, early(), true, "GENERATED")
	correction := deny(w)
	offer(w, correction, true, "GENERATED")
	offer(w, correction, false, "TERMINAL_EVENT")
	w.Fail()
	offer(w, correction, true, "GENERATED")
	last := w.Cards()[2]
	if last.Evidence["terminal_correction"] != true || !strings.HasPrefix(last.Body.Text, "PRELIMINARY · DENIED") {
		t.Fatal(last.Body.Text)
	}
}

func TestPort_test_invalidated_event_without_preliminary_card_refuses_correction(t *testing.T) {
	w := lead(t)
	offer(w, deny(w), false, "TERMINAL_EVENT")
	if w.Count("cards") != 0 {
		t.Fatal(w.Cards())
	}
}
