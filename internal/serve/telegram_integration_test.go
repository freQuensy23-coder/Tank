//go:build integration

package serve_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/testkit/botapi"
)

const (
	operator = int64(21)
	reader   = int64(22)
)

type telegramWorld struct {
	*world
	bot *botapi.Server
}

func newTelegramWorld(t *testing.T) *telegramWorld {
	t.Helper()
	w := &telegramWorld{world: newSharedWorld(t)}
	front := testkit.Server(t, http.HandlerFunc(func(out http.ResponseWriter, req *http.Request) {
		if req.Header.Get(hostHeader) == "api.telegram.org" {
			w.bot.ServeHTTP(out, req)
			return
		}
		w.serve(out, req)
	}))
	w.settings[childVariable] = strings.TrimPrefix(front.URL, "http://")
	w.bot = botapi.New(t, w.settings["TANK_TELEGRAM_TOKEN"])
	w.bot.AddChat(botapi.Chat{ID: alertsChat, Name: "alerts", PerMin: 20, Members: map[int64]string{operator: "administrator", reader: "member"}})
	w.bot.AddChat(botapi.Chat{ID: opsChat, Name: "ops", PerMin: 20, Members: map[int64]string{operator: "administrator", reader: "member"}})
	w.exec(`INSERT INTO events (event_id, statement, lifecycle, stage, stage_verified, certainty, known_at, last_news_at, class)
SELECT 'E' || n, 'Event <' || n || '> & "more"', 'OPEN', 'LIVE', false, 'LOW', now(), now(), 'LOW' FROM generate_series(1, 3) n`)
	w.exec(`INSERT INTO agent_sessions (session_id, event_id, status, opened_at, last_input_at, closed_at, sheet_revisions, model, prompt_version)
SELECT 'S' || n, 'E' || n, CASE n WHEN 1 THEN 'OPEN' WHEN 2 THEN 'CLOSED' ELSE 'FAILED' END, now(), now(),
  CASE WHEN n > 1 THEN now() END, '{}', 'm', 'p' FROM generate_series(1, 3) n`)
	return w
}

func (w *telegramWorld) queueCard(event string, version int, kind, body string, immediate bool) {
	w.t.Helper()
	w.exec(fmt.Sprintf(`INSERT INTO cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at, session_id)
VALUES ('%s', %d, '%s', 'MAJOR', '{}', '%s', '{}', '{"decisions":{},"milestone_watch_ids":[]}', %t, 'b', now(), 'S%s');
INSERT INTO telegram_messages (direction, kind, dedup_key, chat_id, event_id, card_version, status, created_at)
VALUES ('OUT', 'CARD', 'card:%s:%d', %d, '%s', %d, 'PENDING', now())`,
		event, version, kind, body, immediate, event[1:], event, version, alertsChat, event, version))
}

func (w *telegramWorld) sentTo(chat int64, count int) []botapi.Message {
	w.t.Helper()
	w.until(fmt.Sprintf("%d messages in %d", count, chat), func() bool { return len(w.bot.Messages(chat)) >= count })
	return w.bot.Messages(chat)
}

func (w *telegramWorld) refusedRequests() (found []string) {
	for _, r := range w.bot.Requests("") {
		if r.Status != 200 {
			found = append(found, fmt.Sprintf("%s %d %s", r.Method, r.Status, r.Reason))
		}
	}
	return found
}

