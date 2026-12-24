//go:build integration

package telegramdb_test

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func question(message int64) rows.TelegramMessage {
	return rows.TelegramMessage{
		DedupKey: rows.TelegramKeyIncoming(ops, message), ChatID: ops, MessageID: &message, ReplyTo: ptr(int64(500)),
		Content: json.RawMessage(`{"message":{"text":"Why\u0000 START?"}}`), CreatedAt: now,
	}
}

func receive(t *testing.T, s *store.Store, m rows.TelegramMessage) (id int64, inserted bool) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) (err error) {
		id, inserted, err = telegramdb.Receive(ctx, tx, m)
		return err
	})
	return id, inserted
}

func TestARepeatedUpdateIsStoredOnce(t *testing.T) {
	s := prepared(t)
	var stored atomic.Int32
	var group sync.WaitGroup
	for range 5 {
		group.Go(func() {
			if err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
				id, inserted, err := telegramdb.Receive(ctx, tx, question(9))
				if inserted {
					stored.Add(1)
				}
				if err == nil && id == 0 {
					t.Error("no id")
				}
				return err
			}); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	equal(t, stored.Load(), 1)
	id, inserted := receive(t, s, question(9))
	equal(t, inserted, false)
	row := get(t, s, id)
	if row.Direction != rows.In || row.Kind != rows.TelegramQuestion || row.Status != rows.TelegramNew || *row.ReplyTo != 500 ||
		string(row.Content) != `{"message": {"text": "Why START?"}}` || !row.NextAttemptAt.Equal(now) {
		t.Fatalf("%+v", row)
	}
	own := enqueue(t, s, notice("k"))
	sent(t, s, own, 10, 1, now)
	known, inserted := receive(t, s, question(10))
	equal(t, inserted, false)
	equal(t, known, own)
	nameless := question(11)
	nameless.MessageID = nil
	refused(t, s, "CheckViolation", "telegram_messages_delivered_check", func(ctx context.Context, tx store.Tx) error {
		_, _, err := telegramdb.Receive(ctx, tx, nameless)
		return err
	})
}

func TestIncomingMessagesComeOldestFirst(t *testing.T) {
	s, ctx := prepared(t), testkit.Context(t)
	first, _ := receive(t, s, question(12))
	second, _ := receive(t, s, question(11))
	third, _ := receive(t, s, question(13))
	list := func(at time.Time, busy []int64, n int) []int64 {
		t.Helper()
		found, err := telegramdb.NewIncoming(ctx, s, at, busy, n)
		must(t, err)
		ids := []int64{}
		for _, m := range found {
			ids = append(ids, m.ID)
		}
		return ids
	}
	same := func(got []int64, want ...int64) {
		t.Helper()
		equal(t, len(got), len(want))
		for i := range got {
			equal(t, got[i], want[i])
		}
	}
	same(list(now, nil, 10), first, second, third)
	same(list(now, []int64{first}, 1), second)
	same(list(now, nil, 0))
	attempts, err := telegramdb.RetryIncoming(ctx, s, first, "ReadTimeout", now.Add(15*time.Second))
	must(t, err)
	equal(t, attempts, 1)
	same(list(now, nil, 10), second, third)
	same(list(now.Add(15*time.Second), nil, 1), first)
	attempts, err = telegramdb.RetryIncoming(ctx, s, first, "ReadTimeout", now)
	must(t, err)
	equal(t, attempts, 2)
	equal(t, *get(t, s, first).Error, "ReadTimeout")
	equal(t, dueKey(t, s, telegramdb.LaneRest, now.Add(time.Hour)), "")
}

func TestAnIncomingRowKeepsItsItemAndEvent(t *testing.T) {
	s, ctx := prepared(t), testkit.Context(t)
	settle := func(id int64, to rows.TelegramStatus, session, item, event *string, reason string) bool {
		t.Helper()
		var changed bool
		inTx(t, s, func(ctx context.Context, tx store.Tx) (err error) {
			changed, err = telegramdb.SetIncoming(ctx, tx, id, to, session, item, event, reason)
			return err
		})
		return changed
	}
	handled, _ := receive(t, s, question(12))
	_, err := telegramdb.RetryIncoming(ctx, s, handled, "ReadTimeout", now)
	must(t, err)
	equal(t, settle(handled, rows.TelegramHandled, ptr("S1"), ptr("I1"), ptr("E1"), ""), true)
	row := get(t, s, handled)
	if row.Status != rows.TelegramHandled || *row.SessionID != "S1" || *row.ItemID != "I1" || *row.EventID != "E1" || row.Error != nil {
		t.Fatalf("%+v", row)
	}
	equal(t, settle(handled, rows.TelegramRefused, nil, nil, nil, "late"), false)
	equal(t, get(t, s, handled).Status, rows.TelegramHandled)
	attempts, err := telegramdb.RetryIncoming(ctx, s, handled, "late", now)
	must(t, err)
	equal(t, attempts, 0)

	known := question(13)
	known.ItemID, known.EventID, known.SessionID = ptr("I2"), ptr("E2"), ptr("S2")
	refusedID, _ := receive(t, s, known)
	equal(t, settle(refusedID, rows.TelegramRefused, nil, nil, nil, "closed\x00"), true)
	row = get(t, s, refusedID)
	if row.Status != rows.TelegramRefused || *row.SessionID != "S2" || *row.ItemID != "I2" || *row.EventID != "E2" || *row.Error != "closed" {
		t.Fatalf("%+v", row)
	}
	wrong, _ := receive(t, s, question(14))
	refused(t, s, "CheckViolation", "telegram_messages_status_check", func(ctx context.Context, tx store.Tx) error {
		_, err := telegramdb.SetIncoming(ctx, tx, wrong, rows.TelegramFailed, nil, nil, nil, "x")
		return err
	})
	out := enqueue(t, s, notice("k"))
	equal(t, settle(out, rows.TelegramHandled, nil, nil, nil, ""), false)
}
