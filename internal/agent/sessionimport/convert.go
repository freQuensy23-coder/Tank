package sessionimport

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/cloudwego/eino/schema"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const (
	primaryThread = "sthr_primary"
	mostCallID    = 64
	hashedCallID  = 32

	interruptedText = "Error: the process running this command was interrupted; its effect is unknown. " +
		"Check the state before running it again."
)

var (
	plainCallID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	unsafeName  = regexp.MustCompile(`[^A-Za-z0-9_-]`)

	silent = map[string]bool{
		"user.interrupt": true, "user.tool_confirmation": true, "agent.thinking": true, "agent.thread_context_compacted": true,
		"session.usage": true, "session.warning": true, "session.error": true, "session.status_idle": true,
		"session.status_rescheduled": true, "session.thread_created": true, "session.thread_status_idle": true,
		"session.thread_status_rescheduled": true, "session.thread_status_running": true,
		"session.thread_status_terminated": true, "session.updated": true, "span.model_request_end": true,
		"span.outcome_evaluation_start": true, "span.outcome_evaluation_ongoing": true, "span.outcome_evaluation_end": true,
	}
)

type result struct {
	text   string
	reason string
	status rows.ToolStatus
	at     time.Time
}

type call struct {
	source  string
	id      string
	name    string
	builtin bool
	result  *result
}

type entry struct {
	input  *input
	blocks []*schema.ContentBlock
	calls  []*call
	at     time.Time
}

type input struct {
	eventID string
	sent    *sentMessage
	text    string
}

type conversation struct {
	*old
	clean   cleaner
	entries []*entry
	open    *entry
	calls   map[string]*call
	coming  map[string]bool
	early   map[string]event
	callIDs map[string]bool
	placed  map[string]bool
	started map[string]bool
	matched bool
	last    time.Time
}

func (o *old) convert(events []event, clean cleaner, opened time.Time) ([]*entry, error) {
	c := &conversation{
		old: o, clean: clean, calls: map[string]*call{}, coming: map[string]bool{}, early: map[string]event{},
		callIDs: map[string]bool{}, placed: map[string]bool{}, started: map[string]bool{}, last: opened,
	}
	kept := make([]event, 0, len(events))
	seen := map[string]bool{}
	for _, e := range events {
		if e.ID == "" {
			return nil, fault.Value("an event has no id")
		}
		if seen[e.ID] {
			continue
		}
		seen[e.ID] = true
		if e.Thread == "" || e.Thread == primaryThread {
			kept = append(kept, e)
		}
	}
	if err := o.complete(seen); err != nil {
		return nil, err
	}
	messages := map[string]event{}
	for _, e := range kept {
		switch e.Type {
		case "user.message":
			messages[e.ID] = e
		case "session.status_running":
			c.started[e.ExecutionID] = true
		case "agent.custom_tool_use", "agent.tool_use", "agent.mcp_tool_use":
			c.coming[e.ID] = true
		}
	}
	for _, e := range kept {
		if err := c.add(e, messages); err != nil {
			return nil, err
		}
	}
	for _, e := range kept {
		if e.Type == "user.message" {
			if err := c.say(e); err != nil {
				return nil, err
			}
		}
	}
	c.finish()
	return c.entries, nil
}

func (c *conversation) add(e event, messages map[string]event) error {
	switch e.Type {
	case "user.message":
		if c.started[e.ID] || c.matched {
			return nil
		}
		return c.say(e)
	case "session.status_running":
		c.open = nil
		if message, ok := messages[e.ExecutionID]; ok {
			c.matched = true
			return c.say(message)
		}
	case "span.model_request_start":
		c.open = nil
	case "agent.message":
		text, err := contentText(e.Content)
		if err != nil {
			return err
		}
		if pytext.Strip(text) != "" {
			group := c.group(e)
			group.blocks = append(group.blocks, textBlock(c.clean.text(text)))
		}
	case "agent.custom_tool_use", "agent.tool_use", "agent.mcp_tool_use":
		return c.call(e)
	case "user.custom_tool_result":
		return c.answer(e, e.CustomToolUseID)
	case "agent.tool_result", "user.tool_result":
		return c.answer(e, e.ToolUseID)
	case "agent.mcp_tool_result":
		return c.answer(e, e.MCPToolUseID)
	case "session.status_terminated", "session.deleted":
		return fault.Value("the conversation was ended in OpenMA")
	default:
		if !silent[e.Type] {
			return fault.Value("an event of the type %s cannot be imported", e.Type)
		}
	}
	return nil
}

