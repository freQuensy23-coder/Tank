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
