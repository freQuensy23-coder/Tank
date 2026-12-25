//go:build integration

package telegramdb_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestAMessageIsQueuedOnce(t *testing.T) {
	s := prepared(t)
	var inserted atomic.Int32
	ids := make([]int64, 6)
	var group sync.WaitGroup
	for i := range ids {
		group.Go(func() {
			if err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
				id, fresh, err := telegramdb.Enqueue(ctx, tx, notice("heartbeat:2026-12-24"))
				ids[i] = id
				if fresh {
					inserted.Add(1)
				}
				return err
			}); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	equal(t, inserted.Load(), 1)
	for _, id := range ids {
		equal(t, id, ids[0])
	}
}

func TestAQueuedMessageIsReadBack(t *testing.T) {
	s, ctx := prepared(t), testkit.Context(t)
	sheet := addSheet(t, s, rows.Sheet{TokenID: "aave", Status: rows.SheetProposed, Markdown: "#", CreatedAt: now})
	m := rows.TelegramMessage{
		Direction: rows.Out, Kind: rows.TelegramFile, DedupKey: rows.TelegramKeyFile("S1", "c1"), ChatID: ops, ReplyTo: ptr(int64(7)),
		EventID: ptr("E1"), ItemID: ptr("I1"), SessionID: ptr("S1"), SheetID: &sheet,
		Content: json.RawMessage(`{"path": "a\u0000b"}`), Status: rows.TelegramPending, WantedRev: 1,
		NextAttemptAt: now.Add(time.Minute), CreatedAt: now,
	}
	id := enqueue(t, s, m)
	m.ID, m.Content = id, json.RawMessage(`{"path": "ab"}`)
	if got := get(t, s, id); !reflect.DeepEqual(got, m) {
		t.Fatalf("got  %+v\nwant %+v", got, m)
	}
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		return telegramdb.SetContent(ctx, tx, id, json.RawMessage(`{"path": "\ud800c"}`))
	})
	byKey, err := telegramdb.ByKey(ctx, s, m.DedupKey)
	must(t, err)
	equal(t, string(byKey.Content), `{"path": "c"}`)
	for _, find := range []func() (*rows.TelegramMessage, error){
		func() (*rows.TelegramMessage, error) { return telegramdb.Get(ctx, s, id+1) },
		func() (*rows.TelegramMessage, error) { return telegramdb.ByKey(ctx, s, "nope") },
		func() (*rows.TelegramMessage, error) { return telegramdb.ByMessage(ctx, s, ops, 1) },
	} {
		if row, err := find(); err != nil || row != nil {
			t.Fatalf("%v %v", row, err)
		}
	}
	sent(t, s, id, 77, 1, now)
	byMessage, err := telegramdb.ByMessage(ctx, s, ops, 77)
	must(t, err)
	equal(t, byMessage.ID, id)
	if other, err := telegramdb.ByMessage(ctx, s, alerts, 77); err != nil || other != nil {
		t.Fatalf("%v %v", other, err)
	}
}

func TestNULInAKeyIsRemoved(t *testing.T) {
	s, ctx := prepared(t), testkit.Context(t)
	key := rows.TelegramKeyFile("S1", "c\x001")
	id := enqueue(t, s, notice(key))
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		known, inserted, err := telegramdb.Enqueue(ctx, tx, notice(key))
		equal(t, inserted, false)
		equal(t, known, id)
		return err
	})
	row, err := telegramdb.ByKey(ctx, s, key)
	must(t, err)
	equal(t, row.DedupKey, "file:S1:c1")
}

