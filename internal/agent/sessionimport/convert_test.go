package sessionimport

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

func TestARecordedConversationOfEveryEventType(t *testing.T) {
	_, conversation := recorded(t)
	o := nothingOld()
	o.tools[callB] = toolCall{Status: "REFUSED", Document: payload(t, `{"error": {"type": "ValueError", "reason": "not now", "category": "VALIDATION"}}`)}
	o.remember(payload(t, `{"message_id": "m1", "remote_event_id": "in-1", "payload": {"kind": "NEW_ITEM", "item_id": "I1", "event_id": null}}`))
	p, err := newKeys().plan(convert(t, o, events(t, conversation...)), cleaned, 1000)
	must(t, err)
	b, c := strings.Repeat("b", 32), strings.Repeat("c", 32)
	want := `1 INPUT 10:00:00 item:I1 {"payload":{"kind":"NEW_ITEM","item_id":"I1"},"text":"Question one\n[image is no longer available]"}
2 ASSISTANT 10:00:04 "Looking." call_B:get_event{"z": 1, "a": {"n": 1.5}} call_C:bash{"command": "ls"} mcp-1:mcp__news__find{}
3 TOOL_RESULT 10:00:13 call_B:get_event REFUSED {"text":"{\"ok\":true}","reason":"not now"}
4 TOOL_RESULT 10:00:10 call_C:bash OK {"text":"a.txt\n[image is no longer available]"}
5 TOOL_RESULT 10:00:11 mcp-1:mcp__news__find ERROR {"text":"no server"}
6 ASSISTANT 10:00:16 "Answer one"
7 INPUT 10:00:09 openma:in-2 {"payload":{},"text":"Question two"}
8 ASSISTANT 10:00:37 "Answer two"
9 SUMMARY 10:00:37 0
`
	same(t, "rows", lines(t, p.messages), strings.NewReplacer("call_B", "call_"+b, "call_C", "call_"+c).Replace(want))
	same(t, "counts", p.counts, Imported{SessionID: "S", Messages: 9, Inputs: 2, Responses: 3, Results: 3})
}

