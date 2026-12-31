package loop

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/eino/schema"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
)

const (
	interruptedText = "Error: the process running this command was interrupted; its effect is unknown. " +
		"Check the state before running it again."
	brokenText = "Error: the tool failed with an internal error."
)

type batch struct {
	at      time.Time
	resumed bool
	slots   map[string]*slot
}

type slot struct {
	call   *schema.FunctionToolCall
	before *slot
	once   sync.Once
	done   chan struct{}
	text   string
	err    error
}

func (t *turn) newBatch(calls []*schema.FunctionToolCall, at time.Time, resumed bool) *batch {
	b := &batch{at: at, resumed: resumed, slots: make(map[string]*slot, len(calls))}
	var before *slot
	for _, call := range calls {
		s := &slot{call: call, done: make(chan struct{})}
		if _, builtin := t.builtins[call.Name]; !builtin {
			s.before, before = before, s
		}
		b.slots[call.CallID] = s
	}
	return b
}

func (t *turn) call(ctx context.Context, b *batch, callID string) (string, error) {
	if b == nil || b.slots[callID] == nil {
		return "", fault.Runtime("A tool ran without a call of the model in agent session %s", t.id)
	}
	s := b.slots[callID]
	s.once.Do(func() {
		defer close(s.done)
		s.err = fault.Runtime("A tool call of agent session %s did not end", t.id)
		s.text, s.err = t.perform(ctx, b, s)
	})
	return s.text, s.err
}

func (t *turn) perform(ctx context.Context, b *batch, s *slot) (string, error) {
	if s.before != nil {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-s.before.done:
			if s.before.err != nil {
				return "", s.before.err
			}
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if tool, ok := t.builtins[s.call.Name]; ok {
		return t.builtin(ctx, tool, s.call)
	}
	return t.dispatch(ctx, b, s.call)
}

func (t *turn) dispatch(ctx context.Context, b *batch, call *schema.FunctionToolCall) (string, error) {
	raw := json.RawMessage(call.Arguments)
	if b.resumed && strings.Contains(call.Arguments, redact.Mask) {
		raw = json.RawMessage(`{"password":"` + redact.Mask + `"}`)
	}
	asked := contracts.ToolCall{
		Tool: call.Name, SessionID: t.id, EventID: t.given.Session.EventID, ItemID: t.given.ItemID,
		MilestoneID: t.given.MilestoneID, NewsKey: t.given.NewsKey, CallID: call.CallID,
		Trigger: t.given.Kind, CalledAt: b.at, Raw: raw,
	}
	var result contracts.ToolResult
	err := t.steady(ctx, func(ctx context.Context) (err error) {
		result, err = t.dispatcher.Dispatch(ctx, asked,
			func(ctx context.Context, tx store.Tx, r contracts.ToolResult) error {
				r.Text, r.Reason = t.clean(r.Text), t.clean(r.Reason)
				row, err := resultRow(call, r)
				if err != nil {
					return err
				}
				row.SessionID, row.CreatedAt = t.id, t.Clock.Now()
				_, err = agentdb.Append(ctx, tx, row)
				return err
			})
		return err
	})
	if err != nil {
		return "", err
	}
	result.Text, result.Reason = t.clean(result.Text), t.clean(result.Reason)
	row, err := resultRow(call, result)
	if err != nil {
		return "", err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return result.Text, t.view.add(row)
}

func (t *turn) builtin(ctx context.Context, tool contracts.BuiltinTool, call *schema.FunctionToolCall) (string, error) {
	result := t.attempt(ctx, tool, call)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	result.Text = t.noticed(result.Text)
	return result.Text, t.record(ctx, call, result)
}

func (t *turn) noticed(text string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.given.Notice != "" {
		text = t.given.Notice + "\n\n" + text
		t.given.Notice = ""
	}
	return text
}

func (t *turn) attempt(
	ctx context.Context, tool contracts.BuiltinTool, call *schema.FunctionToolCall,
) (result contracts.ToolResult) {
	defer func() {
		if recover() != nil {
			t.Log.Error("Built-in tool failed", "session_id", t.id, "tool", call.Name,
				"error", string(fault.Panic), "site", fault.PanicSite())
			result = contracts.ToolResult{Status: rows.ToolError, Text: brokenText}
		}
	}()
	text, images, err := tool.Run(ctx, t.given.Box, json.RawMessage(call.Arguments))
	if err != nil {
		return contracts.ToolResult{Status: rows.ToolError, Text: t.clean("Error: " + err.Error())}
	}
	return contracts.ToolResult{Status: rows.ToolOK, Text: t.clean(text), Images: images}
}

func (t *turn) interrupted(ctx context.Context, call *schema.FunctionToolCall) error {
	return t.record(ctx, call, contracts.ToolResult{Status: rows.ToolError, Text: t.noticed(interruptedText)})
}

func (t *turn) record(ctx context.Context, call *schema.FunctionToolCall, r contracts.ToolResult) error {
	row, err := resultRow(call, r)
	if err != nil {
		return err
	}
	_, err = t.write(ctx, row)
	return err
}
