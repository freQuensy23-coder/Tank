//go:build integration

package inbox

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func (w *world) proposal(message int64) (sheet string) {
	w.t.Helper()
	token := w.list(`SELECT 'uniswap:UNI'`)
	w.exec(`INSERT INTO tank.token_sheets (token_id, revision, base_revision, status, markdown, created_at)
VALUES ($1, 1, 0, 'APPROVED', 'old', now())`, token)
	sheet = w.list(`INSERT INTO tank.token_sheets (token_id, base_revision, status, markdown, created_at)
VALUES ('uniswap:UNI', 1, 'PROPOSED', 'new', now()) RETURNING sheet_id::text`)
	w.exec(`INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, sheet_id, status, created_at, sent_at)
VALUES ('OUT', 'SHEET_PROPOSAL', 'sheet:' || $1::text, $2, $3, $1::text::bigint, 'SENT', now(), now())`, sheet, opsChat, message)
	return sheet
}

func click(id int, sheet string, message int64) object {
	return object{"update_id": id, "callback_query": object{
		"id": "cb", "data": "tc:approve:" + sheet, "from": object{"id": 9},
		"message": object{"message_id": message, "chat": object{"id": opsChat}},
	}}
}

func (w *world) sheetState(sheet string) string {
	w.t.Helper()
	return w.list(`SELECT concat_ws(' ', status, coalesce(decided_by, 0)) FROM tank.token_sheets WHERE sheet_id = @p1::text::bigint`, sheet)
}

func (w *world) pollOnce() {
	w.t.Helper()
	must(w.t, w.receiver.poll(w.ctx()))
}

func TestPort_refused_callback_answer_keeps_the_decision_and_the_poll_cursor_moving(t *testing.T) {
	w := newWorld(t)
	sheet := w.proposal(7)
	w.on("getChatMember", func(object) (int, string) { return 200, `{"ok":true,"result":{"status":"administrator"}}` })
	w.on("answerCallbackQuery", refusing(http.StatusBadRequest))
	w.updates = []object{
		click(10, sheet, 7),
		{"update_id": 11, "message": message(opsChat, 8, 7, object{"text": "hi"})},
	}
	w.pollOnce()
	same(t, w.sheetState(sheet), "APPROVED 9")
	same(t, w.called("editMessageReplyMarkup"), 1)
	same(t, w.receiver.offset, 12)
	same(t, w.list(`SELECT dedup_key FROM tank.telegram_messages WHERE direction = 'IN'`), "in:-1002:8")
}

func TestPort_failing_callback_is_skipped_instead_of_blocking_every_later_poll(t *testing.T) {
	w := newWorld(t)
	sheet := w.proposal(7)
	w.on("getChatMember", refusing(http.StatusBadGateway))
	w.updates = []object{
		click(10, sheet, 7),
		{"update_id": 11, "message": message(opsChat, 8, 7, object{"text": "hi"})},
	}
	w.pollOnce()
	same(t, w.sheetState(sheet), "PROPOSED 0")
	same(t, w.receiver.offset, 12)
	if !strings.Contains(w.logs.String(), "Token-context callback in update 10 failed and was skipped") {
		t.Fatal(w.logs.String())
	}
}

func TestPort_callback_requires_ops_administrator(t *testing.T) {
	w := newWorld(t)
	sheet := w.proposal(7)
	w.on("getChatMember", func(object) (int, string) { return 200, `{"ok":true,"result":{"status":"member"}}` })
	var shown any
	w.on("answerCallbackQuery", func(body object) (int, string) {
		shown = body["text"]
		return 200, `{"ok":true,"result":true}`
	})
	w.updates = []object{click(10, sheet, 7)}
	w.pollOnce()
	same(t, shown, adminOnlyText)
	same(t, w.sheetState(sheet), "PROPOSED 0")
}

