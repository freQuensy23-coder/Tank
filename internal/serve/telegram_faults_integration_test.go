//go:build integration

package serve_test

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/testkit/botapi"
)

func (w *telegramWorld) texts(chat int64) (found []string) {
	for _, m := range w.bot.Messages(chat) {
		found = append(found, m.Text)
	}
	return found
}

func (w *telegramWorld) row(key string) string {
	return w.text(`SELECT concat_ws(' ', status, attempts, error) FROM telegram_messages WHERE dedup_key = $1`, key)
}

func (w *telegramWorld) becomes(key, want string) {
	w.t.Helper()
	w.until(key+" is "+want, func() bool { return w.row(key) == want })
}

func (w *telegramWorld) queueAnswer(question, part, parts int, session, text, entities string) {
	w.t.Helper()
	w.exec(fmt.Sprintf(`INSERT INTO telegram_messages (direction, kind, dedup_key, chat_id, content, status, created_at, session_id)
VALUES ('OUT', 'ANSWER', 'answer:%[1]d:%[2]d', %[7]d, '{"text":"%[5]s","entities":%[6]s,"question":%[1]d,"part":%[2]d,"parts":%[3]d}', 'PENDING', now(), '%[4]s')`,
		question, part, parts, session, text, entities, alertsChat))
}

func TestCardsSurviveTheFaultsOfTelegram(t *testing.T) {
	w := newTelegramWorld(t)
	w.bot.Fail("sendMessage",
		botapi.Fault{Chat: alertsChat, Status: 502, Raw: "<html><h1>502 Bad Gateway</h1></html>"},
		botapi.Fault{Chat: alertsChat},
		botapi.Fault{Chat: alertsChat, Status: 429, Description: "Too Many Requests: retry after 6", RetryAfter: 6})
	w.queueCard("E1", 1, "FULL", `{"text":"first"}`, true)
	w.queueCard("E1", 2, "UPDATE", `{"text":"held"}`, false)
	w.queueCard("E1", 3, "UPDATE", `{"text":"EXIT now"}`, true)
	p := w.start()
	w.becomes("card:E1:1", "SENT 4")
	w.is("true", `SELECT next_attempt_at > now() + interval '14 minutes' FROM telegram_messages WHERE dedup_key = 'card:E1:2'`)
	p.kill()
	p = w.start()
	w.exec(`UPDATE telegram_messages SET status = 'SUPERSEDED' WHERE dedup_key = 'card:E1:2'`)
	w.becomes("card:E1:3", "SENT 1")
	p.stop()
	if got := w.texts(alertsChat); !slices.Equal(got, []string{"first", "EXIT now"}) {
		t.Errorf("sent: %q", got)
	}
	at := []float64{}
	for _, r := range w.bot.Requests("sendMessage") {
		if strings.Contains(fmt.Sprint(r.Body["text"]), "first") {
			at = append(at, r.At.Seconds())
		}
	}
	if len(at) != 4 || at[3]-at[2] < 6 || at[1]-at[0] < 1 || at[2]-at[1] < 2 {
		t.Errorf("tries at %v", at)
	}
	w.sound()
}

func TestARefusingChatCostsOnlyItsOwnMessages(t *testing.T) {
	w := newTelegramWorld(t)
	w.bot.Refuse(alertsChat, "Forbidden: bot was kicked from the supergroup chat")
	w.queueCard("E1", 1, "FULL", `{"text":"first"}`, true)
	w.queueCard("E2", 1, "FULL", `{"text":"second"}`, true)
	p := w.start()
	w.becomes("card:E1:1", "FAILED 5 HTTP 403")
	w.becomes("card:E2:1", "FAILED 5 HTTP 403")
	w.until("both notices", func() bool {
		all := strings.Join(w.texts(opsChat), "\n")
		return strings.Contains(all, "E1:1") && strings.Contains(all, "E2:1")
	})
	w.bot.Refuse(alertsChat, "")
	w.queueCard("E1", 2, "UPDATE", `{"text":"back"}`, false)
	w.becomes("card:E1:2", "SENT 1")
	p.stop()
	if m := w.bot.Messages(alertsChat); len(m) != 1 || m[0].ReplyTo != 0 {
		t.Errorf("sent: %+v", m)
	}
	w.is("0", `SELECT count(*) FROM calls`)
	w.sound()
}