func (c *conversation) moment(e event) time.Time {
	if at, err := time.Parse(time.RFC3339Nano, e.ProcessedAt); err == nil {
		c.last = at.UTC()
	}
	return c.last
}

func (c *conversation) say(e event) error {
	sent, name := c.sent[e.ID], e.ID
	if sent != nil {
		name = sent.id
	}
	if c.placed[name] {
		return nil
	}
	c.placed[name] = true
	text, err := contentText(e.Content)
	if err != nil {
		return err
	}
	c.open = nil
	at := c.last
	if given, err := time.Parse(time.RFC3339Nano, e.ProcessedAt); err == nil {
		at = given.UTC()
	}
	c.entries = append(c.entries, &entry{input: &input{eventID: e.ID, sent: sent, text: c.clean.text(text)}, at: at})
	return nil
}

func (c *conversation) group(e event) *entry {
	at := c.moment(e)
	if c.open == nil {
		c.open = &entry{at: at}
		c.entries = append(c.entries, c.open)
	}
	return c.open
}

func (c *conversation) call(e event) error {
	builtin := e.Type != "agent.custom_tool_use"
	name := e.Name
	if e.Type == "agent.mcp_tool_use" {
		name = unsafeName.ReplaceAllString("mcp__"+e.Server+"__"+e.Name, "_")
	}
	if name == "" {
		return fault.Value("the tool call %s has no name", e.ID)
	}
	arguments, err := c.clean.arguments(e.Input, builtin)
	if err != nil {
		return fault.Value("the arguments of the tool call %s are not an object", e.ID)
	}
	made := &call{source: e.ID, id: c.callID(e.ID), name: name, builtin: builtin}
	c.calls[e.ID] = made
	group := c.group(e)
	group.calls = append(group.calls, made)
	group.blocks = append(group.blocks, schema.NewContentBlock(&schema.FunctionToolCall{
		CallID: made.id, Name: name, Arguments: arguments,
	}))
	if early, ok := c.early[e.ID]; ok {
		return c.settle(made, early)
	}
	return nil
}

func (c *conversation) callID(source string) string {
	id, _, _ := strings.Cut(source, "|")
	if len(id) > mostCallID || !plainCallID.MatchString(id) || c.callIDs[id] {
		id = "call_" + record.SHA256Bytes([]byte(source))[:hashedCallID]
	}
	c.callIDs[id] = true
	return id
}

func (c *conversation) answer(e event, callID string) error {
	made := c.calls[callID]
	switch {
	case made != nil:
		c.open = nil
		return c.settle(made, e)
	case !c.coming[callID]:
		return fault.Value("the result %s belongs to no tool call", e.ID)
	}
	if _, known := c.early[callID]; !known {
		c.early[callID] = e
	}
	return nil
}

func (c *conversation) settle(made *call, e event) error {
	if made.result != nil {
		return nil
	}
	text, err := contentText(e.Content)
	if err != nil {
		return err
	}
	made.result = &result{text: c.clean.text(text), at: c.moment(e), status: rows.ToolOK}
	if e.IsError {
		made.result.status = rows.ToolError
	}
	if stored, ok := c.tools[made.source]; ok && !made.builtin {
		made.result.status, made.result.reason = stored.outcome(made.result.status, c.clean)
	}
	return nil
}

func (c *conversation) finish() {
	for _, e := range c.entries {
		for _, made := range e.calls {
			if made.result != nil {
				continue
			}
			made.result = &result{text: interruptedText, status: rows.ToolError, at: e.at}
			stored, ok := c.tools[made.source]
			if !ok || made.builtin {
				continue
			}
			if text, known := stored.answer(); known {
				made.result.text = c.clean.text(text)
				made.result.status, made.result.reason = stored.outcome(rows.ToolOK, c.clean)
			}
		}
	}
}

func textBlock(text string) *schema.ContentBlock {
	return schema.NewContentBlock(&schema.AssistantGenText{Text: text})
}

func contentText(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return plain, nil
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return "", fault.Value("the content of an event cannot be read")
	}
	parts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if block.Type == "text" {
			parts = append(parts, block.Text)
		} else {
			parts = append(parts, "["+strings.ReplaceAll(block.Type, "_", " ")+" is no longer available]")
		}
	}
	return strings.Join(parts, "\n"), nil
}
