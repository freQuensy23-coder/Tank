//go:build integration

package inbox

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/agent/session"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

func (w *world) told(id int64) string {
	w.t.Helper()
	got, err := w.inbox.Message(w.ctx(), id)
	must(w.t, err)
	return got
}

func (w *world) delivered(question string, messageID int64) {
	w.t.Helper()
	w.exec(`UPDATE tank.telegram_messages SET status = 'SENT', message_id = $2, sent_at = now() WHERE dedup_key = 'answer:' || $1::text || ':0'`,
		question, messageID)
}

func TestPort_alerts_follow_ups_are_unchanged_and_ops_needs_its_configured_chat(t *testing.T) {
	w := newWorld(t)
	w.card("E1", 1, 55, ptr("S1"), `{"text":"Карта"}`)
	w.given("I1", "S2", "item:I1", true)
	w.opsCard("I1", 55)
	id := w.receive(message(alertsChat, 9, 55, object{"text": "Почему не шорт?"}))
	w.handle()
	same(t, w.state(id), "HANDLED S1 E1 - - 0")
	if got := w.told(number64(t, id)); strings.Contains(got, "Tank Ops") || !strings.Contains(got, "Карта") {
		t.Fatal(got)
	}
	reply := message(opsChat, 30, 55, object{"text": "Почему?"})
	w.inbox.OpsChat = 0
	same(t, w.receive(reply), "")
	w.inbox.OpsChat = opsChat
	id = w.receive(reply)
	w.inbox.OpsChat = 0
	w.handle()
	same(t, w.state(id), "HANDLED - - - - 0")
	same(t, w.answers(id), "")
}

func TestAnOpsChatThatIsAlsoTheAlertsChatCountsAsAlerts(t *testing.T) {
	w := newWorld(t)
	w.inbox.OpsChat = alertsChat
	id := w.receive(message(alertsChat, 9, 999, object{"text": "Почему?"}))
	w.handle()
	same(t, w.answers(id), noSessionText)
	sheet := w.proposal(7)
	w.exec(`UPDATE tank.telegram_messages SET chat_id = $1 WHERE kind = 'SHEET_PROPOSAL'`, alertsChat)
	clicked := click(10, sheet, 7)
	clicked["callback_query"].(object)["message"].(object)["chat"] = object{"id": alertsChat}
	w.updates = []object{clicked}
	w.pollOnce()
	same(t, w.sheetState(sheet), "PROPOSED 0")
	same(t, w.called("getChatMember"), 0)
}

func TestPort_ops_reply_about_archived_session_gets_only_the_reason(t *testing.T) {
	w := newWorld(t)
	w.given("I4", "S1", "item:I4", true)
	w.exec(`UPDATE tank.items SET status = 'DONE' WHERE item_id = 'I4'`)
	w.end("S1", "CLOSED")
	w.opsCard("I4", 704)
	id := w.receive(message(opsChat, 34, 704, object{"text": "Почему не опубликовали?"}))
	w.handle()
	same(t, w.answers(id), session.ClosedText(7))
	same(t, w.state(id), "REFUSED S1 E1 I4 ARCHIVED 0")
	same(t, w.inputs(), "")
	same(t, w.list(`SELECT chat_id || ' ' || reply_to FROM tank.telegram_messages WHERE kind = 'ANSWER'`), fmt.Sprintf("%d 34", opsChat))
}

func TestPort_reply_to_an_ops_answer_continues_the_same_session(t *testing.T) {
	w := newWorld(t)
	w.given("I2", "S2", "item:I2", true)
	w.opsCard("I2", 700)
	first := w.receive(message(opsChat, 30, 700, object{"text": "Почему не опубликовали?"}))
	w.handle()
	w.tx(func(ctx context.Context, tx store.Tx) error {
		return w.inbox.Record(ctx, tx, number64(t, first), "Ниже порога.", true)
	})
	w.delivered(first, 1001)
	for i, replied := range []int64{700, 1001} {
		id := w.receive(message(opsChat, 35+int64(i), replied, object{"text": "А какие токены?"}))
		w.handle()
		same(t, w.state(id), "HANDLED S2 E2 I2 - 0")
		about := strings.Contains(w.told(number64(t, id)), "Вопрос задан в чате Tank Ops о материале I2; ответ уйдёт туда же.")
		same(t, about, replied == 700)
	}
}

func TestPort_ops_reply_about_jev_filtered_item_states_only_the_reason(t *testing.T) {
	w := newWorld(t)
	w.exec(`UPDATE tank.items SET status = 'FILTERED_OUT' WHERE item_id = 'I3'`)
	w.opsCard("I3", 701)
	first := w.receive(message(opsChat, 31, 701, object{"text": "Почему?"}))
	w.handle()
	w.delivered(first, 1001)
	second := w.receive(message(opsChat, 32, 1001, object{"text": "А какой был порог?"}))
	w.handle()
	for _, id := range []string{first, second} {
		same(t, w.answers(id), opsFilteredText)
		same(t, w.state(id), "REFUSED - - I3 JEV_REJECTED 0")
	}
	same(t, w.inputs(), "")
}

func TestPort_ops_messages_that_are_not_replies_to_tank_are_ignored(t *testing.T) {
	w := newWorld(t)
	human := message(opsChat, 41, 40, object{"text": "Согласен"})
	human["reply_to_message"].(object)["from"] = object{"id": 43}
	same(t, w.receive(message(opsChat, 40, 0, object{"text": "Всем привет"})), "")
	ignored := w.receive(human)
	unknown := w.receive(message(opsChat, 42, 55, object{"text": "Почему?"}))
	w.handle()
	same(t, w.state(ignored), "HANDLED - - - - 0")
	same(t, w.answers(ignored), "")
	same(t, w.answers(unknown), opsUnmatchedText)
	same(t, w.inputs(), "")
}

