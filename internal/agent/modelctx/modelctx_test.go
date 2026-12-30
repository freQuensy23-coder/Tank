package modelctx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/toolargs"
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func build(t testing.TB) *Context {
	t.Helper()
	current := testkit.Generation(t)
	const contract = "skills/tank-event-analyst/tools.json"
	tools, err := current.Bytes(contract)
	must(t, err)
	files := map[string][]byte{contract: tools}
	for _, name := range []string{"registry.yaml", "sources.yaml"} {
		raw, err := os.ReadFile(filepath.Join("../../toolargs/testdata/config", name))
		must(t, err)
		files[name] = raw
	}
	gen, err := config.NewTestGeneration(current.Settings(), files, "test", "test")
	must(t, err)
	names, err := identity.New(identity.Deps{Gen: gen})
	must(t, err)
	declared, err := toolargs.New(toolargs.Deps{Gen: gen, Identity: names})
	must(t, err)
	c, err := New(Deps{Gen: gen, ToolContract: declared})
	must(t, err)
	return c
}

func reminded(t *testing.T, message record.Record, refused ...string) string {
	t.Helper()
	message["reminder"], message["reminder_limit"] = "1", "20"
	text, err := build(t).reminderText(message, refused)
	must(t, err)
	for _, gone := range []string{
		"record_event", "add_observation", "set_assessment", "set_beneficiaries", "get_decision", "publish_card",
	} {
		if strings.Contains(text, gone) {
			t.Errorf("the reminder names %s", gone)
		}
	}
	return text
}

func TestAReminderAsksForOneReport(t *testing.T) {
	text := reminded(t, record.Record{"reminded_kind": "NEW_ITEM"}, "- report_event: $.sources[0].quote")
	for _, part := range []string{
		"TASK NOT COMPLETE (reminder 1 of 20", "ended without report_event", "same_as", "Do not start new research",
		`report_event arguments: {"outcome": "EVENT"`, `"class": "<SHOCK|MAJOR|MATERIAL|LOW>"`, `"no_event_reason": "<one sentence>"`,
		"- report_event: $.sources[0].quote", `"lead": "<one concrete thing to dig into, or null>"`, `"not_confirmed": "<`, `"public_at": {"value": "<`,
		`"stage": "<`, "A MATERIAL event gets a card only with `lead`",
	} {
		if !strings.Contains(text, part) {
			t.Errorf("the reminder lacks %s in %s", part, text)
		}
	}
	if strings.Contains(text, "relation") {
		t.Error("a new source has no relation")
	}
	text = reminded(t, record.Record{"reminded_kind": "ITEM_ADDED"})
	if !strings.Contains(text, `"relation": "<NEW_FACT|SAME_FACT|CONTRADICTION|DENIAL|MILESTONE_RESOLVED>"`) || strings.Contains(text, "same_as") {
		t.Error(text)
	}
}

func TestAnEventWithoutAClassIsRemindedOfTheReport(t *testing.T) {
	text := reminded(t, record.Record{"missing": "ASSESSMENT", "event_id": "EVT-1"}, "- merge_into: refused")
	for _, part := range []string{
		"Event EVT-1 of this session has no class", `"relation": "SAME_FACT"`, "merge_into arguments", "- merge_into: refused",
		`"lead": "<one concrete thing to dig into, or null>"`, "A MATERIAL event gets a card only with `lead`",
	} {
		if !strings.Contains(text, part) {
			t.Errorf("the reminder lacks %s in %s", part, text)
		}
	}
}