func TestAnAnswerThatTelegramRejects(t *testing.T) {
	w := newTelegramWorld(t)
	w.queueAnswer(1, 0, 3, "S1", "one", "[]")
	w.queueAnswer(1, 1, 3, "S1", " ", "[]")
	w.queueAnswer(1, 2, 3, "S1", "three", "[]")
	w.queueAnswer(2, 0, 1, "S1", "the next answer", "[]")
	w.queueAnswer(3, 0, 1, "S2", "another session", `[{"type":"text_link","offset":0,"length":7}]`)
	p := w.start()
	w.becomes("answer:2:0", "SENT 1")
	p.stop()
	for key, want := range map[string]string{
		"answer:1:0": "SENT 1", "answer:1:1": "FAILED 5 HTTP 400", "answer:1:2": "FAILED 0 PREVIOUS_PART_FAILED", "answer:3:0": "SENT 1",
	} {
		if got := w.row(key); got != want {
			t.Errorf("%s: %s, want %s", key, got, want)
		}
	}
	if got := w.texts(alertsChat); !slices.Equal(got, []string{"one", "another session", "the next answer"}) {
		t.Errorf("sent: %q", got)
	}
	w.sound()
}

func (w *telegramWorld) touch() {
	w.t.Helper()
	w.exec(`UPDATE telegram_messages SET wanted_rev = wanted_rev + 1, status = 'PENDING', attempts = 0, next_attempt_at = now() WHERE kind = 'ITEM'`)
}

func (w *telegramWorld) edits() int { return len(w.bot.Requests("editMessageText")) }

func TestTheOpsCardThroughRestartsAndDeletion(t *testing.T) {
	w := newTelegramWorld(t)
	settled := func() bool {
		return w.text(`SELECT count(*) FILTER (WHERE status = 'SENT' AND sent_rev = wanted_rev) || '/' || count(*) FROM telegram_messages WHERE kind = 'ITEM'`) == "1/1"
	}
	quiet := func() bool {
		before := len(w.bot.Requests(""))
		if !settled() {
			return false
		}
		time.Sleep(12 * time.Second)
		return settled() && len(w.bot.Requests("")) <= before+1
	}
	p := w.start()
	w.until("the first read of the feeds", func() bool {
		return w.text(`SELECT count(*) FROM feeds WHERE last_ok_at IS NOT NULL`) == "2"
	})
	w.publish(company, "Uniswap <launches> a fee switch & more", "Uniswap <b>launches a fee switch.")
	var card botapi.Message
	w.until("the Ops card", func() bool {
		id := w.text(`SELECT coalesce(max(message_id), 0) FROM telegram_messages WHERE kind = 'ITEM'`)
		for _, m := range w.bot.Messages(opsChat) {
			if strconv.FormatInt(m.ID, 10) == id {
				card = m
			}
		}
		return card.ID != 0
	})
	w.until("a settled card", quiet)
	p.kill()
	p = w.start()
	w.touch()
	w.until("a settled card after a restart", settled)
	final := w.bot.Message(opsChat, card.ID).Text
	refused := w.refusedRequests()
	if len(refused) != 1 || !strings.Contains(refused[0], "message is not modified") {
		t.Errorf("refused: %v", refused)
	}
	before := w.edits()
	w.touch()
	w.until("a settled card without a request", settled)
	if w.edits() != before {
		t.Error("the same text was sent twice")
	}
	p.kill()
	w.bot.Delete(opsChat, card.ID)
	p = w.start()
	before = w.edits()
	for range 2 {
		w.touch()
		w.until("a given up card", func() bool {
			return w.text(`SELECT concat_ws(' ', status, attempts, error) FROM telegram_messages WHERE kind = 'ITEM'`) == "FAILED 1 HTTP 400"
		})
	}
	p.stop()
	if w.edits() != before+2 || !w.bot.Message(opsChat, card.ID).Deleted || final == "" {
		t.Errorf("%d edits, messages %v", w.edits()-before, w.bot.Messages(opsChat))
	}
	w.sound()
}

func TestAnotherReaderOfTheBotAndBrokenPolls(t *testing.T) {
	w := newTelegramWorld(t)
	w.queueCard("E1", 1, "FULL", `{"text":"card"}`, true)
	p := w.start()
	card := w.sentTo(alertsChat, 1)[0].ID
	w.becomes("card:E1:1", "SENT 1")
	w.bot.Fail("getUpdates",
		botapi.Fault{Status: 409, Description: "Conflict: terminated by other getUpdates request; make sure that only one bot instance is running"},
		botapi.Fault{Status: 502, Raw: "<html>"},
		botapi.Fault{Accept: true})
	first := w.bot.Say(alertsChat, reader, card, botapi.Object{"text": "one"})
	second := w.bot.Say(alertsChat, reader, card, botapi.Object{"text": "two"})
	w.until("both questions", func() bool {
		return w.text(`SELECT count(*) FROM telegram_messages WHERE direction = 'IN' AND status = 'HANDLED'`) == "2"
	})
	p.kill()
	third := w.bot.Say(alertsChat, reader, card, botapi.Object{"text": "three"})
	p = w.start()
	w.until("the third question", func() bool {
		return w.text(`SELECT count(*) FROM telegram_messages WHERE direction = 'IN' AND status = 'HANDLED'`) == "3"
	})
	p.stop()
	w.is(fmt.Sprintf("%d,%d,%d", first, second, third), `SELECT string_agg(message_id::text, ',' ORDER BY id) FROM telegram_messages WHERE direction = 'IN'`)
	w.sound()
}

