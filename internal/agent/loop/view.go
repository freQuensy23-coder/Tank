package loop

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/cloudwego/eino/schema"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

type group struct {
	seq     int32
	input   string
	message llm.Message
	calls   []*schema.FunctionToolCall
	results map[string]rows.ToolResultContent
	at      time.Time
	tokens  int
}

type view struct {
	summary    string
	summarized bool
	summarySeq int32
	replacesTo int32
	written    int32
	groups     []*group
}

func inputText(m rows.Message) (*string, error) {
	var content rows.InputContent
	err := json.Unmarshal(m.Content, &content)
	return content.Text, err
}

func (v *view) last() *group {
	if len(v.groups) == 0 {
		return nil
	}
	return v.groups[len(v.groups)-1]
}

func (v *view) add(m rows.Message) error {
	switch m.Kind {
	case rows.MessageInput:
		text, err := inputText(m)
		if err != nil || text == nil {
			return err
		}
		v.groups = append(v.groups, &group{seq: *m.Seq, input: *text, at: m.CreatedAt})
	case rows.MessageAssistant:
		message := &schema.AgenticMessage{}
		if err := json.Unmarshal(m.Content, message); err != nil {
			return err
		}
		g := &group{
			seq: *m.Seq, message: message, calls: callsOf(message), at: m.CreatedAt,
			results: map[string]rows.ToolResultContent{},
		}
		if m.TokensIn != nil && m.TokensOut != nil {
			g.tokens = int(*m.TokensIn) + int(*m.TokensOut)
		}
		v.groups, v.written = append(v.groups, g), max(v.written, g.seq)
	case rows.MessageToolResult:
		var content rows.ToolResultContent
		if err := json.Unmarshal(m.Content, &content); err != nil {
			return err
		}
		if g := v.owner(*m.CallID); g != nil {
			g.results[*m.CallID] = content
		}
	case rows.MessageSummary:
		var content rows.SummaryContent
		if err := json.Unmarshal(m.Content, &content); err != nil {
			return err
		}
		if m.ReplacesTo == nil {
			return fault.Runtime("Summary %d of agent session %s replaces nothing", *m.Seq, m.SessionID)
		}
		v.summary, v.summarized, v.summarySeq, v.replacesTo = content.Text, true, *m.Seq, *m.ReplacesTo
		v.written = max(v.written, *m.Seq)
		v.groups = slices.DeleteFunc(v.groups, func(g *group) bool { return g.seq <= v.replacesTo })
	}
	return nil
}

func (v *view) owner(callID string) *group {
	for _, g := range slices.Backward(v.groups) {
		if slices.ContainsFunc(g.calls, func(c *schema.FunctionToolCall) bool { return c.CallID == callID }) {
			return g
		}
	}
	return nil
}

func callsOf(m llm.Message) (calls []*schema.FunctionToolCall) {
	known := map[string]bool{}
	for _, block := range m.ContentBlocks {
		if call := block.FunctionToolCall; call != nil && !known[call.CallID] {
			known[call.CallID] = true
			calls = append(calls, call)
		}
	}
	return calls
}

func (g *group) unanswered() (missing []*schema.FunctionToolCall) {
	for _, call := range g.calls {
		if _, ok := g.results[call.CallID]; !ok {
			missing = append(missing, call)
		}
	}
	return missing
}

func (g *group) empty() bool {
	return g.message != nil && nothing(g.message)
}

func nothing(m llm.Message) bool {
	return len(callsOf(m)) == 0 && answerText(m) == ""
}

func answerText(m llm.Message) string {
	type item struct {
		id   string
		text strings.Builder
	}
	var items []*item
	for _, block := range m.ContentBlocks {
		if block.AssistantGenText == nil {
			continue
		}
		id := llm.ItemID(block)
		if len(items) == 0 || id == "" || items[len(items)-1].id != id {
			items = append(items, &item{id: id})
		}
		items[len(items)-1].text.WriteString(block.AssistantGenText.Text)
	}
	for _, found := range slices.Backward(items) {
		if text := pytext.Strip(found.text.String()); text != "" {
			return text
		}
	}
	return ""
}

func (v *view) answer(after int32) string {
	for _, g := range slices.Backward(v.groups) {
		if g.seq <= after {
			break
		}
		if g.message == nil {
			continue
		}
		if text := answerText(g.message); text != "" {
			return text
		}
	}
	return ""
}

func (v *view) decided(after int32) bool {
	return slices.ContainsFunc(v.groups, func(g *group) bool {
		if g.seq <= after {
			return false
		}
		for _, result := range g.results {
			if result.EndsTurn {
				return true
			}
		}
		return false
	})
}

func (v *view) holds(seq int32) bool {
	return slices.ContainsFunc(v.groups, func(g *group) bool { return g.seq == seq })
}
