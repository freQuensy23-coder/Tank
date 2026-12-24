//go:build integration

package inbox

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/agent/session"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestRoutingFindsTheSessionOfEveryKindOfMessage(t *testing.T) {
	w := newWorld(t)
	w.exec(`INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, closed_at, sheet_revisions, model, prompt_version)
VALUES ('S0', 'E1', 'FAILED', now() + interval '1 day', now(), now(), '{}', 'm', 'p')`)
	w.card("E1", 1, 100, ptr("S2"), `{"text":"Карта"}`)
	w.card("E1", 2, 101, nil, `{"text":"Карта без сессии"}`)
	w.given("I1", "S1", "item:I1:2", true)
	w.opsCard("I1", 102)
	w.exec(`UPDATE tank.items SET status = 'DONE', session_id = 'S2' WHERE item_id = 'I2'`)
	w.opsCard("I2", 103)
	w.sent(rows.TelegramAnswer, alertsChat, 104, ptr("E1"), nil, ptr("S1"), rows.AnswerContent{Text: "a"})
	w.sent(rows.TelegramFile, opsChat, 105, ptr("E1"), nil, ptr("S1"), rows.FileContent{Filename: "f"})
	w.sent(rows.TelegramAnswer, opsChat, 106, nil, ptr("I1"), nil, rows.AnswerContent{Text: "refusal"})
	for i, c := range []struct {
		chat, replied int64
		session       string
	}{
		{alertsChat, 100, "S2 E2 -"},
		{alertsChat, 101, "S1 E1 -"},
		{opsChat, 102, "S1 E1 I1"},
		{opsChat, 103, "S2 E2 I2"},
		{alertsChat, 104, "S1 E1 -"},
		{opsChat, 105, "S1 E1 -"},
		{opsChat, 106, "S1 E1 I1"},
	} {
		id := w.receive(message(c.chat, 200+int64(i), c.replied, object{"text": "Почему?"}))
		w.handle()
		same(t, w.state(id), "HANDLED "+c.session+" - 0")
		if !strings.HasSuffix(w.inputs(), c.session[:2]+" telegram:"+id) {
			t.Fatalf("reply to %d: %s", c.replied, w.inputs())
		}
		same(t, w.answers(id), "")
	}
	same(t, w.called("sendChatAction"), 7)
	own := w.receive(message(opsChat, 300, 202, object{"text": "Ещё"}))
	w.handle()
	same(t, w.state(own), "HANDLED S1 E1 I1 - 0")
}

func TestRoutingRefusesWithTheReason(t *testing.T) {
	w := newWorld(t)
	for i, c := range []struct{ status, session string }{
		{"FILTERED_OUT", ""}, {"NEW", ""}, {"FAILED", ""}, {"EXPIRED", ""}, {"DONE", ""}, {"WITH_AGENT", "S1"},
	} {
		item := fmt.Sprintf("I%d", i+1)
		w.exec(`UPDATE tank.items SET status = $2 WHERE item_id = $1`, item, c.status)
		w.opsCard(item, 100+int64(i))
		if c.session != "" {
			w.given(item, c.session, "item:"+item, false)
		}
	}
	w.sent(rows.TelegramNotice, opsChat, 110, nil, nil, nil, rows.NoticeContent{Text: "heartbeat"})
	w.card("E3", 1, 111, nil, `{"text":"x"}`)
	for i, c := range []struct {
		chat, replied int64
		text, state   string
	}{
		{opsChat, 100, opsFilteredText, "REFUSED - - I1 JEV_REJECTED 0"},
		{opsChat, 101, opsWaitingText, "REFUSED - - I2 NOT_YET_RECEIVED 0"},
		{opsChat, 102, "Продолжить нельзя: агент не получал этот материал (ошибка обработки). Сессии по нему нет.", "REFUSED - - I3 PROCESSING_FAILED 0"},
		{opsChat, 103, "Продолжить нельзя: агент не получал этот материал (истёк срок обработки). Сессии по нему нет.", "REFUSED - - I4 PROCESSING_EXPIRED 0"},
		{opsChat, 104, opsLostText, "REFUSED - - I5 SESSION_NOT_FOUND 0"},
		{opsChat, 105, opsWaitingText, "REFUSED - - I6 NOT_YET_RECEIVED 0"},
		{opsChat, 110, opsUnmatchedText, "REFUSED - - - UNMATCHED 0"},
		{opsChat, 999, opsUnmatchedText, "REFUSED - - - UNMATCHED 0"},
		{alertsChat, 999, noSessionText, "REFUSED - - - UNMATCHED 0"},
		{alertsChat, 111, noSessionText, "REFUSED - - - UNMATCHED 0"},
	} {
		id := w.receive(message(c.chat, 200+int64(i), c.replied, object{"text": "Почему?"}))
		w.handle()
		same(t, w.answers(id), c.text)
		same(t, w.state(id), c.state)
		same(t, w.list(`SELECT concat_ws(' ', dedup_key, chat_id, reply_to, content->>'part', content->>'parts') FROM tank.telegram_messages
WHERE kind = 'ANSWER' AND content->>'question' = @p1`, id), fmt.Sprintf("answer:%s:0 %d %d 0 1", id, c.chat, 200+i))
	}
	same(t, w.inputs(), "")
	same(t, w.called("sendChatAction"), 0)
}