func TestCrossingChangesOfOpsCardsDoNotDeadlock(t *testing.T) {
	s := prepared(t)
	touch(t, s, now, "I1", "I2", "I3")
	var attempts atomic.Int32
	var group sync.WaitGroup
	for i := range 20 {
		items := []string{"I1", "I2", "I3"}
		if i%2 == 1 {
			items = []string{"I3", "I2", "I1"}
		}
		group.Go(func() {
			if err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
				attempts.Add(1)
				return telegramdb.Touch(ctx, tx, items, ops, delay, now)
			}); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	equal(t, attempts.Load(), 20)
	for _, item := range []string{"I1", "I2", "I3"} {
		row, err := telegramdb.ByKey(testkit.Context(t), s, rows.TelegramKeyItem(item))
		must(t, err)
		equal(t, row.WantedRev, 21)
	}
}

func TestTheDatabaseRefusesWrongMessages(t *testing.T) {
	s := prepared(t)
	addCard(t, s, "E1", 1, rows.CardFull, false, 0)
	ghost, bare, loose, poll := notice("k"), notice("k"), notice("k"), notice("k")
	ghost.Kind, ghost.EventID, ghost.CardVersion = rows.TelegramCard, ptr("E1"), ptr(int32(7))
	bare.Kind = rows.TelegramCard
	loose.CardVersion = ptr(int32(1))
	poll.Kind = "POLL"
	empty := notice("k")
	empty.Content = nil
	for constraint, m := range map[string]rows.TelegramMessage{
		"telegram_messages_card_ref_check": loose, "telegram_messages_kind_check": poll,
	} {
		refused(t, s, "CheckViolation", constraint, func(ctx context.Context, tx store.Tx) error {
			_, _, err := telegramdb.Enqueue(ctx, tx, m)
			return err
		})
	}
	for _, m := range []rows.TelegramMessage{bare, empty} {
		refused(t, s, "CheckViolation", "telegram_messages_subject_check", func(ctx context.Context, tx store.Tx) error {
			_, _, err := telegramdb.Enqueue(ctx, tx, m)
			return err
		})
	}
	refused(t, s, "ForeignKeyViolation", "telegram_messages_event_id_card_version_fkey", func(ctx context.Context, tx store.Tx) error {
		_, _, err := telegramdb.Enqueue(ctx, tx, ghost)
		return err
	})
	refused(t, s, "CheckViolation", "telegram_messages_delivered_check", func(ctx context.Context, tx store.Tx) error {
		row, err := telegramdb.ByKey(ctx, tx, "card:E1:1")
		must(t, err)
		_, _, err = telegramdb.SetSent(ctx, tx, row.ID, 0, 1, now)
		return err
	})
	refused(t, s, string(fault.RuntimeError), "99", func(ctx context.Context, tx store.Tx) error {
		_, _, err := telegramdb.SetSent(ctx, tx, 99, 1, 1, now)
		return err
	})
	if _, err := telegramdb.Due(testkit.Context(t), s, "nope", now); err == nil {
		t.Fatal("an unknown lane was accepted")
	}
}

func TestABurstOfChangesIsOneOpsCard(t *testing.T) {
	s := prepared(t)
	touch(t, s, now, "I2", "I1", "I1", "nope")
	for i := range 3 {
		touch(t, s, now.Add(time.Duration(i)*time.Second), "I1")
	}
	row, err := telegramdb.ByKey(testkit.Context(t), s, rows.TelegramKeyItem("I1"))
	must(t, err)
	if row.WantedRev != 4 || row.SentRev != 0 || !row.NextAttemptAt.Equal(now.Add(delay)) || !row.CreatedAt.Equal(now) ||
		row.ChatID != ops || *row.ItemID != "I1" || row.Kind != rows.TelegramItem {
		t.Fatalf("%+v", row)
	}
	equal(t, dueKey(t, s, telegramdb.LaneOps, now.Add(delay-time.Microsecond)), "")
	equal(t, due(t, s, telegramdb.LaneOps, now.Add(delay)).ItemID != nil, true)
	equal(t, dueKey(t, s, telegramdb.LaneCards, now.Add(delay)), "")
	equal(t, dueKey(t, s, telegramdb.LaneRest, now.Add(delay)), "")
	touch(t, s, now)
}

func TestItemsWithoutAnOpsCard(t *testing.T) {
	s := prepared(t)
	exec(t, s, "UPDATE tank.items SET status = 'BASELINE' WHERE item_id = 'I1'")
	exec(t, s, "UPDATE tank.items SET status = 'EVIDENCE' WHERE item_id = 'I2'")
	exec(t, s, "UPDATE tank.items SET status = 'DUPLICATE', duplicate_of = 'I1' WHERE item_id = 'I3'")
	touch(t, s, now, "I1", "I2", "I3")
	equal(t, dueKey(t, s, telegramdb.LaneOps, now.Add(time.Hour)), "")
}

func TestAChangeDuringSendingIsSentAgain(t *testing.T) {
	s := prepared(t)
	touch(t, s, now, "I1")
	at := now.Add(delay)
	row := due(t, s, telegramdb.LaneOps, at)
	var first bool
	var status rows.TelegramStatus
	done := make(chan error, 1)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		err := telegramdb.Touch(ctx, tx, []string{"I1"}, ops, delay, at)
		go func() {
			done <- s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) (err error) {
				first, status, err = telegramdb.SetSent(ctx, tx, row.ID, 77, row.WantedRev, at)
				return err
			})
		}()
		waitForLock(t, s)
		return err
	})
	must(t, <-done)
	equal(t, first, true)
	equal(t, status, rows.TelegramPending)
	got := get(t, s, row.ID)
	if *got.MessageID != 77 || got.SentRev != 1 || got.WantedRev != 2 || !got.NextAttemptAt.Equal(at.Add(5*time.Second)) {
		t.Fatalf("%+v", got)
	}
	first, _ = sent(t, s, row.ID, 77, 1, at)
	equal(t, first, false)
	first, status = sent(t, s, row.ID, 0, 2, at)
	equal(t, first, true)
	equal(t, status, rows.TelegramSent)
	got = get(t, s, row.ID)
	equal(t, *got.MessageID, 77)
	equal(t, got.SentRev, 2)
}

