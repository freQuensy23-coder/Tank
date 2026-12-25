//go:build integration

package toolargs_test

import (
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	current = "EVT-00000000000000000000000001"
	first   = "ITM-00000000000000000000000001"
	ninth   = "ITM-00000000000000000000000009"
)

const firstCall = "report it with report_event first"

func TestParity_ModelContext_arguments(t *testing.T) {
	argumentsAsInPython(t, "arguments.jsonl.gz")
}

func TestParity_ModelContext_damagedArguments(t *testing.T) {
	argumentsAsInPython(t, "attack.jsonl.gz")
}

func argumentsAsInPython(t *testing.T, vectors string) {
	t.Helper()
	c, s := contract(t), world(t)
	exec(t, s, `INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, content)
VALUES ($1, 1, 'INPUT', 'item:' || $2::text || ':2', '{}')`, session, ninth)
	golden.Run(t, "testdata/golden/"+vectors, map[string]func(golden.Case) (any, error){
		"arguments": func(v golden.Case) (any, error) {
			args, err := golden.Args(v)
			if err != nil {
				return nil, err
			}
			call := contracts.ToolCall{
				Tool: text(args[0]), SessionID: session, EventID: text(args[1]), ItemID: text(args[2]),
				Raw: []byte(text(args[3])),
			}
			if call.EventID == "" {
				call.SessionID = "SES-none"
			}
			arguments, err := c.Arguments(testkit.Context(t), s, call)
			if err != nil && strings.Contains(err.Error(), firstCall) {
				return nil, fault.Value("%s", strings.Replace(err.Error(), firstCall, "record it with record_event first", 1))
			}
			return arguments, err
		},
	}, golden.CompareOptions{})
}

func TestParity_ModelContext_references(t *testing.T) {
	c, s := contract(t), world(t)
	golden.Run(t, "testdata/golden/references.jsonl.gz", map[string]func(golden.Case) (any, error){
		"result": recorded(asRecorded(func(tool string, value any) (string, error) {
			described, err := c.Describe(testkit.Context(t), s, value)
			if err != nil {
				return "", err
			}
			return c.Result(tool, described)
		})),
	}, golden.CompareOptions{})
}

func TestFactsAreNamedByReadingAndNumber(t *testing.T) {
	c, s := contract(t), world(t)
	const reading = "OBS-000000000000000000000000AA"
	exec(t, s, `INSERT INTO tank.event_items (reading_id, event_id, item_id, link, facts, created_at)
VALUES ($1, $2, $3, 'STATE_UPDATE', $4, now())`, reading, current, first,
		`[{"fact_id":"`+reading+`.1","quote":"numbered","verified":true,"evidence":[{"item_id":"`+first+`"}]}]`)
	call := contracts.ToolCall{Tool: "propose_token_context_edit", SessionID: session, EventID: current}
	with := func(claim string) error {
		call.Raw = []byte(`{"token_id":"world:WLD","updated_markdown":"x","reason":"y","claim_ids":["` + claim + `"]}`)
		_, err := c.Arguments(testkit.Context(t), s, call)
		return err
	}
	must(t, with(reading+".1"))
	for _, unknown := range []string{reading, reading + ".2", "OBS-1.1", "CLM-\x00"} {
		if err := with(strings.ReplaceAll(unknown, "\x00", `\u0000`)); err == nil ||
			!strings.HasPrefix(err.Error(), "$.claim_ids[0]: no claim has this ID.") {
			t.Errorf("%q: got %v", unknown, err)
		}
	}
	call.Tool, call.Raw = "get_event", []byte(`{"event_id":"`+reading+`.1"}`)
	_, err := c.Arguments(testkit.Context(t), s, call)
	if err == nil || !strings.HasPrefix(err.Error(), "$.event_id: this is the ID of a claim, not of an event.") {
		t.Errorf("got %v", err)
	}
	described, err := c.Describe(testkit.Context(t), s, map[string]any{"claim_ids": []string{reading + ".1"}})
	must(t, err)
	shown, err := c.Result("get_event", described)
	must(t, err)
	if !strings.Contains(shown, `"quote":"numbered"`) || !strings.Contains(shown, "https://example.org/launch") {
		t.Errorf("the fact is not described: %s", shown)
	}
}

func TestDescribeShowsReviewsAndMilestones(t *testing.T) {
	c, s := contract(t), world(t)
	for id, kind := range map[string]rows.WatchKind{"A": rows.WatchReview, "B": rows.WatchMilestone} {
		exec(t, s, `INSERT INTO tank.watches (watch_id, event_id, kind, origin, text, due_at, expires_at, status, created_at)
VALUES ('CND-0000000000000000000000000' || $1::text, $2, $3, 'ANALYST', 'Look again', now(), now(), 'ARMED', now())`,
			id, current, string(kind))
	}
	described, err := c.Describe(testkit.Context(t), s, []string{"CND-0000000000000000000000000A", "CND-0000000000000000000000000B"})
	must(t, err)
	shown, _ := c.Project(described).([]any)
	if field(shown[0], "text") != "Look again" || field(shown[0], "conditions", "review_question") != "Look again" ||
		field(shown[1], "text") != "Look again" {
		t.Errorf("unexpected descriptions %v", shown)
	}
}

func TestDatabaseFailuresAreNotRefusals(t *testing.T) {
	c, s := contract(t), world(t)
	s.Close()
	for _, raw := range []string{`{"item_id":"` + first + `"}`, `{}`} {
		_, err := c.Arguments(testkit.Context(t), s, contracts.ToolCall{Tool: "get_item", SessionID: session, Raw: []byte(raw)})
		if err == nil || strings.HasPrefix(err.Error(), "$") {
			t.Errorf("%s: got %v", raw, err)
		}
	}
	if _, err := c.Describe(testkit.Context(t), s, []string{first, current}); err == nil {
		t.Error("a failed read was not reported")
	}
}