func TestMessagesThatAskNothingAreNotStoredOrStaySilent(t *testing.T) {
	w := newWorld(t)
	w.card("E1", 1, 100, ptr("S1"), `{"text":"x"}`)
	for i, m := range []object{
		message(alertsChat, 200, 0, object{"text": "просто текст"}),
		message(alertsChat, 201, 100, object{"new_chat_title": "x"}),
		message(alertsChat, 202, 100, object{"text": "x", "forward_origin": object{"type": "user"}}),
		message(-5, 203, 100, object{"text": "чужой чат"}),
		{"message_id": 204, "text": "x"},
		{"text": "x"},
	} {
		raw := m
		if raw["chat"] == nil {
			raw["chat"] = object{"id": -5}
		}
		if raw["message_id"] == nil {
			raw["message_id"] = 205 + i
		}
		same(t, w.receive(raw), "")
	}
	stranger := message(alertsChat, 210, 999, object{"text": "людям"})
	stranger["reply_to_message"].(object)["from"] = object{"id": 9}
	id := w.receive(stranger)
	w.handle()
	same(t, w.state(id), "HANDLED - - - - 0")
	same(t, w.answers(id), "")

	imported := w.insert(`INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, content, status, created_at, next_attempt_at)
VALUES ('IN', 'QUESTION', 'in:55:1', 55, 1, '{"message":{"text":"x"}}', 'NEW', $1, $1) RETURNING id`, testkit.Now())
	w.handle()
	same(t, w.state(text(imported)), "HANDLED - - - - 0")
}

func TestTheSameUpdateTwiceIsOneQuestion(t *testing.T) {
	w := newWorld(t)
	w.card("E1", 1, 100, ptr("S1"), `{"text":"x"}`)
	asked := message(alertsChat, 200, 100, object{"text": "Почему?"})
	id := w.receive(asked)
	same(t, w.receive(asked), id)
	w.handle()
	same(t, w.receive(asked), id)
	w.handle()
	same(t, w.inputs(), "S1 telegram:"+id)

	other := message(alertsChat, 201, 100, object{"text": "Ещё?"})
	done := make(chan string, 8)
	for range cap(done) {
		go func() { done <- w.receive(other) }()
	}
	first := <-done
	for range cap(done) - 1 {
		same(t, <-done, first)
	}
	w.handle()
	same(t, w.inputs(), "S1 telegram:"+id+" | S1 telegram:"+first)
}

