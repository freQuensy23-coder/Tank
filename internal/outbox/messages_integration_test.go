//go:build integration

package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func notice(key, text string) contracts.OutMessage {
	return contracts.OutMessage{
		Kind: rows.TelegramNotice, Key: key, ChatID: opsChat, Content: rows.NoticeContent{Text: text},
	}
}

func part(question int64, n int, entities string) contracts.OutMessage {
	m := contracts.OutMessage{
		Kind: rows.TelegramAnswer, Key: rows.TelegramKeyAnswer(question, n), ChatID: opsChat, SessionID: "S1",
		Content: rows.AnswerContent{
			Text: fmt.Sprintf("part %d", n), Question: question, Part: n, Parts: 3, Entities: json.RawMessage(entities),
		},
	}
	if n == 0 {
		m.ReplyTo = optional(int64(77))
	}
	return m
}

func TestEnqueueStoresOneRowAndWakesAfterCommit(t *testing.T) {
	w := newWorld(t)
	woken := 0
	w.box.attach(func() { woken++ })
	undone := errors.New("undone")
	err := w.store.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		if _, _, err := w.box.Enqueue(ctx, tx, notice("a", "x")); err != nil {
			return err
		}
		return undone
	})
	if !errors.Is(err, undone) || woken != 0 {
		t.Fatalf("%v %d", err, woken)
	}
	later := w.clock.Now().Add(time.Hour)
	message := notice("a", "x\x00y")
	message.NotBefore, message.ReplyTo, message.SessionID = later, optional(int64(3)), "S1"
	var id int64
	w.inTx(func(ctx context.Context, tx store.Tx) error {
		var inserted bool
		id, inserted, err = w.box.Enqueue(ctx, tx, message)
		if !inserted || woken != 0 {
			t.Errorf("inserted %t, woken %d", inserted, woken)
		}
		return err
	})
	same(t, woken, 1)
	row := w.row(id)
	if row.Status != rows.TelegramPending || !row.CreatedAt.Equal(w.clock.Now()) || !row.NextAttemptAt.Equal(later) ||
		*row.ReplyTo != 3 || *row.SessionID != "S1" || row.EventID != nil || row.ItemID != nil || row.SheetID != nil || row.CardVersion != nil {
		t.Fatalf("%+v", row)
	}
	var content rows.NoticeContent
	must(t, json.Unmarshal(row.Content, &content))
	if !strings.HasPrefix(content.Text, "x") || strings.Contains(content.Text, "\x00") {
		t.Fatalf("%q", content.Text)
	}
	w.inTx(func(ctx context.Context, tx store.Tx) error {
		again, inserted, err := w.box.Enqueue(ctx, tx, notice("a", "z"))
		if again != id || inserted {
			t.Errorf("%d %t", again, inserted)
		}
		return err
	})
	same(t, woken, 1)
}

func TestAwaitReportsHowASendEnded(t *testing.T) {
	w := newWorld(t)
	ctx := testkit.Context(t)
	id := w.queue(notice("a", "x"))
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	state, err := w.box.Await(short, id)
	if !errors.Is(err, context.DeadlineExceeded) || state.Status != rows.TelegramPending {
		t.Fatalf("%+v %v", state, err)
	}
	ended, end := context.WithCancel(ctx)
	end()
	state, err = w.box.Await(ended, id)
	if !errors.Is(err, context.Canceled) || state.Status != rows.TelegramPending {
		t.Fatalf("%+v %v", state, err)
	}
	done := make(chan contracts.SendState, 1)
	go func() {
		state, _ := w.box.Await(ctx, id)
		done <- state
	}()
	w.run()
	same(t, <-done, contracts.SendState{Status: rows.TelegramSent, MessageID: 501})
	state, err = w.box.Await(ctx, id)
	must(t, err)
	same(t, state.MessageID, 501)
	if _, err := w.box.Await(ctx, 12345); fault.KindOf(err) != "ValueError" {
		t.Fatalf("%v", err)
	}
}

