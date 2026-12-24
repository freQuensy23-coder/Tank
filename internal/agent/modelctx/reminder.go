package modelctx

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	refusalsSQL = `SELECT tool, tool_status AS status, content FROM tank.agent_messages
WHERE session_id = @session AND kind = 'TOOL_RESULT' AND tool_status <> 'OK' AND tool = ANY(@tools::text[])
  AND seq > @turn AND seq < ALL (SELECT seq FROM tank.agent_messages
    WHERE session_id = @session AND kind = 'INPUT' AND seq > @turn)
ORDER BY seq`

	missingAssessment = "ASSESSMENT"
	titleLength       = 200

	placeholders = "Replace every <placeholder> with a value; an enum placeholder lists the allowed values separated by |."
	refusedCalls = "Tank refused these calls of your previous turn; correct each input as its reason says and call again:"
)

type refusal struct {
	Tool    string
	Status  rows.ToolStatus
	Content json.RawMessage
}

func (c *Context) reminder(ctx context.Context, q store.Querier, s rows.Session, message record.Record) (record.Record, error) {
	refused, err := c.refusals(ctx, q, s.SessionID, message)
	if err != nil {
		return nil, err
	}
	item, err := c.Item(ctx, q, record.Str(message, "item_id"))
	if err != nil {
		return nil, err
	}
	text, err := c.reminderText(message, refused)
	if err != nil {
		return nil, err
	}
	delete(message, "turn_seq")
	return record.Record{"message": message, "source": c.source(item), "reminder": text}, nil
}

func (c *Context) refusals(ctx context.Context, q store.Querier, sessionID string, message record.Record) ([]string, error) {
	turn, known := record.Int(message, "turn_seq")
	if !known {
		return nil, nil
	}
	found, err := store.Collect[refusal](ctx, q, refusalsSQL, pgx.NamedArgs{
		"session": sessionID, "tools": c.tools, "turn": turn,
	})
	if err != nil {
		return nil, err
	}
	lines := make([]string, len(found))
	for i, call := range found {
		var content rows.ToolResultContent
		if err := json.Unmarshal(call.Content, &content); err != nil {
			return nil, fault.Value("A tool result of agent session %s is not readable", sessionID)
		}
		if content.Reason == "" {
			content.Reason = string(call.Status)
		}
		lines[i] = "- " + call.Tool + ": " + content.Reason
	}
	return lines, nil
}

func (c *Context) source(item record.Record) record.Record {
	title := pytext.Slice(pytext.CollapseSpace(record.Str(item, "title")), 0, titleLength)
	shown := record.Record{
		"title": c.clean(title), "url": item["url"], "observed_at": item["observed_at"], "source_id": item["source_id"],
	}
	for key, value := range shown {
		if !record.Truthy(value) {
			delete(shown, key)
		}
	}
	return shown
}

func (c *Context) clean(text string) string {
	cleaned, _ := c.contract.Project(" " + text).(string)
	return strings.TrimPrefix(cleaned, " ")
}

func (c *Context) reminderText(message record.Record, refused []string) (string, error) {
	build := c.outcomeReminder
	if record.Str(message, "missing") == missingAssessment {
		build = c.assessmentReminder
	}
	lines, err := build(message, refused)
	return strings.Join(lines, "\n"), err
}

func opening(message record.Record) string {
	return "TASK NOT COMPLETE (reminder " + record.PyStr(message["reminder"]) + " of " +
		record.PyStr(message["reminder_limit"]) + " for this session). "
}

func (c *Context) outcomeReminder(message record.Record, refused []string) ([]string, error) {
	added := record.Str(message, "reminded_kind") == string(contracts.ItemAdded)
	lines := []string{opening(message) +
		"Your previous turn on this incoming source ended without its outcome. " +
		"The task is complete only after you return the outcome by calling a tool below with " +
		"arguments in exactly this format; a turn that ends without it leaves the news item " +
		"unprocessed. Do it in this turn. The source is the one named in `source`; its full text is " +
		"earlier in this session."}
	fill := placeholders
	forms := []form{{tool: "add_observation"}}
	if added {
		lines = append(lines, "This source was routed to the current event, so record_event is not available in this "+
			"session. Return exactly one outcome: add_observation with link CORROBORATION (repeat "+
			"coverage, or a source that adds nothing new), STATE_UPDATE, DENIAL or CONTRADICTION.")
	} else {
		lines = append(lines, "Return exactly one outcome: record_event with is_event=true when the source asserts a "+
			"new event claim, even an unverified or LOW-certainty one; or record_event with "+
			"is_event=false and a non-empty no_event_reason when it asserts none. When it repeats an "+
			"earlier open event, first record_event, then merge_into with that earlier event's "+
			"event_id.")
		fill += " is_event=false requires no_event_reason, and every other required field is still required."
		forms = []form{
			{tool: "merge_into"},
			{tool: "record_event", note: " (is_event=true)", fixed: record.Record{"is_event": true}},
		}
	}
	lines, err := c.withForms(lines, forms...)
	if err != nil {
		return nil, err
	}
	if !added {
		lines = append(lines, `record_event rejection: the same record_event arguments with "is_event": false and `+
			`"no_event_reason": "<non-empty string>" (one concrete sentence why there is no event claim).`)
	}
	lines = withRefused(append(lines, fill), refused)
	return append(lines, "A failed, refused or unfinished lookup (web_search, fetch_page, get_registry, history "+
		"search) never blocks recording: record with the evidence you have, keep unconfirmed claims "+
		"verified=false, and note the missing check in checked_sources and public_at.basis."), nil
}

func (c *Context) assessmentReminder(message record.Record, refused []string) ([]string, error) {
	lines := []string{opening(message) +
		"Your previous turn ended while event " + record.PyStr(message["event_id"]) + ", recorded in this " +
		"session, has no class: no set_assessment was accepted for it, so Tank cannot judge or " +
		"publish it. Do it in this turn. When this event repeats an earlier open event (smaller " +
		"known_to_us_at), call merge_into with that earlier event's event_id. Otherwise, and " +
		"whenever merge_into is refused, call set_assessment for this event: LOW or MATERIAL is a " +
		"valid class, and a dimension no accepted claim supports is value null with its rationale."}
	lines, err := c.withForms(lines, form{tool: "set_assessment"}, form{tool: "merge_into"})
	if err != nil {
		return nil, err
	}
	return withRefused(append(lines, placeholders), refused), nil
}

type form struct {
	tool, note string
	fixed      record.Record
}

func (c *Context) withForms(lines []string, forms ...form) ([]string, error) {
	for _, f := range forms {
		skeleton, err := c.contract.Skeleton(f.tool, f.fixed)
		if err != nil {
			return nil, err
		}
		arguments, err := record.Dumps(skeleton, record.Style{})
		if err != nil {
			return nil, err
		}
		lines = append(lines, f.tool+" arguments"+f.note+": "+string(arguments))
	}
	return lines, nil
}

func withRefused(lines, refused []string) []string {
	if len(refused) == 0 {
		return lines
	}
	return append(append(lines, refusedCalls), refused...)
}
