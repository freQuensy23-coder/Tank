package session

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const readInputsSQL = `SELECT id, session_id, seq, kind, dedup_key, priority, call_id, tool, tool_status, content,
  replaces_to, tokens_in, tokens_out, created_at
FROM tank.agent_messages WHERE session_id = @session AND kind = 'INPUT' AND seq IS NOT NULL ORDER BY seq`

type payload struct {
	Kind         contracts.InputKind `json:"kind"`
	ItemID       string              `json:"item_id"`
	MilestoneID  string              `json:"milestone_id"`
	Moved        *float64            `json:"moved_percent"`
	QuestionID   int64               `json:"question_id"`
	NewsKind     contracts.InputKind `json:"news_kind"`
	NewsKey      string              `json:"news_key"`
	SpentSeconds float64             `json:"spent_seconds"`
	Used         []string            `json:"used"`
}

type input struct {
	row rows.Message
	raw json.RawMessage
	payload
}

func readInput(m rows.Message) input {
	in := input{row: m}
	var content rows.InputContent
	if json.Unmarshal(m.Content, &content) != nil {
		return in
	}
	in.raw = content.Payload
	if json.Unmarshal(content.Payload, &in.payload) != nil {
		in.payload = payload{}
	}
	return in
}

func (in input) newsKind() contracts.InputKind {
	if in.Kind == contracts.Continue {
		return in.NewsKind
	}
	return in.Kind
}

func (in input) newsKey() string {
	if in.Kind == contracts.Continue || in.row.DedupKey == nil {
		return in.NewsKey
	}
	return *in.row.DedupKey
}

func (in input) news() rows.ContinuePayload {
	return rows.ContinuePayload{
		Kind: string(contracts.Continue), NewsKind: string(in.newsKind()), NewsKey: in.newsKey(),
		ItemID: in.ItemID, MilestoneID: in.MilestoneID, Moved: in.Moved, SpentSeconds: in.SpentSeconds, Used: in.Used,
	}
}

func readInputs(ctx context.Context, q store.Querier, sessionID string) ([]input, error) {
	found, err := store.Collect[rows.Message](ctx, q, readInputsSQL, pgx.NamedArgs{"session": sessionID})
	if err != nil {
		return nil, err
	}
	inputs := make([]input, len(found))
	for i, m := range found {
		inputs[i] = readInput(m)
	}
	return inputs, nil
}

func inputContent(value any, text *string) (json.RawMessage, error) {
	raw, given := value.(json.RawMessage)
	if !given {
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		raw = encoded
	}
	return json.Marshal(rows.InputContent{Payload: raw, Text: text})
}