func TestPartsOfAnAnswerGoInOrderAndAFailedPartEndsTheRest(t *testing.T) {
	w := newWorld(t)
	w.answers(func(c call, _ int) (int, string) {
		if c.text() == "part 1" {
			return refuse(500)
		}
		return 0, ""
	})
	var ids []int64
	for n := range 3 {
		ids = append(ids, w.queue(part(9, n, "")))
	}
	other := w.queue(part(10, 0, ""))
	w.run()
	w.until(ids[0], "SENT/1")
	for n := 1; n < 5; n++ {
		w.until(ids[1], fmt.Sprintf("PENDING/%d/HTTP 500", n))
		w.quiet()
		w.rest(time.Second << (n - 1))
	}
	w.until(ids[1], "FAILED/5/HTTP 500")
	w.until(ids[2], "FAILED/0/PREVIOUS_PART_FAILED")
	w.until(other, "SENT/1")
	calls := w.requests()
	same(t, len(calls), 7)
	same(t, calls[0].body["reply_parameters"], map[string]any{"message_id": 77, "allow_sending_without_reply": true})
	same(t, calls[1].body["reply_parameters"], map[string]any{"message_id": 501, "allow_sending_without_reply": true})
}

func TestAnAnswerWhoseFormattingIsRefusedIsSentPlainInTheSameAttempt(t *testing.T) {
	w := newWorld(t)
	w.answers(func(c call, _ int) (int, string) {
		if c.body["entities"] != nil {
			return refuse(400)
		}
		return 0, ""
	})
	id := w.queue(part(9, 0, `[{"type":"pre","offset":0,"length":4,"language":""}]`))
	w.run()
	w.until(id, "SENT/1")
	same(t, len(w.requests()), 2)
}

func touch(w *world, items ...string) {
	w.t.Helper()
	w.inTx(func(ctx context.Context, tx store.Tx) error {
		return telegramdb.Touch(ctx, tx, items, opsChat, 0, w.clock.Now())
	})
}

func (w *world) itemRow(item string) int64 {
	w.t.Helper()
	row, err := telegramdb.ByKey(testkit.Context(w.t), w.store, rows.TelegramKeyItem(item))
	must(w.t, err)
	return row.ID
}

func TestOpsCardsKeepTheirDistance(t *testing.T) {
	w := newWorld(t)
	touch(w, "I1", "I2")
	w.run()
	w.rest(opsSpacing - time.Millisecond)
	same(t, len(w.requests()), 0)
	w.rest(time.Millisecond)
	w.until(w.itemRow("I1"), "SENT/0")
	w.rest(opsSpacing - time.Millisecond)
	same(t, len(w.requests()), 1)
	w.rest(time.Millisecond)
	w.until(w.itemRow("I2"), "SENT/0")
	same(t, w.requests()[0].body["disable_notification"], true)
	touch(w, "I1")
	w.shows("<b>2</b>")
	w.rest(time.Minute)
	w.eventually(func() bool { return len(w.requests()) == 3 })
	edit := w.requests()[2]
	same(t, edit.method+" "+edit.text(), "editMessageText <b>2</b>")
	same(t, edit.body["message_id"], 501)
	w.quiet()
	touch(w, "I1")
	w.rest(time.Minute)
	w.until(w.itemRow("I1"), "SENT/0")
	same(t, len(w.requests()), 3)
	same(t, w.row(w.itemRow("I1")).SentRev, 3)
}

func TestALimitedOpsCardPausesItsLaneOnly(t *testing.T) {
	w := newWorld(t)
	w.answers(func(_ call, n int) (int, string) {
		if n == 1 {
			return 429, `{"ok":false,"parameters":{"retry_after":20}}`
		}
		return 0, ""
	})
	touch(w, "I1", "I2")
	w.run()
	w.rest(opsSpacing)
	w.until(w.itemRow("I1"), "PENDING/1/HTTP 429")
	card := w.publish(cardSpec{version: 1, kind: rows.CardFull})
	w.until(card, "SENT/1")
	w.rest(20*time.Second - time.Millisecond)
	same(t, len(w.requests()), 2)
	w.rest(time.Millisecond)
	w.eventually(func() bool { return len(w.requests()) == 3 })
}

