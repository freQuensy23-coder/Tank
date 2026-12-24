//go:build integration

package inbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/outbox"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func attachment(id string) object {
	return object{"caption": "Смотри", "document": object{"file_id": id, "file_name": "отчёт 1.txt", "mime_type": "text/plain", "file_size": 3}}
}

func (w *world) askWithFile(message64 int64) (id int64) {
	w.t.Helper()
	w.files["F"] = "содержимое"
	w.card("E1", 1, 100, ptr("S1"), `{"text":"Карта"}`)
	id = number64(w.t, w.receive(message(alertsChat, message64, 100, attachment("F"))))
	w.handle()
	return id
}

func TestAReadersFileIsStoredBeforeTheQuestionAndNamedToTheAgent(t *testing.T) {
	w := newWorld(t)
	id := w.askWithFile(200)
	place := filepath.Join(w.env.Data, "agent-sessions", "S1", "uploads", text(id), "1.txt")
	content, err := os.ReadFile(place)
	must(t, err)
	same(t, string(content), "содержимое")
	for path, mode := range map[string]os.FileMode{
		place: 0o644, filepath.Dir(place): 0o755, filepath.Dir(filepath.Dir(place)): 0o755,
		filepath.Join(w.env.Data, "agent-sessions", "S1"): 0o700,
	} {
		info, err := os.Stat(path)
		must(t, err)
		same(t, info.Mode().Perm(), mode)
	}
	same(t, w.list(`SELECT concat_ws(' ', f->>'file_id', f->>'filename', f->>'mime', f->>'size', f->>'path')
FROM tank.telegram_messages, jsonb_array_elements(content->'files') f WHERE id = @p1`, id), "F 1.txt text/plain 20 "+place)
	got, err := w.inbox.Message(w.ctx(), id)
	must(t, err)
	want := fmt.Sprintf("Смотри\n\nПользователь приложил файл 1.txt (20 байт): /workspace/uploads/%d/1.txt.", id)
	if !strings.Contains(got, want) {
		t.Fatal(got)
	}
	found, err := w.inbox.Attachments(w.ctx(), id)
	must(t, err)
	same(t, found, []contracts.Attachment{{Filename: "1.txt", MIME: "text/plain", Path: place, Size: 20}})
	same(t, w.called("getFile"), 1)
}

func TestAFileWhoseSandboxIsGoneIsFetchedAgain(t *testing.T) {
	w := newWorld(t)
	id := w.askWithFile(200)
	folder := filepath.Join(w.env.Data, "agent-sessions", "S1")
	must(t, os.RemoveAll(folder))
	found, err := w.inbox.Attachments(w.ctx(), id)
	must(t, err)
	same(t, found[0].Unavailable, false)
	_, err = os.Stat(found[0].Path)
	must(t, err)

	must(t, os.RemoveAll(folder))
	w.on("getFile", refusing(http.StatusBadGateway))
	if _, err = w.inbox.Attachments(w.ctx(), id); err == nil {
		t.Fatal("a passing failure must be tried again")
	}
	w.on("getFile", refusing(http.StatusBadRequest))
	found, err = w.inbox.Attachments(w.ctx(), id)
	must(t, err)
	same(t, found, []contracts.Attachment{{Filename: "1.txt", MIME: "text/plain", Size: 20, Unavailable: true}})
	got, err := w.inbox.Message(w.ctx(), id)
	must(t, err)
	if !strings.Contains(got, "Пользователь приложил файл 1.txt (20 байт): файл недоступен.") {
		t.Fatal(got)
	}
}

func TestAFileFollowsItsQuestionIntoTheOpenSession(t *testing.T) {
	w := newWorld(t)
	w.end("S1", "FAILED")
	w.exec(`INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
VALUES ('S9', 'E1', 'OPEN', now(), now(), '{}', 'm', 'p')`)
	id := w.askWithFile(200)
	same(t, w.inputs(), "S9 telegram:"+text(id))
	place := filepath.Join(w.env.Data, "agent-sessions", "S1", "uploads", text(id), "1.txt")
	must(t, os.RemoveAll(filepath.Join(w.env.Data, "agent-sessions", "S1")))
	found, err := w.inbox.Attachments(w.ctx(), id)
	must(t, err)
	same(t, found, []contracts.Attachment{{Filename: "1.txt", MIME: "text/plain", Path: place, Size: 20}})
}

