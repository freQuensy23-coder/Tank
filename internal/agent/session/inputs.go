package session

import (
	"context"
	"encoding/json"
	"slices"
	"time"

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
	ItemIDs      []string            `json:"item_ids"`
	QuestionID   int64               `json:"question_id"`
	RemindedKind contracts.InputKind `json:"reminded_kind"`
	Missing      string              `json:"missing"`
	TurnMinutes  float64             `json:"turn_minutes"`
	Undisturbed  bool                `json:"undisturbed"`
}

type input struct {
	row rows.Message
	raw json.RawMessage
	payload
	idle time.Duration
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

func (p payload) items() []string {
	if p.ItemID != "" {
		return []string{p.ItemID}
	}
	return p.ItemIDs
}

func (p payload) lastItem() string {
	items := p.items()
	if len(items) == 0 {
		return ""
	}
	return items[len(items)-1]
}

func (p payload) trigger() contracts.InputKind {
	if p.RemindedKind != "" {
		return p.RemindedKind
	}
	return p.Kind
}

func (p payload) fromSource() bool {
	return slices.Contains([]contracts.InputKind{
		contracts.NewItem, contracts.ItemAdded, contracts.CompletionReminder,
	}, p.Kind) && len(p.items()) > 0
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

func about(session rows.Session) string {
	if session.EventID == nil {
		return ""
	}
	return *session.EventID
}
