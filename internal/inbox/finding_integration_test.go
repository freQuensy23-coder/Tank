//go:build integration

package inbox

import (
	"context"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/tgformat"
)

const outParts = `SELECT concat_ws(' ', dedup_key, content->>'part', content->>'parts', coalesce(reply_to::text, '-'),
  coalesce(session_id, '-'), coalesce(event_id, '-'), coalesce(item_id, '-'), chat_id, status)
FROM tank.telegram_messages WHERE kind = 'ANSWER' ORDER BY id`

func finding(session, callID string) contracts.ToolCall {
	return contracts.ToolCall{Tool: "post_finding", SessionID: session, CallID: callID, EventID: "E1"}
}

func researched(session string) contracts.ToolCall {
	return contracts.ToolCall{Tool: "publish_research", SessionID: session, CallID: "r", EventID: "E1", Trigger: contracts.Research}
}

func (w *world) find(call contracts.ToolCall, text string) (parts int, err error) {
	w.t.Helper()
	err = w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
		parts, err = w.inbox.Finding(ctx, tx, call, text)
		return err
	})
	return parts, err
}

func (w *world) report(call contracts.ToolCall, report record.Record) (parts int, err error) {
	w.t.Helper()
	err = w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
		parts, err = w.inbox.Report(ctx, tx, call, report)
		return err
	})
	return parts, err
}

func fullReport() record.Record {
	return record.Record{
		"class": "MATERIAL", "class_before": "MATERIAL", "class_reason": "One percent of revenue.", "recommendation": "Do nothing.",
		"what_happened": "Issuer **A** signed with B; B has published nothing.", "size": "USD 5M of 500M revenue = 1%.",
		"mechanism": "Fees to stakers.", "who_else": "ONDO wins the flow.", "market": "Price +3% one hour before.", "unknown": "The start date.",
		"verdict": "Not important: 1% of revenue.", "not_verified": "The contract text.", "watch_plan": "Every 30 minutes for 48 h.",
		"more": "Q1. Who pays? A: B.",
	}
}

func refusedAs(t *testing.T, err error, text string) {
	t.Helper()
	if fault.KindOf(err) != "ValueError" || !strings.Contains(err.Error(), text) {
		t.Fatalf("got %v, want %s", err, text)
	}
}

func TestAFindingRepliesToTheFirstDeliveredCard(t *testing.T) {
	w := newWorld(t)
	_, err := w.find(finding("S1", "c1"), "Найдено")
	refusedAs(t, err, "post_finding replies to the first delivered card of the event; no card of this event has been delivered")
	w.card("E1", 1, 100, ptr("S1"), `{"text":"Карта"}`)
	w.exec(`UPDATE tank.telegram_messages SET status = 'PENDING', sent_at = NULL, message_id = NULL WHERE dedup_key = 'card:E1:1'`)
	_, err = w.find(finding("S1", "c1"), "Найдено")
	refusedAs(t, err, "no card of this event has been delivered")
	w.exec(`UPDATE tank.telegram_messages SET status = 'SENT', sent_at = now(), message_id = 100 WHERE dedup_key = 'card:E1:1'`)
	w.card("E1", 2, 101, ptr("S1"), `{"text":"Обновление"}`)
	w.exec(`UPDATE tank.telegram_messages SET sent_at = sent_at + interval '1 minute' WHERE dedup_key = 'card:E1:2'`)

	for _, blank := range []string{"", " \n\t", "\u200b"} {
		_, err := w.find(finding("S1", "c1"), blank)
		refusedAs(t, err, "post_finding needs a text the reader can see")
	}
	parts, err := w.find(finding("S1", "c1"), "**Найдено**: поток 5 млн")
	must(t, err)
	same(t, parts, 1)
	same(t, w.list(outParts), "finding:S1:c1:0 0 1 100 S1 E1 - -1001 PENDING")
	same(t, w.list(`SELECT (content ? 'entities')::text || ' ' || (content->>'text') FROM tank.telegram_messages WHERE kind = 'ANSWER'`),
		"true Найдено: поток 5 млн")

	again, err := w.find(finding("S1", "c1"), "**Найдено**: поток 5 млн")
	must(t, err)
	same(t, again, 1)
	same(t, w.list(outParts), "finding:S1:c1:0 0 1 100 S1 E1 - -1001 PENDING")

	long := strings.Repeat("слово ", tgformat.MessageLimit/6*2+50)
	parts, err = w.find(finding("S1", "c2"), long)
	must(t, err)
	same(t, parts, 3)
	same(t, w.list(outParts), "finding:S1:c1:0 0 1 100 S1 E1 - -1001 PENDING | "+
		"finding:S1:c2:0 0 3 100 S1 E1 - -1001 PENDING | finding:S1:c2:1 1 3 - S1 E1 - -1001 PENDING | "+
		"finding:S1:c2:2 2 3 - S1 E1 - -1001 PENDING")
}

