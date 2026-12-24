//go:build integration

package telegramdb_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func supersede(t *testing.T, s *store.Store, event string, version int32) []int32 {
	t.Helper()
	var versions []int32
	inTx(t, s, func(ctx context.Context, tx store.Tx) (err error) {
		versions, err = telegramdb.Supersede(ctx, tx, event, version)
		return err
	})
	return versions
}

func TestCardsOfAnEventGoInOrderAndReplyToTheFirst(t *testing.T) {
	s := prepared(t)
	first := addCard(t, s, "E1", 1, rows.CardFull, false, 0)
	second := addCard(t, s, "E1", 2, rows.CardUpdate, true, 0)
	third := addCard(t, s, "E1", 3, rows.CardUpdate, true, 0)
	other := addCard(t, s, "E2", 1, rows.CardFull, false, time.Second)

	row := due(t, s, telegramdb.LaneCards, now)
	if row.ID != first || row.ReplyTo != nil || row.WantedRev != 1 || row.SentRev != 0 || row.Content != nil {
		t.Fatalf("%+v", row)
	}
	equal(t, failed(t, s, first, 1, "HTTP 503", false, 0), rows.TelegramPending)
	equal(t, dueKey(t, s, telegramdb.LaneCards, now), "")
	equal(t, dueKey(t, s, telegramdb.LaneCards, now.Add(time.Second)), "card:E1:1")
	sent(t, s, first, 500, 1, now)
	row = due(t, s, telegramdb.LaneCards, now)
	equal(t, row.ID, second)
	equal(t, *row.ReplyTo, 500)
	sent(t, s, second, 501, 1, now.Add(time.Second))
	row = due(t, s, telegramdb.LaneCards, now.Add(time.Second))
	equal(t, row.ID, third)
	equal(t, *row.ReplyTo, 500)
	sent(t, s, third, 502, 1, now.Add(time.Second))
	row = due(t, s, telegramdb.LaneCards, now.Add(time.Second))
	if row.ID != other || row.ReplyTo != nil {
		t.Fatalf("%+v", row)
	}
}

func TestACardThatFailedForGoodDoesNotHoldTheNextOne(t *testing.T) {
	s := prepared(t)
	first := addCard(t, s, "E1", 1, rows.CardFull, false, 0)
	addCard(t, s, "E1", 2, rows.CardUpdate, true, 0)
	equal(t, failed(t, s, first, 1, "EXPIRED", true, 0), rows.TelegramFailed)
	row := due(t, s, telegramdb.LaneCards, now)
	if row.DedupKey != "card:E1:2" || row.ReplyTo != nil {
		t.Fatalf("%+v", row)
	}
	equal(t, *get(t, s, first).Error, "EXPIRED")
}

func TestANewCardReplacesOnlyWaitingOrdinaryUpdates(t *testing.T) {
	s := prepared(t)
	addCard(t, s, "E1", 1, rows.CardFull, false, 0)
	addCard(t, s, "E1", 2, rows.CardUpdate, false, time.Hour)
	addCard(t, s, "E1", 3, rows.CardUpdate, true, time.Hour)
	addCard(t, s, "E1", 4, rows.CardPreliminary, false, time.Hour)
	addCard(t, s, "E1", 5, rows.CardPartial, false, time.Hour)
	done := addCard(t, s, "E1", 6, rows.CardUpdate, false, 0)
	addCard(t, s, "E1", 7, rows.CardUpdate, false, 0)
	addCard(t, s, "E2", 1, rows.CardUpdate, false, 0)
	sent(t, s, done, 506, 1, now)
	if got := supersede(t, s, "E1", 7); !slices.Equal(got, []int32{2, 4}) {
		t.Fatalf("%v", got)
	}
	if got := supersede(t, s, "E1", 7); len(got) != 0 {
		t.Fatalf("%v", got)
	}
	messages, err := telegramdb.CardMessages(testkit.Context(t), s, "E1")
	must(t, err)
	var got []string
	for i, m := range messages {
		equal(t, *m.CardVersion, int32(i+1))
		got = append(got, string(m.Status))
	}
	if !slices.Equal(got, []string{"PENDING", "SUPERSEDED", "PENDING", "SUPERSEDED", "PENDING", "SENT", "PENDING"}) {
		t.Fatalf("%v", got)
	}
	none, err := telegramdb.CardMessages(testkit.Context(t), s, "nope")
	must(t, err)
	equal(t, len(none), 0)
}

func TestACardReplacedWhileItWasSentIsRecordedAsSentOnce(t *testing.T) {
	s := prepared(t)
	id := addCard(t, s, "E1", 1, rows.CardUpdate, false, 0)
	addCard(t, s, "E1", 2, rows.CardUpdate, true, 0)
	supersede(t, s, "E1", 2)
	equal(t, failed(t, s, id, 1, "ReadTimeout", true, 0), rows.TelegramSuperseded)
	equal(t, *get(t, s, id).Error, "ReadTimeout")
	first, status := sent(t, s, id, 502, 1, now)
	equal(t, first, true)
	equal(t, status, rows.TelegramSent)
	row := get(t, s, id)
	if *row.MessageID != 502 || !row.SentAt.Equal(now) || row.SentRev != 1 || row.Error != nil {
		t.Fatalf("%+v", row)
	}
	first, status = sent(t, s, id, 503, 1, now.Add(time.Hour))
	equal(t, first, false)
	equal(t, status, rows.TelegramSent)
	equal(t, *get(t, s, id).MessageID, 502)
	equal(t, failed(t, s, id, 1, "HTTP 500", true, 0), rows.TelegramSent)
	equal(t, get(t, s, id).Error == nil, true)
}

func TestTwoSettlersOfOneCardApplyItsEffectsOnce(t *testing.T) {
	s := prepared(t)
	id := addCard(t, s, "E1", 1, rows.CardFull, false, 0)
	type outcome struct {
		first bool
		err   error
	}
	done := make(chan outcome, 1)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		first, _, err := telegramdb.SetSent(ctx, tx, id, 500, 1, now)
		equal(t, first, true)
		go func() {
			var o outcome
			o.err = s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) (err error) {
				o.first, _, err = telegramdb.SetSent(ctx, tx, id, 500, 1, now)
				return err
			})
			done <- o
		}()
		waitForLock(t, s)
		return err
	})
	second := <-done
	must(t, second.err)
	equal(t, second.first, false)
}

func TestHoldMovesOnlyOrdinaryUpdatesAndNeverEarlier(t *testing.T) {
	s := prepared(t)
	addCard(t, s, "E1", 1, rows.CardFull, false, 0)
	addCard(t, s, "E1", 2, rows.CardUpdate, false, 0)
	addCard(t, s, "E1", 3, rows.CardUpdate, true, 0)
	addCard(t, s, "E1", 4, rows.CardPreliminary, false, time.Hour)
	addCard(t, s, "E2", 1, rows.CardUpdate, false, 0)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		return telegramdb.Hold(ctx, tx, "E1", now.Add(15*time.Minute))
	})
	for version, want := range map[int32]time.Duration{1: 0, 2: 15 * time.Minute, 3: 0, 4: time.Hour} {
		row, err := telegramdb.ByKey(testkit.Context(t), s, rows.TelegramKeyCard("E1", version))
		must(t, err)
		equal(t, row.NextAttemptAt.Sub(now), want)
	}
	row, err := telegramdb.ByKey(testkit.Context(t), s, "card:E2:1")
	must(t, err)
	equal(t, row.NextAttemptAt.Equal(now), true)
}
