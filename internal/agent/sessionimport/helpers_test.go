package sessionimport

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const secret = "very-secret-value-0123456789"

var (
	opened  = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	callB   = "call_" + strings.Repeat("b", 32) + "|fc_" + strings.Repeat("b", 50)
	cleaned = cleaner{redact.NewSet(secret)}
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	if g, w := fmt.Sprint(got), fmt.Sprint(want); g != w {
		t.Errorf("%s:\n got %s\nwant %s", what, g, w)
	}
}

func recorded(t *testing.T) (every []json.RawMessage, conversation []json.RawMessage) {
	t.Helper()
	raw, err := os.ReadFile("testdata/events.json")
	must(t, err)
	must(t, json.Unmarshal(raw, &every))
	for _, one := range every {
		if !strings.HasPrefix(decoded(t, one).ID, "extra-") {
			conversation = append(conversation, one)
		}
	}
	return every, conversation
}

func decoded(t *testing.T, raw json.RawMessage) event {
	t.Helper()
	var e event
	must(t, json.Unmarshal(raw, &e))
	return e
}

func events(t *testing.T, raw ...json.RawMessage) []event {
	t.Helper()
	found := make([]event, len(raw))
	for i, one := range raw {
		found[i] = decoded(t, one)
	}
	return found
}

func list(t *testing.T, lines ...string) []event {
	t.Helper()
	found := make([]event, len(lines))
	for i, line := range lines {
		must(t, json.Unmarshal([]byte(line), &found[i]))
	}
	return found
}

func says(id, kind, text string) string {
	return fmt.Sprintf(`{"id":%q,"type":%q,"content":[{"type":"text","text":%q}]}`, id, kind, text)
}

func runs(id, execution string) string {
	return fmt.Sprintf(`{"id":%q,"type":"session.status_running","execution_id":%q}`, id, execution)
}

func uses(id, name, arguments string) string {
	return fmt.Sprintf(`{"id":%q,"type":"agent.custom_tool_use","name":%q,"input":%s}`, id, name, arguments)
}

func returns(id, call, text string) string {
	return fmt.Sprintf(`{"id":%q,"type":"user.custom_tool_result","custom_tool_use_id":%q,"content":[{"type":"text","text":%q}]}`, id, call, text)
}

func nothingOld() *old {
	return &old{sent: map[string]*sentMessage{}, tools: map[string]toolCall{}, reminders: map[int]bool{}}
}

func newKeys() *keys {
	return &keys{sessionID: "S", questions: map[string]int64{}, reminders: map[int]bool{}, waiting: map[string]bool{}, used: map[string]bool{}}
}

func convert(t *testing.T, o *old, found []event) []*entry {
	t.Helper()
	entries, err := o.convert(found, cleaned, opened)
	must(t, err)
	return entries
}

func shape(entries []*entry) string {
	parts := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.input != nil {
			parts = append(parts, "<"+e.input.text+">")
			continue
		}
		part := ""
		for _, block := range e.blocks {
			if block.AssistantGenText != nil {
				part += "[" + block.AssistantGenText.Text + "]"
			}
		}
		for _, made := range e.calls {
			part += fmt.Sprintf("{%s=%s %s}", made.name, made.result.status, made.result.text)
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, " ")
}

func lines(t *testing.T, messages []rows.Message) string {
	t.Helper()
	var b strings.Builder
	for i, m := range messages {
		fmt.Fprintf(&b, "%d %s %s", i+1, m.Kind, m.CreatedAt.Format("15:04:05"))
		switch m.Kind {
		case rows.MessageInput:
			fmt.Fprintf(&b, " %s %s", *m.DedupKey, m.Content)
		case rows.MessageAssistant:
			message := &schema.AgenticMessage{}
			must(t, json.Unmarshal(m.Content, message))
			for _, block := range message.ContentBlocks {
				switch {
				case block.AssistantGenText != nil:
					fmt.Fprintf(&b, " %q", block.AssistantGenText.Text)
				case block.FunctionToolCall != nil:
					fmt.Fprintf(&b, " %s:%s%s", block.FunctionToolCall.CallID, block.FunctionToolCall.Name, block.FunctionToolCall.Arguments)
				default:
					t.Errorf("block %+v", block)
				}
			}
		case rows.MessageToolResult:
			fmt.Fprintf(&b, " %s:%s %s %s", *m.CallID, *m.Tool, *m.ToolStatus, m.Content)
		case rows.MessageSummary:
			fmt.Fprintf(&b, " %d", *m.ReplacesTo)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func payload(t *testing.T, text string) record.Record {
	t.Helper()
	value, err := record.DecodeRecord([]byte(text))
	must(t, err)
	return value
}