func TestEventsThatCannotBeImportedAreRefused(t *testing.T) {
	every, conversation := recorded(t)
	want := map[string]string{
		"user.tool_result":              "belongs to no tool call",
		"user.define_outcome":           "the type user.define_outcome cannot be imported",
		"system.message":                "the type system.message cannot be imported",
		"agent.thread_message_received": "the type agent.thread_message_received cannot be imported",
		"agent.thread_message_sent":     "the type agent.thread_message_sent cannot be imported",
		"session.status_terminated":     "was ended in OpenMA",
		"session.deleted":               "was ended in OpenMA",
	}
	for _, raw := range every {
		e := decoded(t, raw)
		if !strings.HasPrefix(e.ID, "extra-") {
			continue
		}
		e.Thread = ""
		_, err := nothingOld().convert(append(events(t, conversation...), e), cleaned, opened)
		if err == nil || want[e.Type] == "" || !strings.Contains(err.Error(), want[e.Type]) || !refused(err) {
			t.Errorf("%s: %v", e.Type, err)
		}
		delete(want, e.Type)
	}
	if len(want) > 0 {
		t.Errorf("not recorded: %v", want)
	}
	for name, line := range map[string]string{
		"cannot be imported":  `{"id":"x","type":"agent.dream"}`,
		"has no id":           `{"type":"agent.message"}`,
		"has no name":         `{"id":"x","type":"agent.tool_use","input":{}}`,
		"are not an object":   uses("x", "bash", `[1]`),
		"content of an event": `{"id":"x","type":"user.message","content":{"a":1}}`,
	} {
		if _, err := nothingOld().convert(list(t, line), cleaned, opened); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAMessageStandsWhereItsTurnBegan(t *testing.T) {
	entries := convert(t, nothingOld(), list(t,
		says("a", "user.message", "first"), says("0", "agent.message", "old format"),
		says("b", "user.message", "second"), runs("1", "b"), says("2", "agent.message", "to second"),
		says("c", "user.message", "third"), says("d", "user.message", "never read"),
		uses("e", "save", `{}`), runs("3", "c"), returns("4", "e", "saved"), says("5", "agent.message", "to third"),
		says("5", "agent.message", "to third"),
	))
	same(t, "order", shape(entries), "<first> [old format] <second> [to second]{save=OK saved} <third> [to third] <never read>")
}

func TestARepeatedTurnKeepsOneMessage(t *testing.T) {
	o := nothingOld()
	o.remember(payload(t, `{"message_id": "m", "remote_event_id": "b", "superseded_native_input_ids": ["a", null],
		"native_input_attempts": {"a": 0, "b": 1}, "payload": {"kind": "NEW_ITEM", "item_id": "I"}}`))
	same(t, "attempts", len(o.attempts), 2)
	entries := convert(t, o, list(t,
		says("a", "user.message", "work"), runs("1", "a"), says("2", "agent.message", "half"),
		says("b", "user.message", "work"), runs("3", "b"), says("4", "agent.message", "whole"),
	))
	same(t, "order", shape(entries), "<work> [half] [whole]")
	entries = convert(t, o, list(t,
		says("z", "user.message", "before"), runs("0", "z"), says("a", "user.message", "work"),
		says("b", "user.message", "work"), runs("3", "b"), says("4", "agent.message", "whole"),
	))
	same(t, "the first attempt never ran", shape(entries), "<before> <work> [whole]")
}

func TestUnansweredCallsGetAResult(t *testing.T) {
	o := nothingOld()
	o.tools["done"] = toolCall{Status: "DONE", Document: payload(t, `{"body": {"content": [{"type": "text", "text": "stored"}]}}`)}
	o.tools["pending"] = toolCall{Status: "PENDING", Document: payload(t, `{"body": null}`)}
	entries := convert(t, o, list(t, uses("done", "a", `{}`), uses("pending", "b", `{}`),
		`{"id":"built","type":"agent.tool_use","name":"bash","input":{}}`))
	same(t, "results", shape(entries), "{a=OK stored}{b=ERROR "+interruptedText+"}{bash=ERROR "+interruptedText+"}")
}

func TestAResultStampedBeforeItsCallKeepsItsPlace(t *testing.T) {
	entries := convert(t, nothingOld(), list(t,
		says("a", "user.message", "work"), runs("1", "a"), returns("2", "x", "first"), uses("w", "find", `{}`), uses("x", "save", `{}`),
		returns("3", "x", "second"), returns("4", "w", "found"), says("5", "agent.message", "done"),
	))
	same(t, "order", shape(entries), "<work> {find=OK found}{save=OK first} [done]")
}

func TestAnIncompleteExportIsRefused(t *testing.T) {
	o := nothingOld()
	o.remember(payload(t, `{"message_id": "m", "remote_event_id": "later", "payload": {}}`))
	if _, err := o.convert(nil, cleaned, opened); err == nil || !strings.Contains(err.Error(), "went on after the export") {
		t.Error(err)
	}
	o = nothingOld()
	o.tools["later"] = toolCall{}
	if _, err := o.convert(nil, cleaned, opened); err == nil || !strings.Contains(err.Error(), "went on after the export") {
		t.Error(err)
	}
}

func TestCallIDsFitTheModel(t *testing.T) {
	c := &conversation{callIDs: map[string]bool{}}
	seen := map[string]bool{}
	for _, source := range []string{"call_1|fc_1", "call_1|fc_2", strings.Repeat("x", 65), "with space", "|fc"} {
		id := c.callID(source)
		if len(id) > mostCallID || !plainCallID.MatchString(id) || seen[id] {
			t.Errorf("%q became %q", source, id)
		}
		seen[id] = true
	}
	if !seen["call_1"] {
		t.Errorf("%v", seen)
	}
}

func TestSecretsAreNotImported(t *testing.T) {
	o := nothingOld()
	o.remember(payload(t, `{"message_id": "m", "remote_event_id": "a", "payload": {"kind": "OTHER", "note": "`+secret+`"}}`))
	o.tools["b"] = toolCall{Status: "ERROR", Document: payload(t, `{"error": {"type": "ReadError", "reason": "bad `+secret+`", "category": "TOOL_EXECUTION"}}`)}
	entries := convert(t, o, list(t,
		says("a", "user.message", "key "+secret), says("1", "agent.message", "it is "+secret),
		uses("b", "save", `{"url": "`+secret+`", "n": 12345678901234567890.10}`), returns("2", "b", "got "+secret),
		`{"id":"c","type":"agent.tool_use","name":"bash","input":{"list":["echo `+secret+`"]}}`,
	))
	p, err := newKeys().plan(entries, cleaned, 1000)
	must(t, err)
	text := lines(t, p.messages)
	if strings.Contains(text, secret) || strings.Count(text, "[REDACTED]") < 6 {
		t.Error(text)
	}
}

func TestTextsThatPostgresRefusesAreRepaired(t *testing.T) {
	entries := convert(t, nothingOld(), list(t, `{"id":"a","type":"user.message","content":"zero \u0000 half \ud800"}`, says("b", "agent.message", "ok")))
	p, err := newKeys().plan(entries, cleaned, 1000)
	must(t, err)
	var content rows.InputContent
	must(t, json.Unmarshal(p.messages[0].Content, &content))
	if _, err := record.Decode(p.messages[0].Content); err != nil || !strings.Contains(*content.Text, "zero ") {
		t.Errorf("%q %v", *content.Text, err)
	}
}