func TestImportedFilesWithoutAPathAreFetchedIntoTheSessionFolder(t *testing.T) {
	w := newWorld(t)
	w.files["A"], w.files["B"] = "a", "bb"
	id := w.insert(`INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, session_id, content, status, created_at)
VALUES ('IN', 'QUESTION', 'in:55:1', 55, 1, 'S1', '{"message":{"text":"x"},"files":[{"file_id":"A","filename":"x.txt"},{"file_id":"B","filename":"x.txt"}]}', 'HANDLED', now()) RETURNING id`)
	found, err := w.inbox.Attachments(w.ctx(), id)
	must(t, err)
	uploads := filepath.Join(w.env.Data, "agent-sessions", "S1", "uploads")
	same(t, found[0].Path, filepath.Join(uploads, text(id), "x.txt"))
	same(t, found[1].Path, filepath.Join(uploads, text(id)+"-2", "x.txt"))
	got, err := w.inbox.Message(w.ctx(), id)
	must(t, err)
	if !strings.Contains(got, fmt.Sprintf("(2 байт): /workspace/uploads/%d-2/x.txt.", id)) {
		t.Fatal(got)
	}
}

func TestFilesOver20MiBAreRefused(t *testing.T) {
	w := newWorld(t)
	w.card("E1", 1, 100, ptr("S1"), `{"text":"x"}`)
	large := object{"document": object{"file_id": "F", "file_size": uploadLimit + 1}}
	declared := w.receive(message(alertsChat, 200, 100, large))
	alone := w.receive(message(opsChat, 201, 0, large))
	w.on("getFile", refusing(http.StatusBadRequest))
	unsized := w.receive(message(alertsChat, 202, 100, object{"document": object{"file_id": "F"}}))
	w.handle()
	for _, id := range []string{declared, alone, unsized} {
		same(t, w.answers(id), tooLargeText)
		same(t, w.state(id), "REFUSED - - - FILE_TOO_LARGE 0")
	}
	same(t, w.called("getFile"), 1)
	same(t, w.inputs(), "")
}

func (w *world) startSender() {
	w.t.Helper()
	sender, err := outbox.NewSender(outbox.SenderDeps{
		Store: w.env.Store, Gen: w.inbox.Gen, Clock: w.clock, IDs: clock.SystemIDs{Clock: clock.System{}},
		Log: slog.New(slog.DiscardHandler), Outbox: w.outbox, Client: w.client, OpsCards: opsCards{}, Notices: notices{},
		TokenSheets: w.sheets,
	})
	must(w.t, err)
	w.run(sender.Run)
}

func (w *world) readQuestion() (id int64) {
	w.t.Helper()
	id = number64(w.t, w.receive(message(alertsChat, 200, 100, object{"text": "Файл?"})))
	w.exec(`INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, content) VALUES ('S1', 1, 'INPUT', $1, '{}')`,
		contracts.KeyQuestion(id))
	return id
}

func TestAnAgentFileIsSentOnceAsAReplyToTheQuestion(t *testing.T) {
	w := newWorld(t)
	w.readQuestion()
	var reply string
	w.on("sendDocument", func(body object) (int, string) {
		w.mu.Lock()
		defer w.mu.Unlock()
		reply = fmt.Sprint(body["chat_id"], " ", body["caption"], " ", body["reply_parameters"])
		return 200, `{"ok":true,"result":{"message_id":900}}`
	})
	w.startSender()
	got, err := w.inbox.Send(w.ctx(), "S1", "call/../1", "данные.csv", []byte("a,b"), "Таблица")
	must(t, err)
	same(t, got, contracts.FileResult{State: "SENT", MessageID: 900, Filename: "данные.csv", Bytes: 3})
	if !strings.HasPrefix(reply, "-1001 Таблица ") || !strings.Contains(reply, `"message_id":200`) {
		t.Fatal(reply)
	}
	same(t, w.list(`SELECT concat_ws(' ', dedup_key, content->>'mime', content->>'bytes', session_id) FROM tank.telegram_messages WHERE kind = 'FILE'`),
		"file:S1:call/../1 text/csv 3 S1")
	testkit.Eventually(t, patience, func() bool {
		left, err := os.ReadDir(filepath.Join(w.env.Data, "agent-sessions", "S1", "outbox"))
		return err == nil && len(left) == 0
	})
	got, err = w.inbox.Send(w.ctx(), "S1", "call/../1", "данные.csv", []byte("a,b"), "Таблица")
	must(t, err)
	same(t, got.Duplicate, true)
	same(t, got.MessageID, 900)
	same(t, w.called("sendDocument"), 1)
}