func TestAnEditWaitsFiveSecondsAfterTheLastOne(t *testing.T) {
	s := prepared(t)
	touch(t, s, now, "I1")
	id := due(t, s, telegramdb.LaneOps, now.Add(delay)).ID
	sent(t, s, id, 77, 1, now)
	touch(t, s, now.Add(time.Second), "I1")
	equal(t, get(t, s, id).NextAttemptAt.Sub(now), 5*time.Second)
	sent(t, s, id, 77, 2, now.Add(5*time.Second))
	touch(t, s, now.Add(time.Hour), "I1")
	equal(t, get(t, s, id).NextAttemptAt.Sub(now), time.Hour)
	sent(t, s, id, 77, 3, now.Add(time.Hour))
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		return telegramdb.Touch(ctx, tx, []string{"I1"}, ops, time.Second, now.Add(time.Hour))
	})
	equal(t, get(t, s, id).NextAttemptAt.Sub(now), time.Hour+time.Second)
}

func TestAPermanentErrorOnAnOldTextDoesNotFailANewerChange(t *testing.T) {
	s := prepared(t)
	touch(t, s, now, "I1")
	id := due(t, s, telegramdb.LaneOps, now.Add(delay)).ID
	equal(t, failed(t, s, id, 1, "ReadTimeout", false, 0), rows.TelegramPending)
	touch(t, s, now, "I1")
	row := get(t, s, id)
	equal(t, row.Attempts, 1)
	equal(t, row.NextAttemptAt.Sub(now), time.Second)
	equal(t, failed(t, s, id, 1, "HTTP 400", true, 0), rows.TelegramPending)
	row = get(t, s, id)
	equal(t, row.Attempts, 0)
	equal(t, *row.Error, "HTTP 400")
	equal(t, failed(t, s, id, 2, "HTTP 400", true, 0), rows.TelegramFailed)
	equal(t, dueKey(t, s, telegramdb.LaneOps, now.Add(time.Hour)), "")
	touch(t, s, now, "I1")
	row = get(t, s, id)
	if row.Status != rows.TelegramPending || row.Attempts != 0 || row.WantedRev != 3 || !row.NextAttemptAt.Equal(now) {
		t.Fatalf("%+v", row)
	}
}

func TestFiveFailuresEndAMessage(t *testing.T) {
	s := prepared(t)
	id := enqueue(t, s, notice("k"))
	for i, want := range []time.Duration{1, 2, 4, 8, 16} {
		status := rows.TelegramPending
		if i == 4 {
			status = rows.TelegramFailed
		}
		equal(t, failed(t, s, id, 1, "Read\x00Timeout", false, 0), status)
		row := get(t, s, id)
		equal(t, row.NextAttemptAt.Sub(now), want*time.Second)
		equal(t, row.Attempts, int16(i+1))
		equal(t, *row.Error, "ReadTimeout")
	}
	equal(t, failed(t, s, id, 1, "HTTP 500", false, 0), rows.TelegramFailed)
	equal(t, get(t, s, id).Attempts, 5)
	other := enqueue(t, s, notice("k2"))
	failed(t, s, other, 1, "HTTP 429", false, 30*time.Second)
	equal(t, get(t, s, other).NextAttemptAt.Sub(now), 30*time.Second)
	failed(t, s, other, 0, "HTTP 400", true, 0)
	equal(t, get(t, s, other).Status, rows.TelegramFailed)
}

