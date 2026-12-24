package sessionimport

import (
	"context"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	oldSessionSQL = `SELECT jsonb_build_object('message_log', document -> 'message_log') AS document
FROM ops.agent_sessions WHERE session_id = @session`

	oldCallsSQL = `SELECT call_id, coalesce(status, '') AS status,
  jsonb_build_object('error', CASE WHEN document -> 'result' -> 'ok' = 'false' THEN document -> 'result' -> 'error' END,
    'body', document -> 'native_result_body') AS document
FROM ops.tool_calls WHERE session_id = @session`

	waitingRemindersSQL = `SELECT coalesce((document #>> '{payload,reminder}')::int, 1) FROM ops.jobs
WHERE type = 'AGENT_MESSAGE' AND status IN ('QUEUED', 'RUNNING') AND document #>> '{payload,kind}' = @kind
  AND document #>> '{payload,session_id}' = @session`

	questionsSQL = `SELECT id, chat_id, message_id FROM tank.telegram_messages
WHERE direction = 'IN' AND kind = 'QUESTION' AND message_id IS NOT NULL`

	questionLength = 32
)

type sentMessage struct {
	id      string
	payload record.Record
}

type toolCall struct {
	CallID   string
	Status   string
	Document record.Record
}

type old struct {
	sent      map[string]*sentMessage
	attempts  []string
	tools     map[string]toolCall
	reminders map[int]bool
}

func readOld(ctx context.Context, q store.Querier, sessionID string) (*old, error) {
	args := pgx.NamedArgs{"session": sessionID}
	document, found, err := store.One[struct{ Document record.Record }](ctx, q, oldSessionSQL, args)
	if err != nil || !found {
		return nil, err
	}
	o := &old{sent: map[string]*sentMessage{}, tools: map[string]toolCall{}, reminders: map[int]bool{}}
	for _, value := range record.List(document.Document, "message_log") {
		row, _ := value.(record.Record)
		o.remember(row)
	}
	calls, err := store.Collect[toolCall](ctx, q, oldCallsSQL, args)
	if err != nil {
		return nil, err
	}
	for _, made := range calls {
		o.tools[made.CallID] = made
	}
	args["kind"] = string(contracts.CompletionReminder)
	reminders, err := store.Collect[int](ctx, q, waitingRemindersSQL, args)
	for _, n := range reminders {
		o.reminders[n] = true
	}
	return o, err
}

func (o *old) remember(row record.Record) {
	message := &sentMessage{id: "message " + record.Str(row, "message_id"), payload: record.Map(row, "payload")}
	ids := append(record.Strings(row, "superseded_native_input_ids"), record.Str(row, "remote_event_id"))
	for id := range record.Map(row, "native_input_attempts") {
		ids = append(ids, id)
	}
	for _, id := range ids {
		if id != "" && o.sent[id] == nil {
			o.sent[id] = message
			o.attempts = append(o.attempts, id)
		}
	}
}

func (o *old) complete(events map[string]bool) error {
	for _, id := range o.attempts {
		if !events[id] {
			return fault.Value("the export does not hold the message %s; the conversation went on after the export", id)
		}
	}
	for id := range o.tools {
		if !events[id] {
			return fault.Value("the export does not hold a tool call of this session; the conversation went on after the export")
		}
	}
	return nil
}

func (t toolCall) outcome(status rows.ToolStatus, clean cleaner) (rows.ToolStatus, string) {
	switch t.Status {
	case "DONE":
		status = rows.ToolOK
	case "REFUSED":
		status = rows.ToolRefused
	case "ERROR":
		status = rows.ToolError
	}
	if status == rows.ToolOK {
		return status, ""
	}
	return status, clean.text(record.Str(record.Map(t.Document, "error"), "reason"))
}

func (t toolCall) answer() (text string, known bool) {
	for _, value := range record.List(record.Map(t.Document, "body"), "content") {
		if block, _ := value.(record.Record); record.Str(block, "type") == "text" {
			return record.Str(block, "text"), true
		}
	}
	return "", false
}

func readQuestions(ctx context.Context, q store.Querier, names map[string]int64) (map[string]int64, error) {
	type row struct{ ID, ChatID, MessageID int64 }
	found, err := store.Collect[row](ctx, q, questionsSQL, nil)
	if err != nil {
		return nil, err
	}
	chats := map[int64][]string{}
	for name, id := range names {
		chats[id] = append(chats[id], name)
	}
	questions := map[string]int64{}
	for _, message := range found {
		for _, chat := range append(chats[message.ChatID], strconv.FormatInt(message.ChatID, 10)) {
			sum, err := record.SHA256(record.Record{"chat_id": chat, "message_id": message.MessageID})
			if err != nil {
				return nil, err
			}
			questions["q_"+sum[:questionLength]] = message.ID
		}
	}
	return questions, nil
}