func TestAStorageErrorDoesNotConfirmTheBatch(t *testing.T) {
	w := newWorld(t)
	w.updates = []object{
		{"update_id": 10, "message": message(alertsChat, 200, 100, object{"text": "раз"})},
		{"update_id": 11, "message": message(alertsChat, 201, 100, object{"text": "два"})},
	}
	admin := testkit.Admin(t, w.env.Store)
	_, err := admin.Exec(w.ctx(), `ALTER TABLE tank.telegram_messages ADD CONSTRAINT broken CHECK (message_id <> 201)`)
	must(t, err)
	if w.receiver.poll(w.ctx()) == nil {
		t.Fatal("the batch was confirmed")
	}
	same(t, w.receiver.offset, 11)
	_, err = admin.Exec(w.ctx(), `ALTER TABLE tank.telegram_messages DROP CONSTRAINT broken`)
	must(t, err)
	w.pollOnce()
	same(t, w.receiver.offset, 12)
	same(t, w.list(`SELECT dedup_key FROM tank.telegram_messages ORDER BY id`), "in:-1001:200 | in:-1001:201")
}

func TestAButtonBeforeAStorageErrorIsHandledOnce(t *testing.T) {
	w := newWorld(t)
	sheet := w.proposal(7)
	w.on("getChatMember", func(object) (int, string) { return 200, `{"ok":true,"result":{"status":"member"}}` })
	w.updates = []object{
		click(10, sheet, 7),
		{"update_id": 11, "message": message(opsChat, 201, 100, object{"text": "hi"})},
	}
	admin := testkit.Admin(t, w.env.Store)
	_, err := admin.Exec(w.ctx(), `ALTER TABLE tank.telegram_messages ADD CONSTRAINT broken CHECK (message_id <> 201)`)
	must(t, err)
	if w.receiver.poll(w.ctx()) == nil || w.receiver.poll(w.ctx()) == nil {
		t.Fatal("the message was confirmed")
	}
	same(t, w.receiver.offset, 11)
	same(t, w.called("answerCallbackQuery"), 1)
}

func TestASecondPollerIsReportedAndPollingContinues(t *testing.T) {
	w := newWorld(t)
	w.on("getUpdates", refusing(http.StatusConflict))
	stop := w.run(w.receiver.Run)
	testkit.Eventually(t, patience, func() bool { return w.called("getUpdates") >= 2 })
	stop()
	if !strings.Contains(w.logs.String(), "Another process reads the updates of this Telegram bot (HTTP 409)") ||
		strings.Contains(w.logs.String(), "secret text") {
		t.Fatal(w.logs.String())
	}
	same(t, w.clock.slept(cyclePause), true)
}

func TestThePauseAskedByTelegramHoldsPolling(t *testing.T) {
	w := newWorld(t)
	w.on("getUpdates", func(object) (int, string) {
		return 429, `{"ok":false,"error_code":429,"description":"x","parameters":{"retry_after":42}}`
	})
	w.run(w.receiver.Run)
	testkit.Eventually(t, patience, func() bool { return w.clock.slept(42 * time.Second) })
}

type panicking struct{ contracts.TelegramClient }

func (panicking) GetUpdates(context.Context, int64, time.Duration) ([]contracts.RawUpdate, error) {
	panic("private")
}

func TestAPanicWhilePollingIsReported(t *testing.T) {
	w := newWorld(t)
	w.inbox.Client = panicking{}
	w.run(w.receiver.Run)
	testkit.Eventually(t, patience, func() bool { return strings.Contains(w.logs.String(), "Telegram inbox cycle failed") })
	logs := w.logs.String()
	if !strings.Contains(logs, "GetUpdates") || strings.Contains(logs, "private") {
		t.Fatal(logs)
	}
}

func TestWithoutATokenTheReceiverWaits(t *testing.T) {
	w := newWorld(t)
	w.inbox.Client = nil
	ctx, cancel := context.WithCancel(w.ctx())
	cancel()
	if err := w.receiver.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestTheHandlerDrains(t *testing.T) {
	w := newWorld(t)
	must(t, w.handler.Drain(w.ctx()))
	w = newWorld(t)
	w.run(w.handler.Run)
	testkit.Eventually(t, patience, w.handler.Idle)
	must(t, w.handler.Drain(w.ctx()))
}