func TestTheQuestionAndItsRowAreOneTransaction(t *testing.T) {
	w := newWorld(t)
	w.card("E1", 1, 100, ptr("S1"), `{"text":"x"}`)
	id := w.receive(message(alertsChat, 200, 100, object{"text": "Почему?"}))
	admin := testkit.Admin(t, w.env.Store)
	change := func(sql string) {
		_, err := admin.Exec(w.ctx(), sql)
		must(t, err)
	}
	change(`CREATE FUNCTION tank.broken() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'broken'; END $$`)
	change(`CREATE TRIGGER broken BEFORE UPDATE OF session_id ON tank.telegram_messages FOR EACH ROW
WHEN (NEW.status = 'HANDLED') EXECUTE FUNCTION tank.broken()`)
	w.handle()
	same(t, w.inputs(), "")
	same(t, strings.HasSuffix(w.state(id), " 1"), true)
	change(`DROP TRIGGER broken ON tank.telegram_messages`)
	w.clock.Advance(firstDelay)
	w.handle()
	same(t, w.inputs(), "S1 telegram:"+id)
	same(t, strings.HasPrefix(w.state(id), "HANDLED S1 E1"), true)
}

func TestAMessageSettledMeanwhileIsNotPassedTwice(t *testing.T) {
	w := newWorld(t)
	w.card("E1", 1, 100, ptr("S1"), `{"text":"x"}`)
	id := w.receive(message(alertsChat, 200, 100, object{"text": "Почему?"}))
	row, err := telegramdb.Get(w.ctx(), w.env.Store, number64(t, id))
	must(t, err)
	done := make(chan error, 1)
	w.tx(func(ctx context.Context, tx store.Tx) error {
		if _, err := telegramdb.SetIncoming(ctx, tx, row.ID, rows.TelegramHandled, nil, nil, nil, ""); err != nil {
			return err
		}
		go func() { done <- w.handler.handle(w.ctx(), *row) }()
		w.waitForLock()
		return nil
	})
	if err := <-done; !errors.Is(err, errSettled) {
		t.Fatal(err)
	}
	same(t, w.inputs(), "")
}

func TestClosedAndFailedSessions(t *testing.T) {
	w := newWorld(t)
	w.card("E1", 1, 100, ptr("S1"), `{"text":"x"}`)
	w.card("E2", 1, 101, ptr("S2"), `{"text":"x"}`)
	w.end("S1", "CLOSED")
	document := object{"document": object{"file_id": "F", "file_name": "a.txt"}}
	id := w.receive(message(alertsChat, 200, 100, document))
	w.handle()
	same(t, w.answers(id), session.ClosedText(7))
	same(t, w.state(id), "REFUSED S1 E1 - ARCHIVED 0")
	same(t, w.called("getFile"), 0)

	w.end("S2", "FAILED")
	id = w.receive(message(alertsChat, 201, 101, object{"text": "Почему?"}))
	w.handle()
	same(t, w.state(id), "HANDLED S2 E2 - - 0")
	same(t, w.list(`SELECT status FROM tank.agent_sessions WHERE session_id = 'S2'`), "OPEN")

	w.end("S2", "FAILED")
	w.exec(`INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
VALUES ('S9', 'E2', 'OPEN', now(), now(), '{}', 'm', 'p')`)
	id = w.receive(message(alertsChat, 202, 101, object{"text": "Почему?"}))
	w.handle()
	same(t, w.state(id), "HANDLED S9 E2 - - 0")
}

func TestAMessageThatKeepsFailingIsSetAsideWithoutBlockingTheOthers(t *testing.T) {
	w := newWorld(t)
	w.card("E1", 1, 100, ptr("S1"), `{"text":"x"}`)
	w.on("getFile", refusing(http.StatusBadGateway))
	id := w.receive(message(alertsChat, 200, 100, object{"document": object{"file_id": "F", "file_name": "a.txt"}}))
	next := w.receive(message(alertsChat, 201, 100, object{"text": "Почему?"}))
	w.handle()
	same(t, w.state(next), "HANDLED S1 E1 - - 0")
	for i, wait := range []time.Duration{15, 30, 60, 120} {
		same(t, w.state(id), fmt.Sprintf("NEW - - - RuntimeError %d", i+1))
		w.clock.Advance(wait*time.Second - time.Millisecond)
		w.handle()
		same(t, w.state(id), fmt.Sprintf("NEW - - - RuntimeError %d", i+1))
		w.clock.Advance(time.Millisecond)
		w.handle()
	}
	same(t, w.state(id), "REFUSED - - - RuntimeError 5")
	same(t, w.answers(id), notHandledText)
	same(t, w.list(`SELECT concat_ws(' ', chat_id, reply_to, status) FROM tank.telegram_messages
WHERE kind = 'ANSWER' AND content->>'question' = @p1`, id), fmt.Sprintf("%d 200 PENDING", alertsChat))
	w.clock.Advance(mostDelay)
	w.handle()
	same(t, w.answers(id), notHandledText)
	if strings.Contains(w.logs.String(), "secret text") {
		t.Fatal(w.logs.String())
	}
}

