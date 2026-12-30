package loop

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/cloudwego/eino/schema"
	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
)

const responsesSQL = `SELECT content FROM tank.agent_messages
WHERE session_id = @session AND kind = 'ASSISTANT' AND seq > @after ORDER BY seq DESC`

func (t *turn) write(ctx context.Context, m rows.Message) (rows.Message, error) {
	m.SessionID, m.CreatedAt = t.id, t.Clock.Now()
	tried := false
	err := t.steady(ctx, func(ctx context.Context) error {
		if tried {
			if done, err := t.committed(ctx, &m); done || err != nil {
				return err
			}
		}
		tried = true
		return t.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			seq, err := agentdb.Append(ctx, tx, m)
			m.Seq = &seq
			return err
		})
	})
	if err != nil {
		return m, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return m, t.view.add(m)
}

func (t *turn) committed(ctx context.Context, m *rows.Message) (bool, error) {
	if m.Kind == rows.MessageToolResult {
		stored, err := agentdb.Result(ctx, t.Store, t.id, *m.CallID)
		if stored != nil {
			*m = *stored
		}
		return stored != nil, err
	}
	stored, err := agentdb.View(ctx, t.Store, t.id)
	for _, found := range slices.Backward(stored) {
		if found.Kind == m.Kind && *found.Seq > t.view.written {
			*m = found
			return true, nil
		}
	}
	return false, err
}

func (t *turn) response(ctx context.Context, answer *llm.Answer) (rows.Message, error) {
	content, err := json.Marshal(t.cleaned(answer.Message))
	if err != nil {
		return rows.Message{}, err
	}
	return t.write(ctx, rows.Message{
		Kind: rows.MessageAssistant, Content: content, TokensIn: answer.TokensIn, TokensOut: answer.TokensOut,
	})
}

func (t *turn) cleaned(m llm.Message) llm.Message {
	shown := *m
	shown.ContentBlocks = slices.Clone(m.ContentBlocks)
	for i, block := range shown.ContentBlocks {
		changed := *block
		switch {
		case block.AssistantGenText != nil:
			text := *block.AssistantGenText
			text.Text = t.clean(text.Text)
			changed.AssistantGenText = &text
		case block.Reasoning != nil:
			reasoning := *block.Reasoning
			reasoning.Text = t.clean(reasoning.Text)
			changed.Reasoning = &reasoning
		case block.FunctionToolCall != nil:
			call := *block.FunctionToolCall
			call.Arguments = t.cleanArguments(call)
			changed.FunctionToolCall = &call
		}
		shown.ContentBlocks[i] = &changed
	}
	return &shown
}

func (t *turn) cleanArguments(call schema.FunctionToolCall) string {
	given, err := record.DecodeOrdered([]byte(call.Arguments))
	if t.Secrets == nil || err != nil {
		return t.clean(call.Arguments)
	}
	shown, found := any(nil), false
	if _, builtin := t.builtins[call.Name]; builtin {
		shown, found = t.Secrets.Value(given), t.holdsSecret(given)
	} else {
		var reason string
		shown, reason = t.Secrets.Arguments(given)
		found = reason != ""
	}
	if !found {
		return call.Arguments
	}
	text, err := record.Dumps(shown, record.Style{})
	if err != nil {
		return t.Secrets.Text(call.Arguments)
	}
	return string(text)
}

func (t *turn) holdsSecret(value any) bool {
	switch value := value.(type) {
	case string:
		return t.Secrets.Contains(value)
	case []any:
		return slices.ContainsFunc(value, t.holdsSecret)
	case record.Object:
		return slices.ContainsFunc(value, func(f record.Field) bool { return t.holdsSecret(f.Value) })
	}
	return false
}

func resultRow(call *schema.FunctionToolCall, r contracts.ToolResult) (rows.Message, error) {
	content, err := json.Marshal(rows.ToolResultContent{Text: r.Text, Reason: r.Reason, Images: r.Images, EndsTurn: r.EndsTurn})
	return rows.Message{
		Kind: rows.MessageToolResult, CallID: &call.CallID, Tool: &call.Name, ToolStatus: status(r.Status), Content: content,
	}, err
}

func (t *turn) answer(ctx context.Context) (string, error) {
	text := t.view.answer(t.active)
	if text != "" || t.view.holds(t.active) {
		return text, nil
	}
	stored, err := store.Collect[json.RawMessage](ctx, t.Store, responsesSQL, pgx.NamedArgs{"session": t.id, "after": t.active})
	if err != nil {
		return "", err
	}
	for _, content := range stored {
		message := &schema.AgenticMessage{}
		if err := json.Unmarshal(content, message); err != nil {
			return "", err
		}
		if text := answerText(message); text != "" {
			return text, nil
		}
	}
	return "", nil
}
