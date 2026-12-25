package modelctx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/toolargs"
)

const (
	remindersFile = "testdata/golden/reminders.jsonl.gz"
	turnSeq       = 10
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func build(t testing.TB) *Context {
	t.Helper()
	files := map[string][]byte{}
	for _, name := range []string{"registry.yaml", "sources.yaml", "skills/tank-event-analyst/tools.json"} {
		raw, err := os.ReadFile(filepath.Join("../../toolargs/testdata/config", name))
		must(t, err)
		files[name] = raw
	}
	gen, err := config.NewTestGeneration(testkit.Generation(t).Settings(), files, "test", "test")
	must(t, err)
	names, err := identity.New(identity.Deps{Gen: gen})
	must(t, err)
	contract, err := toolargs.New(toolargs.Deps{Gen: gen, Identity: names})
	must(t, err)
	c, err := New(Deps{Gen: gen, ToolContract: contract})
	must(t, err)
	return c
}

func recordedReason(call any) (tool, status, reason string) {
	parts, _ := call.([]any)
	return record.PyStr(parts[0]), record.PyStr(parts[1]), record.Str(record.Record{"reason": parts[2]}, "reason")
}

func TestParity_reminder_text(t *testing.T) {
	c := build(t)
	for _, one := range golden.Load(t, remindersFile) {
		t.Run(one.Name, func(t *testing.T) {
			args, err := golden.Args(one)
			must(t, err)
			var refused []string
			calls, _ := args[2].([]any)
			for _, call := range calls {
				tool, status, reason := recordedReason(call)
				if reason == "" {
					reason = status
				}
				refused = append(refused, "- "+tool+": "+reason)
			}
			message, _ := args[0].(record.Record)
			got, err := c.reminderText(message, refused)
			must(t, err)
			var text string
			must(t, json.Unmarshal(one.Out, &text))
			want, err := record.DecodeRecord([]byte(text))
			must(t, err)
			if shown := c.contract.Project(got); shown != want["reminder"] {
				t.Errorf("got  %v\nwant %v", shown, want["reminder"])
			}
		})
	}
}

func TestPort_item_added_reminder_names_add_observation(t *testing.T) {
	text, err := build(t).reminderText(record.Record{
		"reminded_kind": "ITEM_ADDED", "reminder": "1", "reminder_limit": "20",
	}, nil)
	must(t, err)
	if !strings.Contains(text, `add_observation arguments: {"link": "<CORROBORATION|STATE_UPDATE|DENIAL|CONTRADICTION>"`) ||
		!strings.Contains(text, "record_event is not available") {
		t.Error(text)
	}
	for _, absent := range []string{`"is_event"`, "no_event_reason", "merge_into"} {
		if strings.Contains(text, absent) {
			t.Errorf("the reminder names %s", absent)
		}
	}
}

func TestTheResearchTextAsksForAReportInTime(t *testing.T) {
	text := researchText(30, 25, false)
	lines := strings.Split(text, "\n")
	if len(lines) != 11 ||
		!strings.HasPrefix(lines[0], "RESEARCH. The first card of this event was delivered to the reader at message.card_sent_at") {
		t.Fatalf("%d lines: %s", len(lines), text)
	}
	for i, letter := range []string{"(a) ", "(b) ", "(c) ", "(d) ", "(e) ", "(f) "} {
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
		"By what mechanism does it reach the token and its holders", "who traded before the news",
		"What is still unknown, and how and when will it be resolved", "A plain verdict: is this important or not, and why",
		"Publish the report with publish_research",
		"no later than 25 minutes after this turn started, by turn.publish_by, even if the work is not complete",
		"name in not_verified what you could not check", "Tank ends this turn 30 minutes after it started, at turn.ends_at",
		"this turn started at turn.started_at", "begin with what changed since the card",
		"read the clock with `date -u` in the sandbox before every long step and compare it with turn.publish_by",
		"Tank also ends this turn early when a more urgent input of this event arrives",
		"the research then continues in a later turn, unless the report is already published",
		"goes to the reader with post_finding", "the rules for UPDATE cards stay as they are",
		"set_wake_schedule", "set_watch_condition", "check every 30 minutes", "plus a price condition on the token",
		"send post_finding only when there is something new", "switch the schedule off as soon as watching is no longer needed",
	} {
		if !strings.Contains(text, part) {
			t.Errorf("the text lacks %q", part)
		}
	}
	if other := researchText(45.5, 40, false); !strings.Contains(other, "within about 45.5 minutes") ||
		!strings.Contains(other, "no later than 40 minutes") || strings.Contains(other, "{") {
		t.Error(other)
	}
	if strings.Contains(text, "continued") {
		t.Error(text)
	}
}

func TestTheTextOfAResumedResearchSaysSoAndRepeatsTheTask(t *testing.T) {
	text := researchText(30, 25, true)
	first, rest, _ := strings.Cut(text, "\n")
	for _, part := range []string{
		"RESEARCH, continued.", "ended your research turn early because a more urgent input of this event arrived",
		"The report is not published yet", "do not repeat finished work", "The times in turn count from this turn",
	} {
		if !strings.Contains(first, part) {
			t.Errorf("the first line lacks %q", part)
		}
	}
	if rest != researchText(30, 25, false) {
		t.Error(rest)
	}
}

func TestTheWakeTextAsksForSilenceWhenNothingIsNew(t *testing.T) {
	text := wakeText(10)
	for _, part := range []string{
		"SCHEDULE_WAKE. This is one tick of the wake schedule you set for this event",
		"the stored question, the interval, the time of this tick and the time the schedule ends",
		"If you found something new that matters for a decision, send it with post_finding",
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