func TestPort_ops_follow_ups_survive_restart_and_redelivery_without_double_answers(t *testing.T) {
	w := newWorld(t)
	w.given("I2", "S2", "item:I2", true)
	w.opsCard("I2", 700)
	w.exec(`UPDATE tank.items SET status = 'FILTERED_OUT' WHERE item_id = 'I3'`)
	w.opsCard("I3", 701)
	w.updates = []object{
		{"update_id": 1, "message": message(opsChat, 30, 700, object{"text": "Почему?"})},
		{"update_id": 2, "message": message(opsChat, 31, 701, object{"text": "Почему?"})},
	}
	for range 3 {
		var err error
		w.handler, err = NewHandler(HandlerDeps{Inbox: w.inbox, Sessions: w.sessions})
		must(t, err)
		w.receiver, err = NewReceiver(ReceiverDeps{Inbox: w.inbox, TokenSheets: w.sheets, Stored: w.handler.Wake})
		must(t, err)
		w.pollOnce()
		w.handle()
	}
	same(t, w.list(`SELECT count(*)::text FROM tank.telegram_messages WHERE direction = 'IN'`), 2)
	same(t, w.list(`SELECT content->>'text' FROM tank.telegram_messages WHERE kind = 'ANSWER'`), opsFilteredText)
	same(t, w.list(`SELECT count(*)::text FROM tank.agent_messages WHERE dedup_key LIKE 'telegram:%'`), 1)
}

func TestPort_rich_card_reference_and_rich_question_continue_original_session(t *testing.T) {
	w := newWorld(t)
	card := object{"blocks": []object{{"type": "paragraph", "text": []any{object{"type": "bold", "text": "MAJOR"}, " — UNI launch"}}}}
	body, err := json.Marshal(object{"text": "Другой текст", "rich_message": card})
	must(t, err)
	w.card("E1", 1, 55, ptr("S1"), string(body))
	asked := message(alertsChat, 9, 55, object{"rich_message": object{"blocks": []object{{
		"type": "paragraph", "text": []any{object{"type": "bold", "text": "Почему"}, " не оценён масштаб?"},
	}}}})
	id := w.receive(asked)
	w.handle()
	same(t, w.state(id), "HANDLED S1 E1 - - 0")
	same(t, w.told(number64(t, id)), "Пришёл фоллоуап через Telegram на сообщение с текстом:\nMAJOR — UNI launch\n\n"+
		"Почему не оценён масштаб?\n\n"+closingLine)
}

func TestPort_card_reply_ignores_deliveries_recorded_for_another_chat(t *testing.T) {
	w := newWorld(t)
	w.card("E1", 1, 55, ptr("S1"), `{"text":"x"}`)
	w.card("E2", 1, 77, ptr("S2"), `{"text":"x"}`)
	w.exec(`UPDATE tank.telegram_messages SET chat_id = -100999 WHERE message_id = 77`)
	other := w.receive(message(alertsChat, 200, 77, object{"text": "Почему?"}))
	ours := w.receive(message(alertsChat, 201, 55, object{"text": "Почему?"}))
	w.handle()
	same(t, w.answers(other), noSessionText)
	same(t, w.state(ours), "HANDLED S1 E1 - - 0")
}

func TestASessionClosedWhileTheQuestionWaitsRefusesIt(t *testing.T) {
	w := newWorld(t)
	w.card("E1", 1, 100, ptr("S1"), `{"text":"x"}`)
	id := w.receive(message(alertsChat, 200, 100, object{"text": "Почему?"}))
	done := make(chan struct{})
	w.tx(func(ctx context.Context, tx store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE tank.agent_sessions SET status = 'CLOSED', closed_at = now() WHERE session_id = 'S1'`)
		must(t, err)
		go func() {
			defer close(done)
			w.handle()
		}()
		w.waitForLock()
		return nil
	})
	<-done
	same(t, w.answers(id), session.ClosedText(7))
	same(t, w.state(id), "REFUSED S1 E1 - ARCHIVED 0")
	same(t, w.inputs(), "")
}

func TestATextThatPostgresCannotStoreIsCleaned(t *testing.T) {
	w := newWorld(t)
	w.card("E1", 1, 100, ptr("S1"), `{"text":"Карта"}`)
	raw := fmt.Sprintf(`{"message_id":200,"chat":{"id":%d},"text":"a\u0000b\ud83dc","reply_to_message":{"message_id":100}}`, alertsChat)
	must(t, w.receiver.receive(w.ctx(), contracts.RawUpdate{ID: 1, Message: json.RawMessage(raw)}))
	w.handle()
	same(t, w.list(`SELECT status FROM tank.telegram_messages WHERE direction = 'IN'`), rows.TelegramHandled)
}

func TestButtonsStayWhenTheAnswerToTheClickDidNotArrive(t *testing.T) {
	w := newWorld(t)
	sheet := w.proposal(7)
	w.on("getChatMember", func(object) (int, string) { return http.StatusOK, `{"ok":true,"result":{"status":"creator"}}` })
	w.on("answerCallbackQuery", func(object) (int, string) { return http.StatusBadGateway, "<html>" })
	w.updates = []object{click(10, sheet, 7)}
	w.pollOnce()
	same(t, w.sheetState(sheet), "APPROVED 9")
	same(t, w.called("editMessageReplyMarkup"), 0)
	same(t, w.receiver.offset, 11)
}