func TestAFindingOfASurvivorWithoutACardRepliesToTheCardOfAnAbsorbedEvent(t *testing.T) {
	w := newWorld(t)
	w.card("E2", 1, 200, ptr("S2"), `{"text":"Карта поглощённого"}`)
	w.card("E3", 1, 300, nil, `{"text":"Карта раннего"}`)
	_, err := w.find(finding("S1", "c1"), "Найдено")
	refusedAs(t, err, "no card of this event has been delivered")
	w.exec(`UPDATE tank.events SET lifecycle = 'MERGED', merged_into = 'E2' WHERE event_id = 'E3'`)
	w.exec(`UPDATE tank.events SET lifecycle = 'MERGED', merged_into = 'E1' WHERE event_id = 'E2'`)
	w.exec(`UPDATE tank.telegram_messages SET sent_at = sent_at - interval '1 hour' WHERE dedup_key = 'card:E3:1'`)
	parts, err := w.find(finding("S1", "c1"), "Найдено")
	must(t, err)
	same(t, parts, 1)
	same(t, w.list(outParts), "finding:S1:c1:0 0 1 200 S1 E1 - -1001 PENDING")

	w.card("E1", 1, 100, ptr("S1"), `{"text":"Своя карта"}`)
	_, err = w.find(finding("S1", "c2"), "Ещё")
	must(t, err)
	same(t, w.list(outParts), "finding:S1:c1:0 0 1 200 S1 E1 - -1001 PENDING | finding:S1:c2:0 0 1 100 S1 E1 - -1001 PENDING")
}

func TestTheResearchReportIsOneReadableReplyPublishedOnce(t *testing.T) {
	w := newWorld(t)
	_, err := w.report(researched("S1"), fullReport())
	refusedAs(t, err, "publish_research replies to the first delivered card of the event; no card of this event has been delivered")
	w.card("E1", 1, 100, ptr("S1"), `{"text":"Карта"}`)

	for _, field := range []string{"what_happened", "size", "mechanism", "who_else", "market", "unknown", "verdict", "recommendation", "not_verified", "watch_plan", "class_reason"} {
		short := fullReport()
		short[field] = "  "
		_, err := w.report(researched("S1"), short)
		refusedAs(t, err, "publish_research needs a visible answer in "+field)
	}
	same(t, w.list(outParts), "")

	parts, err := w.report(researched("S1"), fullReport())
	must(t, err)
	same(t, parts, 1)
	same(t, w.list(outParts), "report:E1:0 0 1 100 S1 E1 - -1001 PENDING")
	same(t, w.list(`SELECT content->>'text' FROM tank.telegram_messages WHERE kind = 'ANSWER'`), strings.Join([]string{
		"DEEP RESEARCH", "LEVEL: MATERIAL\nOne percent of revenue.",
		"VERDICT\nNot important: 1% of revenue.", "WHAT I WOULD DO\nDo nothing.", "WHAT HAPPENED, BOTH SIDES\nIssuer A signed with B; B has published nothing.",
		"HOW BIG\nUSD 5M of 500M revenue = 1%.", "HOW IT REACHES THE TOKEN\nFees to stakers.",
		"WHO ELSE WINS OR LOSES\nONDO wins the flow.",
		"WHAT THE MARKET KNEW AND DID\nPrice +3% one hour before.", "STILL UNKNOWN\nThe start date.", "NOT VERIFIED\nThe contract text.",
		"WATCH PLAN\nEvery 30 minutes for 48 h.", "MORE\nQ1. Who pays? A: B.",
	}, "\n\n"))
	same(t, w.list(`SELECT content->>'class' FROM tank.telegram_messages WHERE kind = 'ANSWER'`), "MATERIAL")

	for _, session := range []string{"S1", "S2"} {
		_, err = w.report(researched(session), fullReport())
		refusedAs(t, err, "The research report of this event has already been published")
	}
	same(t, w.list(outParts), "report:E1:0 0 1 100 S1 E1 - -1001 PENDING")
}

