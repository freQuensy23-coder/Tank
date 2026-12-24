package sessionimport

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/rows"
)

func TestInputsKeepTheirKeys(t *testing.T) {
	k := newKeys()
	k.questions["q_1"] = 77
	k.reminded = 3
	k.reminders[2] = true
	k.waiting["item:W"] = true
	k.waiting["telegram:77"] = true
	for _, c := range []struct {
		name, payload string
		answered      bool
		key, content  string
	}{
		{"item", `{"kind":"NEW_ITEM","item_id":"I","event_id":"E"}`, true, "item:I", `{"kind":"NEW_ITEM","item_id":"I","event_id":"E"}`},
		{"item again", `{"kind":"ITEM_ADDED","item_id":"I"}`, true, "item:I:1", `{"kind":"ITEM_ADDED","item_id":"I"}`},
		{"reanalysis", `{"kind":"ITEM_ADDED","item_id":"I","reanalysis_attempt":2}`, true, "item:I:2", `{"kind":"ITEM_ADDED","item_id":"I","reanalysis_attempt":2}`},
		{"still waiting", `{"kind":"NEW_ITEM","item_id":"W"}`, false, "", ``},
		{"answered and waiting", `{"kind":"NEW_ITEM","item_id":"W"}`, true, "item:W:1", `{"kind":"NEW_ITEM","item_id":"W"}`},
		{
			"reminder", `{"kind":"COMPLETION_REMINDER","item_id":"I","reminded_kind":"NEW_ITEM","attempt":1,"reminder":1,"reminder_limit":2}`, true,
			"reminder:1", `{"kind":"COMPLETION_REMINDER","session_id":"S","item_id":"I","reminded_kind":"NEW_ITEM","attempt":1,"reminder":1,"reminder_limit":2,"turn_seq":0}`,
		},
		{"queued reminder", `{"kind":"COMPLETION_REMINDER","item_id":"I","reminder":2}`, false, "", ``},
		{
			"queued and answered reminder", `{"kind":"COMPLETION_REMINDER","item_id":"I","reminder":2}`, true,
			"openma:queued and answered reminder", `{"kind":"COMPLETION_REMINDER","session_id":"S","item_id":"I","reminded_kind":"","attempt":0,"reminder":2,"reminder_limit":0,"turn_seq":0}`,
		},
		{
			"reminder that was not counted", `{"kind":"COMPLETION_REMINDER","item_id":"I","reminder":4}`, true,
			"openma:reminder that was not counted", `{"kind":"COMPLETION_REMINDER","session_id":"S","item_id":"I","reminded_kind":"","attempt":0,"reminder":4,"reminder_limit":0,"turn_seq":0}`,
		},
		{"waiting question", `{"kind":"USER_QUESTION","question_id":"q_1"}`, false, "", ``},
		{"question", `{"kind":"USER_QUESTION","question_id":"q_1"}`, true, "openma:question", `{"kind":"USER_QUESTION","session_id":"S","question_id":77}`},
		{"lost question", `{"kind":"USER_QUESTION","question_id":"q_2"}`, true, "openma:lost question", `{"kind":"USER_QUESTION","session_id":"S","question_id":0}`},
		{
			"condition", `{"kind":"CONDITION_FIRED","condition":{"cond_id":"C"}}`, true,
			"watch:C", `{"condition":{"cond_id":"C"},"kind":"CONDITION_FIRED","watch_id":"C"}`,
		},
		{"call", `{"kind":"CALL_EXPIRED","call":{"call_id":"L"}}`, true, "call-expired:L", `{"call":{"call_id":"L"},"kind":"CALL_EXPIRED"}`},
		{"milestone", `{"kind":"MILESTONE","milestone":"Vote"}`, true, "openma:milestone", `{"kind":"MILESTONE","milestone":"Vote"}`},
	} {
		in := &input{eventID: c.name, sent: &sentMessage{payload: payload(t, c.payload)}, text: "x"}
		row, kept, err := k.row(in, cleaned, c.answered)
		must(t, err)
		if kept != (c.key != "") {
			t.Errorf("%s: kept %v", c.name, kept)
		}
		if !kept {
			continue
		}
		var content rows.InputContent
		must(t, json.Unmarshal(row.Content, &content))
		var got, want any
		must(t, json.Unmarshal(content.Payload, &got))
		must(t, json.Unmarshal([]byte(c.content), &want))
		same(t, c.name, *row.DedupKey, c.key)
		same(t, c.name, got, want)
	}
}

func TestALongConversationKeepsItsEnd(t *testing.T) {
	long := strings.Repeat("x", 400)
	found := list(t,
		says("1", "user.message", long), says("2", "agent.message", long), says("3", "user.message", "q"),
		says("4", "agent.message", long), uses("5", "a", `{}`), returns("6", "5", long),
		says("7", "user.message", "last"), says("8", "agent.message", "end"),
	)
	for _, c := range []struct {
		keep     int
		replaces int32
	}{{1000, 0}, {250, 2}, {150, 5}, {1, 6}, {0, 7}} {
		p, err := newKeys().plan(convert(t, nothingOld(), found), cleaned, c.keep)
		must(t, err)
		last := p.messages[len(p.messages)-1]
		if *last.ReplacesTo != c.replaces || p.counts.Shortened != (c.replaces > 0) || len(p.messages) != 8 {
			t.Errorf("%d tokens: replaces %d of %d", c.keep, *last.ReplacesTo, len(p.messages))
		}
		if strings.Contains(string(last.Content), "is not shown") != p.counts.Shortened {
			t.Errorf("%s", last.Content)
		}
	}
}
