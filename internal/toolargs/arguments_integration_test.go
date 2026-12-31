//go:build integration

package toolargs_test

import (
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	current = "EVT-00000000000000000000000001"
	first   = "ITM-00000000000000000000000001"
	ninth   = "ITM-00000000000000000000000009"
)

func TestParity_ModelContext_arguments(t *testing.T) {
	argumentsAsRecorded(t, "arguments.jsonl.gz")
}

func TestParity_ModelContext_damagedArguments(t *testing.T) {
	argumentsAsRecorded(t, "attack.jsonl.gz")
}

func argumentsAsRecorded(t *testing.T, vectors string) {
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
			return c.Arguments(testkit.Context(t), s, call)
		},
	}, golden.CompareOptions{})
}

func TestParity_ModelContext_references(t *testing.T) {
	c, s := contract(t), world(t)
	golden.Run(t, "testdata/golden/references.jsonl.gz", map[string]func(golden.Case) (any, error){
		"result": recorded(func(tool string, value any) (string, error) {
			described, err := c.Describe(testkit.Context(t), s, value)
			if err != nil {
				return "", err
			}
			return c.Result(tool, described)
		}),
	}, golden.CompareOptions{})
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