func TestOnlyAReaderOfTankHearsThatAMessageWasNotHandled(t *testing.T) {
	w := newWorld(t)
	w.card("E1", 1, 100, ptr("S1"), `{"text":"x"}`)
	first := w.receive(message(alertsChat, 200, 100, object{"text": "Почему?"}))
	from := func(m object, id int64) object {
		m["reply_to_message"].(object)["from"] = object{"id": id}
		return m
	}
	big := object{"document": object{"file_id": "F", "file_name": "a.zip", "file_size": uploadLimit + 1}}
	for _, c := range []struct {
		name, id, want string
	}{
		{"a reply to a card", first, notHandledText},
		{"a reply to the reader's own question", w.receive(from(message(alertsChat, 201, 200, object{"text": "Ещё"}), 9)), notHandledText},
		{"a reply to a message of the bot that is not stored", w.receive(message(alertsChat, 202, 999, object{"text": "Ещё"})), notHandledText},
		{"a file that is too large", w.receive(message(alertsChat, 203, 0, big)), notHandledText},
		{"a reply to somebody else", w.receive(from(message(alertsChat, 204, 998, object{"text": "людям"}), 9)), ""},
	} {
		row, err := telegramdb.Get(w.ctx(), w.env.Store, number64(t, c.id))
		must(t, err)
		must(t, source{w.handler}.Fail(w.ctx(), *row, "RuntimeError", true, 0))
		if got := w.answers(c.id); got != c.want {
			t.Errorf("%s: %q", c.name, got)
		}
		same(t, w.state(c.id), "REFUSED - - - RuntimeError 1")
		must(t, source{w.handler}.Fail(w.ctx(), *row, "RuntimeError", true, 0))
		if got := w.answers(c.id); got != c.want {
			t.Errorf("%s, recorded twice: %q", c.name, got)
		}
	}
}

func TestAPauseAskedByTelegramIsKept(t *testing.T) {
	w := newWorld(t)
	w.card("E1", 1, 100, ptr("S1"), `{"text":"x"}`)
	w.on("getFile", func(object) (int, string) {
		return 429, `{"ok":false,"error_code":429,"description":"x","parameters":{"retry_after":77}}`
	})
	id := w.receive(message(alertsChat, 200, 100, object{"document": object{"file_id": "F"}}))
	w.handle()
	same(t, w.list(`SELECT extract(epoch FROM next_attempt_at - @p2::timestamptz)::int::text FROM tank.telegram_messages
WHERE id = @p1::text::bigint`, id, w.clock.Now()), "77")
}

func TestAnswersAreRecordedOnceInParts(t *testing.T) {
	w := newWorld(t)
	id := number64(t, w.receive(message(alertsChat, 200, 100, object{"text": "Почему?"})))
	long := strings.Repeat("**жирное**"+strings.Repeat(" слово", 60)+" ", 25)
	w.tx(func(ctx context.Context, tx store.Tx) error { return w.inbox.Record(ctx, tx, id, long, true) })
	parts := `SELECT concat_ws(' ', dedup_key, content->>'part', content->>'parts', coalesce(reply_to::text, '-'),
  (content ? 'entities')::text) FROM tank.telegram_messages WHERE kind = 'ANSWER' ORDER BY id`
	first := w.list(parts)
	same(t, first, fmt.Sprintf("answer:%d:0 0 3 200 true | answer:%d:1 1 3 - true | answer:%d:2 2 3 - true", id, id, id))
	w.tx(func(ctx context.Context, tx store.Tx) error {
		return w.inbox.Record(ctx, tx, id, "другое", false)
	})
	same(t, w.list(parts), first)
	w.tx(func(ctx context.Context, tx store.Tx) error { return w.inbox.Record(ctx, tx, 4242, "x", true) })
	same(t, w.list(parts), first)
}