func TestADeletedFirstCardAndLaterCards(t *testing.T) {
	w := newTelegramWorld(t)
	w.queueCard("E1", 1, "FULL", `{"text":"START"}`, true)
	p := w.start()
	card := w.sentTo(alertsChat, 1)[0].ID
	w.becomes("card:E1:1", "SENT 1")
	w.bot.Delete(alertsChat, card)
	w.queueCard("E1", 2, "UPDATE", `{"text":"EXIT"}`, true)
	w.becomes("card:E1:2", "FAILED 5 HTTP 400")
	w.until("the notice", func() bool { return strings.Contains(strings.Join(w.texts(opsChat), "\n"), "E1:2") })
	p.stop()
	w.sound()
}

func TestOrderAndDuplicatesUnderFaultsAndKills(t *testing.T) {
	w := newTelegramWorld(t)
	const kills = 4
	want := map[string]bool{}
	for event := 1; event <= 3; event++ {
		for version := 1; version <= 4; version++ {
			text := fmt.Sprintf("card %d %d", event, version)
			want[text] = true
			w.queueCard(fmt.Sprintf("E%d", event), version, "UPDATE", fmt.Sprintf(`{"text":"%s"}`, text), true)
		}
		for question := 1; question <= 2; question++ {
			for part := range 3 {
				text := fmt.Sprintf("answer %d %d", event, question*10+part)
				want[text] = true
				w.queueAnswer(event*10+question, part, 3, fmt.Sprintf("S%d", event), text, "[]")
			}
		}
	}
	accepted := 0
	for n := range 12 {
		fault := [...]botapi.Fault{{Accept: true}, {Status: 502, Raw: "<html>"}, {Accept: true, Status: 200, Raw: "{\"ok\":tr"}, {}}[n%4]
		fault.Chat = alertsChat
		if fault.Accept {
			accepted++
		}
		w.bot.Fail("sendMessage", fault)
	}
	w.bot.AddChat(botapi.Chat{ID: alertsChat, Name: "alerts"})
	p := w.start()
	for n := 1; n <= kills; n++ {
		w.sentTo(alertsChat, n*6)
		p.kill()
		p = w.start()
	}
	w.until("everything", func() bool {
		return w.text(`SELECT count(*) FROM telegram_messages WHERE kind IN ('CARD','ANSWER') AND status <> 'SENT'`) == "0"
	})
	p.stop()
	last, count := map[string]int{}, 0
	for _, m := range w.bot.Messages(alertsChat) {
		var kind string
		var event, place int
		if _, err := fmt.Sscanf(m.Text, "%s %d %d", &kind, &event, &place); err != nil {
			t.Fatalf("%q: %v", m.Text, err)
		}
		stream := fmt.Sprint(kind, event)
		if place < last[stream] {
			t.Errorf("%q came after %d", m.Text, last[stream])
		}
		if first := last[stream] == 0; first != (m.ReplyTo == 0) && kind == "card" && place > 1 {
			t.Errorf("%q replies to %d", m.Text, m.ReplyTo)
		}
		last[stream] = place
		delete(want, m.Text)
		count++
	}
	if len(want) != 0 || count > 30+accepted+2*kills {
		t.Errorf("%d messages, lost %v", count, want)
	}
	w.sound()
}