func TestAnswerPartsGoInOrderAndReplyToTheOneBefore(t *testing.T) {
	s := prepared(t)
	for part := range 3 {
		enqueue(t, s, answer(5, part, ptr("S1")))
	}
	later := enqueue(t, s, answer(6, 0, ptr("S1")))
	enqueue(t, s, notice("k"))
	other := enqueue(t, s, answer(7, 0, ptr("S2")))
	var order []string
	for message := int64(100); ; message++ {
		row := due(t, s, telegramdb.LaneRest, now)
		if row == nil {
			break
		}
		if row.Kind == rows.TelegramAnswer {
			equal(t, row.ReplyTo != nil, true)
			if row.DedupKey == "answer:5:1" || row.DedupKey == "answer:5:2" {
				equal(t, *row.ReplyTo, message-1)
			}
		}
		order = append(order, row.DedupKey)
		sent(t, s, row.ID, message, 1, now)
	}
	if want := []string{"answer:5:0", "answer:5:1", "answer:5:2", "answer:6:0", "k", "answer:7:0"}; !reflect.DeepEqual(order, want) {
		t.Fatalf("%v", order)
	}
	equal(t, later < other, true)
}

func TestPartsOfAFindingAndOfAReportReplyToTheOneBefore(t *testing.T) {
	s := prepared(t)
	keyed := func(key func(part int) string, part int) rows.TelegramMessage {
		m := answer(5, part, ptr("S1"))
		m.DedupKey = key(part)
		return m
	}
	for part := range 3 {
		enqueue(t, s, keyed(func(part int) string { return rows.TelegramKeyFinding("S1", "call_1", part) }, part))
	}
	for part := range 2 {
		enqueue(t, s, keyed(func(part int) string { return rows.TelegramKeyReport("E1", part) }, part))
	}
	var order []string
	for message := int64(100); ; message++ {
		row := due(t, s, telegramdb.LaneRest, now)
		if row == nil {
			break
		}
		equal(t, row.ReplyTo != nil, true)
		if strings.HasSuffix(row.DedupKey, ":0") {
			equal(t, *row.ReplyTo, int64(9005))
		} else {
			equal(t, *row.ReplyTo, message-1)
		}
		order = append(order, row.DedupKey)
		sent(t, s, row.ID, message, 1, now)
	}
	want := []string{"finding:S1:call_1:0", "finding:S1:call_1:1", "finding:S1:call_1:2", "report:E1:0", "report:E1:1"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("%v", order)
	}
}

func TestAWaitingPartHoldsTheLaterOnesOnly(t *testing.T) {
	s := prepared(t)
	first := enqueue(t, s, answer(5, 0, nil))
	enqueue(t, s, answer(5, 1, nil))
	failed(t, s, first, 1, "ReadTimeout", false, 0)
	equal(t, dueKey(t, s, telegramdb.LaneRest, now), "")
	enqueue(t, s, answer(6, 0, ptr("S2")))
	equal(t, dueKey(t, s, telegramdb.LaneRest, now), "answer:6:0")
}

func TestAPartThatFailsForGoodEndsTheRest(t *testing.T) {
	s := prepared(t)
	ids := make([]int64, 3)
	for part := range ids {
		ids[part] = enqueue(t, s, answer(5, part, ptr("S1")))
	}
	other := enqueue(t, s, answer(55, 1, ptr("S1")))
	sent(t, s, ids[0], 100, 1, now)
	equal(t, failed(t, s, ids[1], 1, "ReadTimeout", false, 0), rows.TelegramPending)
	equal(t, get(t, s, ids[2]).Status, rows.TelegramPending)
	equal(t, failed(t, s, ids[1], 1, "HTTP 400", true, 0), rows.TelegramFailed)
	last := get(t, s, ids[2])
	equal(t, last.Status, rows.TelegramFailed)
	equal(t, *last.Error, "PREVIOUS_PART_FAILED")
	equal(t, get(t, s, ids[0]).Status, rows.TelegramSent)
	equal(t, get(t, s, other).Status, rows.TelegramPending)
	equal(t, *get(t, s, ids[1]).Error, "HTTP 400")
}