func TestTwoAnswersAtOnceLeaveOne(t *testing.T) {
	w := newWorld(t)
	id := number64(t, w.receive(message(alertsChat, 200, 100, object{"text": "Почему?"})))
	done := make(chan error, 1)
	w.tx(func(ctx context.Context, tx store.Tx) error {
		if err := w.inbox.Record(ctx, tx, id, "первый", true); err != nil {
			return err
		}
		go func() {
			done <- w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
				return w.inbox.Record(ctx, tx, id, strings.Repeat("второй ", 1000), true)
			})
		}()
		w.waitForLock()
		return nil
	})
	must(t, <-done)
	same(t, w.answers(text(id)), "первый")
}

func TestTheAgentReadsWhatTheReaderAnswered(t *testing.T) {
	w := newWorld(t)
	w.card("E1", 1, 100, ptr("S1"), `{"text":"Старый текст","rich_message":{"blocks":[{"type":"paragraph","text":"Богатая карта"}]}}`)
	w.card("E1", 2, 101, ptr("S1"), `{"text":"Вход: 1 < 2"}`)
	w.given("I1", "S1", "item:I1", true)
	w.opsCard("I1", 102)
	w.sent(rows.TelegramAnswer, alertsChat, 103, nil, nil, ptr("S1"), rows.AnswerContent{Text: "Прошлый ответ"})
	w.sent(rows.TelegramFile, alertsChat, 104, nil, nil, ptr("S1"), rows.FileContent{Filename: "f.csv"})
	w.sent(rows.TelegramFile, alertsChat, 105, nil, nil, ptr("S1"), rows.FileContent{Filename: "f.csv", Caption: "Таблица"})
	w.receive(message(alertsChat, 106, 100, object{"text": "Первый вопрос"}))
	w.handle()
	const head = "Пришёл фоллоуап через Telegram на сообщение с текстом:\n"
	for i, c := range []struct {
		chat, replied int64
		text          string
	}{
		{alertsChat, 100, "Богатая карта"},
		{alertsChat, 101, "Вход: 1 < 2"},
		{opsChat, 102, "Показанный текст\n\nВопрос задан в чате Tank Ops о материале I1; ответ уйдёт туда же."},
		{alertsChat, 103, "Прошлый ответ"},
		{alertsChat, 104, "f.csv"},
		{alertsChat, 105, "Таблица"},
		{alertsChat, 106, "Первый вопрос"},
	} {
		id := w.receive(message(c.chat, 200+int64(i), c.replied, object{"text": "Почему?"}))
		got, err := w.inbox.Message(w.ctx(), number64(t, id))
		must(t, err)
		same(t, got, head+c.text+"\n\nПочему?\n\n"+closingLine)
	}
	_, err := w.inbox.Message(w.ctx(), 4242)
	same(t, err, "Follow-up question does not exist")
}

func TestARefusalForAQuestionOfAnUnknownSession(t *testing.T) {
	w := newWorld(t)
	id := w.receive(message(alertsChat, 200, 100, object{"text": "Почему?"}))
	row, err := telegramdb.Get(w.ctx(), w.env.Store, number64(t, id))
	must(t, err)
	asked, err := read(*row)
	must(t, err)
	must(t, w.handler.ask(w.ctx(), asked, target{session: ptr("gone")}))
	same(t, w.answers(id), session.GoneText)
	same(t, w.state(id), "REFUSED - - - NO_SESSION 0")
}