func TestEveryKindOfMessageReachesTelegram(t *testing.T) {
	w := newTelegramWorld(t)
	folder := filepath.Join(w.folder, "data", "agent-sessions", "S1", "outbox")
	must(t, os.MkdirAll(folder, 0o700))
	path := filepath.Join(folder, "one")
	must(t, os.WriteFile(path, []byte("a,b\n1,2\n"), 0o600))
	w.queueCard("E1", 1, "FULL", `{"text":"START <UNI>\nWHAT: a & b","rich_message":{"blocks":[{"type":"paragraph","text":{"type":"bold","text":"START <UNI>"}}]}}`, true)
	w.queueCard("E1", 2, "UPDATE", `{"text":"UPDATE <UNI>\nWHAT: a & b"}`, true)
	w.exec(`INSERT INTO token_sheets (token_id, base_revision, status, markdown, reason, created_at) VALUES ('uniswap:UNI', 0, 'PROPOSED', '# Uniswap', 'A <new> fact & more.', now())`)
	question := w.bot.Say(alertsChat, reader, 0, botapi.Object{"text": "not a reply"})
	w.exec(fmt.Sprintf(`INSERT INTO telegram_messages (direction, kind, dedup_key, chat_id, message_id, reply_to, sheet_id, content, status, created_at, session_id) VALUES
('IN', 'QUESTION', 'in:x', %[1]d, %[2]d, NULL, NULL, '{"message":{}}', 'HANDLED', now(), 'S1'),
('OUT', 'ANSWER', 'answer:1:0', %[1]d, NULL, %[2]d, NULL, '{"text":"one bold","entities":[{"type":"bold","offset":4,"length":4}],"question":1,"part":0,"parts":2}', 'PENDING', now(), 'S1'),
('OUT', 'ANSWER', 'answer:1:1', %[1]d, NULL, NULL, NULL, '{"text":"two","question":1,"part":1,"parts":2}', 'PENDING', now(), 'S1'),
('OUT', 'FILE', 'file:S1:c', %[1]d, NULL, %[2]d, NULL, '{"path":"%[4]s","filename":"r.csv","mime":"text/csv","bytes":8,"sha256":"x","caption":"a <b> & c"}', 'PENDING', now(), 'S1'),
('OUT', 'NOTICE', 'heartbeat:2000-01-01', %[3]d, NULL, NULL, NULL, '{"text":"a <b> & \"c\""}', 'PENDING', now(), NULL),
('OUT', 'NOTICE', 'entry-errors:S21:x', %[3]d, NULL, NULL, NULL, '{"text":"see <file>","document":"long text","filename":"entry-errors.txt"}', 'PENDING', now(), NULL),
('OUT', 'SHEET_PROPOSAL', 'sheet:1', %[3]d, NULL, NULL, 1, NULL, 'PENDING', now(), NULL)`, alertsChat, question, opsChat, path))
	w.publish(company, "Uniswap <launches> a fee switch & more", "Uniswap <b>launches a fee switch.")
	p := w.start()
	alerts := w.sentTo(alertsChat, 5)
	ops := w.sentTo(opsChat, 4)
	w.until("the rows", func() bool {
		return w.text(`SELECT count(*) FROM telegram_messages WHERE direction = 'OUT' AND kind <> 'ITEM' AND status <> 'SENT'`) == "0"
	})
	p.stop()
	if refused := w.refusedRequests(); len(refused) > 0 {
		t.Errorf("refused: %v", refused)
	}
	by := map[string]botapi.Message{}
	for _, m := range slices.Concat(alerts, ops) {
		by[strings.SplitN(m.Text, "\n", 2)[0]] = m
		if m.Rich != nil {
			by["rich"] = m
		}
	}
	if m := by["UPDATE <UNI>"]; m.ReplyTo != by["rich"].ID || m.ReplyTo == 0 || !strings.Contains(m.Text, "WHAT: a & b") {
		t.Errorf("the update card: %+v", m)
	}
	if one, two := by["one bold"], by["two"]; one.ReplyTo != question || two.ReplyTo != one.ID || len(one.Entities) != 1 {
		t.Errorf("the answer: %+v %+v", one, two)
	}
	if m := by["a <b> & c"]; m.ReplyTo != question || string(m.File) != "a,b\n1,2\n" || m.Filename != "r.csv" {
		t.Errorf("the file: %+v", m)
	}
	if m := by[`a <b> & "c"`]; m.Method != "sendMessage" || m.Chat != opsChat {
		t.Errorf("the notice: %+v", m)
	}
	if m := by["see <file>"]; string(m.File) != "long text" || m.Filename != "entry-errors.txt" {
		t.Errorf("the document: %+v", m)
	}
	if m := by["A <new> fact & more."]; m.Method != "sendPhoto" || m.Markup == nil {
		t.Errorf("the proposal: %+v", m)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the sent file is still there: %v", err)
	}
	w.sound()
}