func TestRepliesToEveryMessageOfTheBot(t *testing.T) {
	w := newTelegramWorld(t)
	w.queueCard("E1", 1, "FULL", `{"text":"card of one"}`, true)
	w.queueCard("E2", 1, "FULL", `{"text":"card of two"}`, true)
	for part, text := range []string{"part a", "part b", "part c"} {
		w.queueAnswer(900, part, 3, "S1", text, "[]")
	}
	w.queueAnswer(901, 0, 1, "S3", "answer of three", "[]")
	w.exec(`INSERT INTO items (item_id, source_id, external_id, observed_at, status, session_id) VALUES
('I1', 'S14', '1', now(), 'WITH_AGENT', 'S1'), ('I2', 'S14', '2', now(), 'FILTERED_OUT', NULL), ('I3', 'S14', '3', now(), 'NEW', NULL),
('I4', 'S14', '4', now(), 'FAILED', NULL), ('I5', 'S14', '5', now(), 'EXPIRED', NULL), ('I6', 'S14', '6', now(), 'WITH_AGENT', NULL)`)
	w.exec(fmt.Sprintf(`INSERT INTO telegram_messages (direction, kind, dedup_key, chat_id, item_id, status, created_at, message_id, sent_at, sent_rev)
SELECT 'OUT', 'ITEM', 'item:I' || n, %d, 'I' || n, 'SENT', now(), 5000 + n, now(), 1 FROM generate_series(1, 6) n`, opsChat))
	p := w.start()
	asked := map[int64]string{}
	ask := func(chat, to int64, want string) {
		asked[w.bot.Say(chat, reader, to, botapi.Object{"text": "and?", "reply_to_message": botapi.Object{
			"message_id": to, "from": botapi.Object{"id": botID, "is_bot": true}, "chat": botapi.Object{"id": chat},
		}})] = want
	}
	targets := map[string]string{
		"card of one": "HANDLED S1", "part a": "HANDLED S1", "part b": "HANDLED S1", "part c": "HANDLED S1",
		"answer of three": "HANDLED S3", "card of two": "REFUSED S2 ARCHIVED",
	}
	sent := w.sentTo(alertsChat, len(targets))
	w.until("the rows", func() bool {
		return w.text(`SELECT count(*) FROM telegram_messages WHERE chat_id = $1 AND status = 'PENDING'`, alertsChat) == "0"
	})
	for _, m := range sent {
		ask(alertsChat, m.ID, targets[m.Text])
	}
	ask(alertsChat, 4999, "REFUSED UNMATCHED")
	for n, want := range []string{
		"HANDLED S1", "REFUSED JEV_REJECTED", "REFUSED NOT_YET_RECEIVED", "REFUSED PROCESSING_FAILED", "REFUSED PROCESSING_EXPIRED", "REFUSED SESSION_NOT_FOUND",
	} {
		ask(opsChat, int64(5001+n), want)
	}
	w.until("all messages", func() bool {
		return w.text(`SELECT count(*) FROM telegram_messages WHERE direction = 'IN' AND status <> 'NEW'`) == strconv.Itoa(len(asked))
	})
	w.until("all refusals", func() bool {
		return w.text(`SELECT count(*) FROM telegram_messages WHERE kind = 'ANSWER' AND status <> 'SENT'`) == "0"
	})
	for id, want := range asked {
		if got := w.text(`SELECT concat_ws(' ', status, session_id, error) FROM telegram_messages WHERE direction = 'IN' AND message_id = $1`, id); got != want {
			t.Errorf("message %d: %q, want %q", id, got, want)
		}
	}
	var refusal botapi.Message
	for _, m := range w.bot.Messages(alertsChat) {
		if strings.Contains(m.Text, "закрыта после 7 дней") {
			refusal = m
		}
	}
	clear(asked)
	ask(alertsChat, refusal.ID, "")
	w.until("the reply to a refusal", func() bool {
		return w.text(`SELECT count(*) FROM telegram_messages WHERE direction = 'IN' AND status = 'REFUSED' AND reply_to = $1`, refusal.ID) == "1"
	})
	p.stop()
	w.sound()
}

func TestLanesDoNotWaitForEachOtherAndAFullOpsChatLosesNothing(t *testing.T) {
	w := newTelegramWorld(t)
	w.bot.AddChat(botapi.Chat{ID: opsChat, Name: "ops", PerMin: 3})
	w.bot.Fail("sendMessage", botapi.Fault{Chat: alertsChat, Hang: true})
	w.queueCard("E1", 1, "FULL", `{"text":"slow"}`, true)
	w.queueAnswer(1, 0, 1, "S1", "quick", "[]")
	w.exec(`INSERT INTO items (item_id, source_id, external_id, observed_at, status) SELECT 'I' || n, 'S14', n::text, now(), 'FILTERED_OUT' FROM generate_series(1, 4) n`)
	w.exec(fmt.Sprintf(`INSERT INTO telegram_messages (direction, kind, dedup_key, chat_id, item_id, status, created_at)
SELECT 'OUT', 'ITEM', 'item:I' || n, %d, 'I' || n, 'PENDING', now() FROM generate_series(1, 4) n`, opsChat))
	p := w.start()
	w.until("every Ops card", func() bool {
		return w.text(`SELECT count(*) FROM telegram_messages WHERE kind = 'ITEM' AND status <> 'SENT'`) == "0"
	})
	p.stop()
	limited := 0
	for _, r := range w.bot.Requests("sendMessage") {
		if r.Status == 429 {
			limited++
		}
	}
	if limited == 0 || limited > 6 {
		t.Errorf("%d requests over the limit", limited)
	}
	if got := w.texts(alertsChat); len(got) != 1 {
		t.Errorf("alerts: %q", got)
	}
	w.is("4", `SELECT count(DISTINCT message_id) FROM telegram_messages WHERE kind = 'ITEM' AND attempts = 0`)
	w.sound()
}