func TestARefusedOpsCardFailsAtOnceAndTheNextChangeRevivesIt(t *testing.T) {
	for _, status := range []int{400, 403} {
		w := newWorld(t)
		w.answers(func(_ call, n int) (int, string) {
			if n == 1 {
				return refuse(status)
			}
			return 0, ""
		})
		touch(w, "I1")
		w.run()
		w.rest(opsSpacing)
		id := w.itemRow("I1")
		w.until(id, fmt.Sprintf("FAILED/1/HTTP %d", status))
		w.rest(time.Hour)
		same(t, len(w.requests()), 1)
		touch(w, "I1")
		w.rest(time.Minute)
		w.until(id, "SENT/0")
	}
}

func TestAChangeDuringTheSendGivesOneMoreEdit(t *testing.T) {
	w := newWorld(t)
	w.answers(func(_ call, n int) (int, string) {
		if n == 1 {
			w.shows("<b>new</b>")
			touch(w, "I1")
		}
		return 0, ""
	})
	touch(w, "I1")
	w.run()
	w.rest(opsSpacing)
	id := w.itemRow("I1")
	w.until(id, "PENDING/0")
	w.eventually(func() bool { return w.row(id).SentRev == 1 })
	same(t, w.row(id).NextAttemptAt, w.clock.Now().Add(5*time.Second))
	w.rest(5 * time.Second)
	w.until(id, "SENT/0")
	same(t, w.texts(), []string{"<b>1</b>", "<b>new</b>"})
}

func TestAFileIsRemovedWhenItsRowIsSettled(t *testing.T) {
	w := newWorld(t)
	w.answers(func(c call, _ int) (int, string) {
		if c.text() == "bad" {
			return refuse(500)
		}
		return 0, ""
	})
	queue := func(name string) (int64, string) {
		path := filepath.Join(t.TempDir(), name)
		must(t, os.WriteFile(path, []byte("data"), 0o600))
		return w.queue(contracts.OutMessage{
			Kind: rows.TelegramFile, Key: rows.TelegramKeyFile("S1", name), ChatID: opsChat, SessionID: "S1",
			Content: rows.FileContent{Path: path, Filename: "r.csv", MIME: "text/csv", Bytes: 4, Caption: name},
		}), path
	}
	there := func(path string) bool { _, err := os.Stat(path); return err == nil }
	good, goodPath := queue("good")
	bad, badPath := queue("bad")
	w.run()
	w.until(good, "SENT/1")
	w.eventually(func() bool { return !there(goodPath) })
	for n := 1; n < 5; n++ {
		w.until(bad, fmt.Sprintf("PENDING/%d/HTTP 500", n))
		w.quiet()
		same(t, there(badPath), true)
		w.rest(time.Second << (n - 1))
	}
	w.until(bad, "FAILED/5/HTTP 500")
	w.eventually(func() bool { return !there(badPath) })
}

func TestAProposalShowsTheChangeAgainstItsBase(t *testing.T) {
	w := newWorld(t)
	w.execute(`INSERT INTO tank.token_sheets (token_id, revision, base_revision, status, markdown, reason, event_id, fact_ids, created_at, decided_at)
VALUES ('a:A', 1, 0, 'APPROVED', 'old', 'r', NULL, '{}', now(), now()), ('a:A', 2, 1, 'APPROVED', 'newer', 'r', NULL, '{}', now(), now()),
  ('a:A', NULL, 1, 'PROPOSED', 'new', 'Because.', 'E1', '{}', now(), NULL), ('b:B', NULL, 0, 'PROPOSED', 'first', 'Because.', 'E1', '{}', now(), NULL)`)
	w.run()
	for sheet, want := range map[int64]string{3: "a:A|old|new", 4: "b:B||first"} {
		id := w.queue(contracts.OutMessage{
			Kind: rows.TelegramSheetProposal, Key: rows.TelegramKeySheet(sheet), ChatID: opsChat, SheetID: sheet,
			Content: rows.SheetProposalContent{Caption: "Because."},
		})
		w.until(id, "SENT/1")
		calls := w.requests()
		photo, _ := calls[len(calls)-1].body["photo"].(map[string]any)
		content, _ := photo["content"].([]byte)
		same(t, string(content), "\x89PNG preview"+want)
		same(t, calls[len(calls)-1].text(), "Because.")
	}
}

