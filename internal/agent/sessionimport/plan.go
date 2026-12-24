package sessionimport

import (
	"encoding/json"

	"github.com/cloudwego/eino/schema"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	unitsPerToken = 4

	movedNotice = "This conversation was moved here from the previous agent service, and its messages follow. " +
		"Its sandbox was not moved: files under /workspace, /mnt/session/outputs and elsewhere, installed packages, " +
		"running processes and the browser profile of earlier turns are gone. " +
		"Recreate anything from the old sandbox that you still need."
	cutNotice = " The older part of the conversation is not shown, because it is too long: " +
		"read the stored state of the event with your tools before you rely on what was done there."
)

type planned struct {
	messages []rows.Message
	counts   Imported
}

func (k *keys) plan(entries []*entry, clean cleaner, keep int) (planned, error) {
	p := planned{counts: Imported{SessionID: k.sessionID}}
	starts := []int{}
	sizes := []int{}
	inputs := []bool{}
	for i, e := range entries {
		size, first := 0, len(p.messages)
		if e.input != nil {
			answered := i+1 < len(entries) && entries[i+1].input == nil
			row, kept, err := k.row(e.input, clean, answered)
			if err != nil {
				return p, err
			}
			if !kept {
				continue
			}
			row.CreatedAt, size = e.at, pytext.UTF16Len(e.input.text)
			p.messages = append(p.messages, row)
			p.counts.Inputs++
		} else {
			written, units, err := k.answers(e)
			if err != nil {
				return p, err
			}
			size = units
			p.messages = append(p.messages, written...)
			p.counts.Responses++
			p.counts.Results += len(e.calls)
		}
		starts, sizes, inputs = append(starts, first), append(sizes, size), append(inputs, e.input != nil)
	}
	if p.counts.Responses == 0 {
		return p, nil
	}
	cut := tail(sizes, inputs, keep*unitsPerToken)
	replaces, text := int32(0), movedNotice
	if cut > 0 {
		text, p.counts.Shortened = movedNotice+cutNotice, true
		replaces = int32(len(p.messages))
		if cut < len(starts) {
			replaces = int32(starts[cut])
		}
	}
	content, err := json.Marshal(rows.SummaryContent{Text: text})
	p.messages = append(p.messages, rows.Message{
		SessionID: k.sessionID, Kind: rows.MessageSummary, Content: content, ReplacesTo: &replaces,
		CreatedAt: p.messages[len(p.messages)-1].CreatedAt,
	})
	p.counts.Messages = len(p.messages)
	return p, err
}

func tail(sizes []int, inputs []bool, most int) int {
	total, cut := 0, len(sizes)
	for cut > 0 && total+sizes[cut-1] <= most {
		cut--
		total += sizes[cut]
	}
	if cut == 0 {
		return 0
	}
	for i := cut; i < len(inputs); i++ {
		if inputs[i] {
			return i
		}
	}
	return cut
}

func (k *keys) answers(e *entry) (messages []rows.Message, units int, err error) {
	content, err := json.Marshal(schema.AgenticMessage{Role: schema.AgenticRoleTypeAssistant, ContentBlocks: e.blocks})
	if err != nil {
		return nil, 0, err
	}
	for _, block := range e.blocks {
		if text := block.AssistantGenText; text != nil {
			units += pytext.UTF16Len(text.Text)
		}
		if made := block.FunctionToolCall; made != nil {
			units += pytext.UTF16Len(made.Name) + pytext.UTF16Len(made.Arguments)
		}
	}
	messages = append(messages, rows.Message{
		SessionID: k.sessionID, Kind: rows.MessageAssistant, Content: store.CleanJSON(content), CreatedAt: e.at,
	})
	for _, made := range e.calls {
		content, err := json.Marshal(rows.ToolResultContent{Text: made.result.text, Reason: made.result.reason})
		if err != nil {
			return nil, 0, err
		}
		units += pytext.UTF16Len(made.result.text)
		messages = append(messages, rows.Message{
			SessionID: k.sessionID, Kind: rows.MessageToolResult, CallID: &made.id, Tool: &made.name,
			ToolStatus: &made.result.status, Content: store.CleanJSON(content), CreatedAt: made.result.at,
		})
	}
	return messages, units, nil
}