func TestTheResearchTextAsksForAReportInTime(t *testing.T) {
	text := researchText(30, 25, false, false)
	lines := strings.Split(text, "\n")
	if len(lines) != 14 ||
		!strings.HasPrefix(lines[0], "RESEARCH. The first card of this event was delivered to the reader at message.card_sent_at") {
		t.Fatalf("%d lines: %s", len(lines), text)
	}
	for i, letter := range []string{"(a) ", "(b) ", "(c) ", "(d) ", "(e) ", "(f) ", "(g) "} {
		if !strings.HasPrefix(lines[2+i], letter) {
			t.Errorf("line %d is %q", 2+i, lines[2+i])
		}
	}
	for _, part := range []string{
		"within about 30 minutes prepare the most detailed, verified report", "an investor can make a weighed decision",
		"Dig up everything", "Keep every answer short and to the point",
		"First write your own list of the questions an expert", "primary sources of BOTH sides",
		"If the counterparty is silent, say so, and say what its silence means",
		"market cap, revenue, volume or supply? Show the calculation", "say exactly which input is missing",
		"By what mechanism does it reach the token and its holders", "Who else wins or loses?", "competitors, execution venues", "who traded before the news",
		"What is still unknown, and how and when will it be resolved", "A plain verdict: is this important or not, and why",
		"When fetch_page fails or returns only navigation, go on another way: web_fetch, then the browser",
		"A failed page is no reason to publish early while time remains",
		"Publish the report with publish_research",
		"no later than 25 minutes after this turn started, by turn.publish_by, even if the work is not complete",
		"name in not_verified what you could not check", "Tank ends this turn 30 minutes after it started, at turn.ends_at",
		"this turn started at turn.started_at", "begin with what changed since the card",
		"read the clock with `date -u` in the sandbox before every long step and compare it with turn.publish_by",
		"Tank also ends this turn early when a more urgent input of this event arrives",
		"the research then continues in a later turn, unless the report is already published",
		"Tank Alerts gets one short message from it", "The full report goes to Tank Ops", "Judge the level of the event anew", "say so plainly in card_was_wrong",
		"your recommendation for the investor in your own words",
		"set_wake_schedule", "set_watch_condition", "check every 30 minutes", "plus a price condition on the token",
		"send post_finding only when there is a new fact that changes the verdict or the recommendation", "switch the schedule off as soon as watching is no longer needed",
	} {
		if !strings.Contains(text, part) {
			t.Errorf("the text lacks %q", part)
		}
	}
	if other := researchText(45.5, 40, false, false); !strings.Contains(other, "within about 45.5 minutes") ||
		!strings.Contains(other, "no later than 40 minutes") || strings.Contains(other, "{") {
		t.Error(other)
	}
	if strings.Contains(text, "continued") {
		t.Error(text)
	}
}

func TestTheTextOfAResumedResearchSaysSoAndRepeatsTheTask(t *testing.T) {
	text := researchText(30, 25, true, false)
	first, rest, _ := strings.Cut(text, "\n")
	for _, part := range []string{
		"RESEARCH, continued.", "ended your research turn early because a more urgent input of this event arrived",
		"The report is not published yet", "do not repeat finished work", "The times in turn count from this turn",
	} {
		if !strings.Contains(first, part) {
			t.Errorf("the first line lacks %q", part)
		}
	}
	if rest != researchText(30, 25, false, false) {
		t.Error(rest)
	}
}

func TestTheFinalTurnOnlyPublishes(t *testing.T) {
	text := researchText(5, 4, true, true)
	for _, part := range []string{
		"RESEARCH, final turn.", "Publish now what you have", "say in not_verified what was not verified",
		"Start no new investigation", "Tank ends this turn 5 minutes after it started",
	} {
		if !strings.Contains(text, part) {
			t.Errorf("the text lacks %q", part)
		}
	}
	if strings.Contains(text, "\n") || strings.Contains(text, "{") {
		t.Error(text)
	}
}

func TestTheWakeTextAsksForSilenceWhenNothingIsNew(t *testing.T) {
	text := wakeText(10)
	for _, part := range []string{
		"SCHEDULE_WAKE. This is one tick of the wake schedule you set for this event",
		"the stored question, the interval, the time of this tick and the time the schedule ends",
		"If you found a new fact that changes the verdict or the recommendation, send it with post_finding", "A price move by itself",
		"If nothing changed, end the turn without sending anything", "set_wake_schedule OFF",
		"A tick that finds this session busy is skipped, not queued",
		"Tank ends this turn 10 minutes after it started, at turn.ends_at", "read the clock with `date -u` in the sandbox",
		"This turn started at turn.started_at, which may be later than the tick",
		"earlier when a more urgent input of this event arrives; the question then waits for the next tick",
	} {
		if !strings.Contains(text, part) {
			t.Errorf("the text lacks %q", part)
		}
	}
	if strings.Contains(text, "{") || strings.Contains(text, "publish_research") {
		t.Error(text)
	}
}

func TestTheLimitsInTheTextsComeFromTheThresholds(t *testing.T) {
	c := build(t)
	if c.researchMinutes != 30 || c.reportMinutes != 25 || c.wakeMinutes != 10 {
		t.Fatalf("%v %v %v", c.researchMinutes, c.reportMinutes, c.wakeMinutes)
	}
}