func TestEveryKindRecordsEveryFailure(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
		class  string
		broken error
	}{
		"not ok":      {200, `{"ok":false}`, "HTTP 200", nil},
		"bad":         {400, `{"ok":false,"description":"message is not modified"}`, "HTTP 400", nil},
		"forbidden":   {403, `{"ok":false}`, "HTTP 403", nil},
		"limited":     {429, `{"ok":false,"parameters":{"retry_after":2}}`, "HTTP 429", nil},
		"unavailable": {503, `{"ok":false}`, "HTTP 503", nil},
		"no json":     {502, `<html>`, "JSONDecodeError", nil},
		"no id":       {200, `{"ok":true,"result":{}}`, "KeyError", nil},
		"closed":      {-1, ``, "RemoteProtocolError", nil},
		"refused":     {0, ``, "ConnectError", errRefused},
		"slow":        {0, ``, "TimeoutError", context.DeadlineExceeded},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.answers(func(call, int) (int, string) { return c.status, c.body })
			w.broken = c.broken
			w.execute(`INSERT INTO tank.token_sheets (token_id, revision, base_revision, status, markdown, reason, event_id, fact_ids, created_at, decided_at)
VALUES ('b:B', NULL, 0, 'PROPOSED', 'first', 'Because.', 'E1', '{}', now(), NULL)`)
			path := filepath.Join(t.TempDir(), "f")
			must(t, os.WriteFile(path, []byte("x"), 0o600))
			touch(w, "I1")
			ids := []int64{
				w.itemRow("I1"),
				w.publish(cardSpec{version: 1, kind: rows.CardFull}),
				w.queue(notice("n", "x")),
				w.queue(part(9, 0, "")),
				w.queue(contracts.OutMessage{
					Kind: rows.TelegramFile, Key: "file:S1:c", ChatID: opsChat, SessionID: "S1",
					Content: rows.FileContent{Path: path, Filename: "f"},
				}),
				w.queue(contracts.OutMessage{
					Kind: rows.TelegramSheetProposal, Key: rows.TelegramKeySheet(1), ChatID: opsChat, SheetID: 1,
					Content: rows.SheetProposalContent{Caption: "Because."},
				}),
			}
			w.run()
			for _, id := range ids[1:] {
				w.until(id, "PENDING/1/"+c.class)
			}
			w.quiet()
			reached, drawings := len(ids)-1, 1
			if errors.Is(c.broken, errRefused) {
				reached, drawings = 0, 0
			}
			same(t, len(w.requests()), reached)
			w.rest(opsSpacing)
			status := "PENDING"
			if c.status == 400 || c.status == 403 {
				status = "FAILED"
			}
			w.until(ids[0], status+"/1/"+c.class)
			drawn := 0
			for _, text := range w.texts() {
				if text == "<b>1</b>" {
					drawn++
				}
			}
			same(t, drawn, drawings)
			if logs := w.logs.String(); strings.Contains(logs, "fake") || strings.Contains(logs, "api.telegram.org") {
				t.Fatal(logs)
			}
		})
	}
}

func TestDrainWithoutRunReturns(t *testing.T) {
	w := newWorld(t)
	must(t, w.Drain(testkit.Context(t)))
	w.restart(nil)
	stop := w.run()
	w.eventually(func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.Sender.mu.Lock()
		defer w.Sender.mu.Unlock()
		return w.stopped != nil
	})
	must(t, w.Drain(testkit.Context(t)))
	must(t, stop())
	id := w.queue(notice("late", "x"))
	same(t, w.status(id), "PENDING/0")
}

func TestAFailedNoticeCreatesNoOther(t *testing.T) {
	w := newWorld(t)
	w.answers(func(call, int) (int, string) { return refuse(500) })
	id := w.queue(notice("delivery-failed:7", "x"))
	w.run()
	for n := 1; n < 5; n++ {
		w.until(id, fmt.Sprintf("PENDING/%d/HTTP 500", n))
		w.quiet()
		w.rest(time.Second << (n - 1))
	}
	w.until(id, "FAILED/5/HTTP 500")
	w.quiet()
	same(t, len(w.requests()), 5)
	same(t, w.query(`SELECT count(*)::text FROM tank.telegram_messages`), "1")
}