func TestEveryWayInIsAnswered(t *testing.T) {
	w := newTelegramWorld(t)
	for n := 1; n <= 3; n++ {
		w.queueCard(fmt.Sprintf("E%d", n), 1, "FULL", fmt.Sprintf(`{"text":"Card %d"}`, n), true)
	}
	w.exec(`INSERT INTO token_sheets (token_id, base_revision, status, markdown, reason, created_at) VALUES ('uniswap:UNI', 0, 'PROPOSED', '# Uniswap', 'A new fact.', now());
INSERT INTO telegram_messages (direction, kind, dedup_key, chat_id, sheet_id, status, created_at) VALUES ('OUT', 'SHEET_PROPOSAL', 'sheet:1', -102, 1, 'PENDING', now())`)
	p := w.start()
	cards := map[string]int64{}
	for _, m := range w.sentTo(alertsChat, 3) {
		cards[m.Text] = m.ID
	}
	proposal := w.sentTo(opsChat, 1)[0].ID

	w.bot.AddFile("small", "report.pdf", []byte("%PDF"), 0)
	w.bot.AddFile("huge", "huge.bin", nil, 30<<20)
	open := w.bot.Say(alertsChat, reader, cards["Card 1"], botapi.Object{"text": "open?"})
	closed := w.bot.Say(alertsChat, reader, cards["Card 2"], botapi.Object{"text": "closed?"})
	failed := w.bot.Say(alertsChat, reader, cards["Card 3"], botapi.Object{"text": "failed?"})
	withFile := w.bot.Say(alertsChat, reader, cards["Card 1"], botapi.Object{"caption": "look", "document": botapi.Object{
		"file_id": "small", "file_unique_id": "us", "file_name": "my report (1).pdf", "mime_type": "application/pdf", "file_size": 4}})
	tooBig := w.bot.Say(alertsChat, reader, cards["Card 1"], botapi.Object{"document": botapi.Object{"file_id": "huge", "file_size": 30 << 20}})
	lying := w.bot.Say(alertsChat, reader, cards["Card 1"], botapi.Object{"document": botapi.Object{"file_id": "huge"}})
	unknown := w.bot.Say(opsChat, reader, proposal, botapi.Object{"text": "why?"})
	w.bot.Say(alertsChat, reader, open, botapi.Object{"text": "between readers"})
	w.bot.Say(alertsChat, reader, 0, botapi.Object{"text": "just talk"})
	w.bot.Say(alertsChat, reader, cards["Card 1"], botapi.Object{"sticker": botapi.Object{"file_id": "x"}})
	w.bot.AddChat(botapi.Chat{ID: 77, Name: "stranger"})
	w.bot.Say(77, 99, 0, botapi.Object{"text": "hello", "reply_to_message": botapi.Object{"message_id": cards["Card 1"], "from": botapi.Object{"id": botID}}})
	w.bot.Update(botapi.Object{"edited_message": botapi.Object{"message_id": open, "chat": botapi.Object{"id": alertsChat}, "text": "changed"}})
	w.bot.Update(botapi.Object{"my_chat_member": botapi.Object{}})
	w.bot.Update(botapi.Object{"message": nil, "callback_query": nil})
	w.bot.Update(botapi.Object{"message": []any{1}})
	w.bot.Update(botapi.Object{"message": botapi.Object{"message_id": "x", "chat": 5}})
	byReader := w.bot.Click(opsChat, reader, proposal, "tc:approve:1")
	elsewhere := w.bot.Click(alertsChat, operator, cards["Card 1"], "tc:approve:1")
	odd := w.bot.Click(opsChat, operator, proposal, "tc:nothing")
	missing := w.bot.Click(opsChat, operator, proposal, "tc:approve:99999999999999999999")
	accepted := w.bot.Click(opsChat, operator, proposal, "tc:agree:1")
	again := w.bot.Click(opsChat, operator, proposal, "tc:approve:1")

	w.until("all updates", func() bool { return w.bot.Unconfirmed() == 0 })
	w.until("all questions", func() bool {
		return w.text(`SELECT count(*) FROM telegram_messages WHERE direction = 'IN' AND status = 'NEW'`) == "0"
	})
	w.until("all refusals", func() bool {
		return w.text(`SELECT count(*) FROM telegram_messages WHERE kind = 'ANSWER' AND status <> 'SENT'`) == "0"
	})
	p.stop()

	state := func(id int64) string {
		return w.text(`SELECT concat_ws(' ', status, session_id, event_id, error) FROM telegram_messages WHERE direction = 'IN' AND message_id = $1`, id)
	}
	researching := w.text(`SELECT session_id FROM agent_sessions WHERE event_id = 'E3' AND status = 'OPEN'`)
	w.is("RESEARCH research:E3 4", `SELECT concat_ws(' ', content -> 'payload' ->> 'kind', dedup_key, priority) FROM agent_messages
WHERE session_id = $1 AND kind = 'INPUT' ORDER BY id LIMIT 1`, researching)
	for id, want := range map[int64]string{
		open: "HANDLED S1 E1", closed: "REFUSED S2 E2 ARCHIVED", failed: "HANDLED " + researching + " E3", withFile: "HANDLED S1 E1",
		tooBig: "REFUSED FILE_TOO_LARGE", lying: "REFUSED FILE_TOO_LARGE", unknown: "REFUSED UNMATCHED",
	} {
		if got := state(id); got != want {
			t.Errorf("message %d: %q, want %q", id, got, want)
		}
	}
	w.is("8", `SELECT count(*) FROM telegram_messages WHERE direction = 'IN'`)
	w.is("FAILED", `SELECT status FROM agent_sessions WHERE session_id = 'S3'`)
	answers := map[int64]string{}
	for _, chat := range []int64{alertsChat, opsChat} {
		for _, m := range w.bot.Messages(chat) {
			if m.ReplyTo != 0 {
				answers[m.ReplyTo] += m.Text
			}
		}
	}
	for id, want := range map[int64]string{
		closed:  "Продолжить нельзя: сессия агента по этому сообщению закрыта после 7 дней без сообщений.",
		tooBig:  "Файл больше 20 МБ, Telegram не даёт боту его скачать. Пришлите файл поменьше.",
		lying:   "Файл больше 20 МБ, Telegram не даёт боту его скачать. Пришлите файл поменьше.",
		unknown: "Не нашёл материал для этого сообщения. Ответьте на сообщение Tank Ops о конкретном материале.",
	} {
		if answers[id] != want {
			t.Errorf("the answer to %d: %q", id, answers[id])
		}
		delete(answers, id)
	}
	if len(answers) > 0 {
		t.Errorf("other answers: %v", answers)
	}
	said := map[string]string{}
	for _, body := range w.bot.Callbacks() {
		said[body["callback_query_id"].(string)] = body["text"].(string)
	}
	for id, want := range map[string]string{
		byReader: "Tank Ops administrator approval required", elsewhere: "Only Tank Ops may apply token context",
		odd: "Invalid token-context action", missing: "Token-context proposal not found", accepted: "Applied: uniswap:UNI",
		again: "This proposal has already been decided",
	} {
		if said[id] != want {
			t.Errorf("the answer to the button: %q, want %q", said[id], want)
		}
	}
	if m := w.bot.Message(opsChat, proposal); m.Markup != nil {
		t.Error("the buttons are still there")
	}
	w.is("1", `SELECT revision FROM token_sheets`)
	found, err := filepath.Glob(filepath.Join(w.folder, "data", "agent-sessions", "S1", "uploads", "*", "*"))
	must(t, err)
	if len(found) != 1 || filepath.Base(found[0]) != "my_report_1_.pdf" {
		t.Errorf("files: %v", found)
	}
	if refused := w.refusedRequests(); len(refused) != 1 || !strings.Contains(refused[0], "file is too big") {
		t.Errorf("refused: %v", refused)
	}
	w.sound()
}