func TestAFileThatWaitsIsQueuedAndTheSameCallFindsItsRow(t *testing.T) {
	w := newWorld(t)
	w.readQuestion()
	w.inbox.wait = 20 * time.Millisecond
	for range 2 {
		got, err := w.inbox.Send(w.ctx(), "S1", "c1", "x.bin", []byte("abc"), "")
		must(t, err)
		same(t, got, contracts.FileResult{State: "QUEUED", Filename: "x.bin", Bytes: 3})
	}
	same(t, w.list(`SELECT count(*)::text FROM tank.telegram_messages WHERE kind = 'FILE'`), 1)
	kept, err := os.ReadFile(w.list(`SELECT content->>'path' FROM tank.telegram_messages WHERE kind = 'FILE'`))
	must(t, err)
	same(t, string(kept), "abc")

	id := number64(t, w.list(`SELECT id::text FROM tank.telegram_messages WHERE kind = 'FILE'`))
	w.tx(func(ctx context.Context, tx store.Tx) error {
		_, err := telegramdb.SetFailed(ctx, tx, id, 1, "HTTP 403", true, 0, w.clock.Now())
		return err
	})
	got, err := w.inbox.Send(w.ctx(), "S1", "c1", "x.bin", []byte("abc"), "")
	must(t, err)
	same(t, got.State, "FAILED")
}

func TestAnInterruptedWaitReturnsTheInterruption(t *testing.T) {
	w := newWorld(t)
	w.readQuestion()
	ctx, cancel := context.WithCancel(w.ctx())
	done := make(chan error, 1)
	go func() {
		_, err := w.inbox.Send(ctx, "S1", "c1", "x.bin", []byte("abc"), "")
		done <- err
	}()
	testkit.Eventually(t, patience, func() bool {
		return w.list(`SELECT id::text FROM tank.telegram_messages WHERE kind = 'FILE'`) != ""
	})
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestAFileNeedsAQuestionInTheRunningTurn(t *testing.T) {
	w := newWorld(t)
	_, err := w.inbox.Send(w.ctx(), "S1", "c1", "x.bin", nil, "")
	same(t, err, "Follow-up question does not exist")
	w.readQuestion()
	w.exec(`INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, content) VALUES ('S1', 2, 'INPUT', 'watch:W', '{}')`)
	_, err = w.inbox.Send(w.ctx(), "S1", "c1", "x.bin", nil, "")
	same(t, err, "Follow-up question does not exist")
}

func (w *world) runSessions() {
	w.t.Helper()
	w.run(w.sessions.Run)
}

func TestTheWholeWayFromAReplyToAnAnswer(t *testing.T) {
	w := newWorld(t)
	w.files["F"] = "abc"
	w.card("E1", 1, 100, ptr("S1"), `{"text":"Карта"}`)
	var seen string
	w.turn = func(ctx context.Context, turn contracts.Turn) (string, error) {
		if _, err := w.inbox.Send(ctx, "S1", "c1", "x.csv", []byte("1"), ""); err != nil {
			return "", err
		}
		seen = w.list(`SELECT content->>'text' FROM tank.agent_messages WHERE kind = 'INPUT' AND seq IS NOT NULL`)
		return "**Да**", nil
	}
	w.updates = []object{{"update_id": 5, "message": message(alertsChat, 200, 100, attachment("F"))}}
	w.startSender()
	w.runSessions()
	w.run(w.handler.Run)
	w.run(w.receiver.Run)
	testkit.Eventually(t, patience, func() bool {
		return w.list(`SELECT status FROM tank.telegram_messages WHERE kind = 'ANSWER'`) == "SENT"
	})
	if !strings.Contains(seen, "Карта") || !strings.Contains(seen, "/workspace/uploads/") {
		t.Fatal(seen)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	same(t, len(w.opened[0].Attachments), 1)
	same(t, w.list(`SELECT content->>'text' FROM tank.telegram_messages WHERE kind = 'ANSWER'`), "Да")
}

func TestAnAnswerAfterTheSessionHasFailedSaysSo(t *testing.T) {
	w := newWorld(t)
	w.card("E1", 1, 100, ptr("S1"), `{"text":"Карта"}`)
	w.turn = func(context.Context, contracts.Turn) (string, error) {
		return "", &contracts.TurnFailure{Type: "RuntimeError", Reason: "private"}
	}
	id := w.receive(message(alertsChat, 200, 100, object{"text": "Почему?"}))
	w.handle()
	w.runSessions()
	testkit.Eventually(t, patience, func() bool {
		w.clock.Advance(time.Minute)
		w.sessions.Wake()
		return w.answers(id) != ""
	})
	same(t, w.answers(id), failedText)
	same(t, w.list(`SELECT content->>'parts' || coalesce(content->>'entities', '-') FROM tank.telegram_messages WHERE kind = 'ANSWER'`), "1-")
	w.mu.Lock()
	w.turn = func(context.Context, contracts.Turn) (string, error) { return "Теперь да", nil }
	w.mu.Unlock()
	again := w.receive(message(alertsChat, 201, 100, object{"text": "А теперь?"}))
	w.handle()
	testkit.Eventually(t, patience, func() bool {
		w.sessions.Wake()
		return w.answers(again) == "Теперь да"
	})
	same(t, w.list(`SELECT status FROM tank.telegram_messages WHERE id = @p1::text::bigint`, again), rows.TelegramHandled)
}