func TestAReportWithoutTheFreeFormIsSplitAtTheTelegramLimit(t *testing.T) {
	text, err := ReportText(record.Record{
		"what_happened": "a", "size": "b", "mechanism": "c", "who_else": "c2", "market": "d", "unknown": "e", "verdict": "f",
		"not_verified": "g", "watch_plan": "h", "more": nil, "recommendation": "r", "class": "MATERIAL", "class_before": "MAJOR",
		"class_reason": "The sum is small.", "card_was_wrong": "The deal is not signed.",
	})
	must(t, err)
	if !strings.HasPrefix(text, "**DEEP RESEARCH**\n\n**LEVEL: was MAJOR, now MATERIAL**\nThe sum is small.\n\n"+
		"**WHAT THE FIRST CARD GOT WRONG**\nThe deal is not signed.\n\n**VERDICT**\nf\n\n**WHAT I WOULD DO**\nr\n\n**WHAT HAPPENED") {
		t.Fatal(text)
	}
	if strings.Contains(text, "MORE") || !strings.HasSuffix(text, "**WATCH PLAN**\nh") {
		t.Fatal(text)
	}
	w := newWorld(t)
	w.card("E1", 1, 100, ptr("S1"), `{"text":"Карта"}`)
	long := fullReport()
	long["more"] = strings.Repeat("слово ", 1000)
	parts, err := w.report(researched("S1"), long)
	must(t, err)
	same(t, parts, 3)
	same(t, w.list(`SELECT concat_ws(' ', dedup_key, coalesce(reply_to::text, '-'), (char_length(content->>'text') <= 4096)::text)
FROM tank.telegram_messages WHERE kind = 'ANSWER' ORDER BY id`),
		"report:E1:0 100 true | report:E1:1 - true | report:E1:2 - true")
}

func TestAReplyToAFindingOrAReportReachesItsSession(t *testing.T) {
	w := newWorld(t)
	w.card("E1", 1, 100, ptr("S2"), `{"text":"Карта"}`)
	_, err := w.find(finding("S1", "c1"), "Найдено")
	must(t, err)
	_, err = w.report(researched("S1"), fullReport())
	must(t, err)
	w.exec(`UPDATE tank.telegram_messages SET status = 'SENT', sent_at = now(), message_id = 300 WHERE dedup_key = 'finding:S1:c1:0'`)
	w.exec(`UPDATE tank.telegram_messages SET status = 'SENT', sent_at = now(), message_id = 301 WHERE dedup_key = 'report:E1:0'`)
	for i, replied := range []int64{300, 301} {
		id := w.receive(message(alertsChat, 400+int64(i), replied, object{"text": "А подробнее?"}))
		w.handle()
		same(t, w.state(id), "HANDLED S1 E1 - - 0")
		if !strings.HasSuffix(w.inputs(), "S1 telegram:"+id) {
			t.Fatal(w.inputs())
		}
	}
}
