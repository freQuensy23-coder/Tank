//go:build integration

package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestAnExitCannotOvertakeItsStart(t *testing.T) {
	w := newWorld(t)
	w.answers(func(_ call, n int) (int, string) {
		if n == 1 {
			return refuse(503)
		}
		return 0, ""
	})
	first := w.publish(cardSpec{version: 1, kind: rows.CardFull, evidence: decisions(map[string]string{"a:A": start})})
	second := w.publish(cardSpec{version: 2, kind: rows.CardUpdate, immediate: true, evidence: decisions(map[string]string{"a:A": exit})})
	other := w.publish(cardSpec{event: "E2", version: 1, kind: rows.CardFull})
	w.run()
	w.until(first, "PENDING/1/HTTP 503")
	w.until(other, "SENT/1")
	w.quiet()
	same(t, w.texts(), []string{"<b>FULL v1</b>", "<b>FULL v1</b>"})
	same(t, w.openCalls(), "")
	w.rest(time.Second)
	w.until(second, "SENT/1")
	same(t, w.texts()[2:], []string{"<b>FULL v1</b>", "<b>UPDATE v2</b>"})
	same(t, w.openCalls(), "E1/a:A/1/100.5/90/EXIT")
	calls := w.requests()
	same(t, calls[2].body["reply_parameters"], nil)
	same(t, calls[3].body["reply_parameters"], map[string]any{"message_id": 503})
	same(t, w.touches("E1"), "3")
}

func TestOnlyDecisionsToFollowOpenCalls(t *testing.T) {
	w := newWorld(t)
	id := w.publish(cardSpec{version: 1, kind: rows.CardPartial, evidence: decisions(map[string]string{
		"a:NOPRICE": `{"action":"START","entry_price":null,"invalidation_price":null,"actionable":true}`,
		"b:ENDED":   `{"action":"START","entry_price":"1","invalidation_price":"1","actionable":true,"tracking_ended":true}`,
		"c:IDLE":    `{"action":"START","entry_price":"1","invalidation_price":"1","actionable":false}`,
		"d:HOLD":    `{"action":"HOLD","actionable":true}`,
		"e:ABSENT":  `{"action":"START","entry_price":"0.00000001","invalidation_price":"1"}`,
		"f:EXIT":    exit,
	})})
	w.run()
	w.until(id, "SENT/1")
	same(t, w.openCalls(), "E1/a:NOPRICE/1/-/-/OPEN E1/e:ABSENT/1/0.00000001/1/OPEN")
	again := w.publish(cardSpec{version: 2, kind: rows.CardUpdate, immediate: true, evidence: decisions(map[string]string{"a:NOPRICE": start})})
	w.until(again, "SENT/1")
	same(t, w.openCalls(), "E1/a:NOPRICE/1/-/-/OPEN E1/e:ABSENT/1/0.00000001/1/OPEN")
}

func TestASentCardMarksItsMilestonesAndAPreliminaryOneDoesNot(t *testing.T) {
	w := newWorld(t)
	w.inTx(func(ctx context.Context, tx store.Tx) error {
		for _, id := range []string{"W1", "W2"} {
			due := w.clock.Now()
			if err := eventsdb.AddWatch(ctx, tx, rows.Watch{
				WatchID: id, EventID: "E1", Kind: "MILESTONE", Origin: "ANALYST", Text: id, DueAt: &due,
				ExpiresAt: due.Add(time.Hour), Status: "CONFIRMED", FiredAt: &due, CreatedAt: due,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	consumed := `SELECT watch_id FROM tank.watches WHERE consumed_at IS NOT NULL`
	evidence := decisions(map[string]string{"a:A": start}, "W1")
	first := w.publish(cardSpec{version: 1, kind: rows.CardPreliminary, evidence: evidence})
	w.run()
	w.until(first, "SENT/1")
	same(t, w.query(consumed), "")
	same(t, w.openCalls(), "")
	second := w.publish(cardSpec{version: 2, kind: rows.CardFull, evidence: evidence})
	w.until(second, "SENT/1")
	same(t, w.query(consumed), "W1")
	same(t, w.openCalls(), "E1/a:A/2/100.5/90/OPEN")
}

func TestAnOrdinaryUpdateWaitsFifteenMinutesAfterTheLastCard(t *testing.T) {
	w := newWorld(t)
	block := make(chan struct{})
	w.answers(func(_ call, n int) (int, string) {
		if n == 1 {
			<-block
		}
		return 0, ""
	})
	first := w.publish(cardSpec{version: 1, kind: rows.CardFull})
	w.run()
	w.eventually(func() bool { return len(w.requests()) == 1 })
	held := w.publish(cardSpec{version: 2, kind: rows.CardUpdate})
	urgent := w.publish(cardSpec{event: "E2", version: 1, kind: rows.CardUpdate, immediate: true})
	close(block)
	w.until(first, "SENT/1")
	w.until(urgent, "SENT/1")
	same(t, w.row(held).NextAttemptAt, w.clock.Now().Add(15*time.Minute))
	w.rest(15*time.Minute - time.Microsecond)
	same(t, w.status(held), "PENDING/0")
	w.rest(time.Microsecond)
	w.until(held, "SENT/1")
	next := w.publish(cardSpec{version: 3, kind: rows.CardUpdate, after: 15 * time.Minute})
	newer := w.publish(cardSpec{version: 4, kind: rows.CardUpdate, after: 15 * time.Minute})
	same(t, w.status(next), "SUPERSEDED/0")
	w.rest(15 * time.Minute)
	w.until(newer, "SENT/1")
	same(t, w.texts(), []string{"<b>FULL v1</b>", "<b>UPDATE v1</b>", "<b>UPDATE v2</b>", "<b>UPDATE v4</b>"})
}

func TestACardReplacedOnTheWireIsSentWithItsEffects(t *testing.T) {
	w := newWorld(t)
	var newer atomic.Int64
	w.answers(func(_ call, n int) (int, string) {
		if n == 1 {
			newer.Store(w.publish(cardSpec{version: 2, kind: rows.CardUpdate, immediate: true}))
		}
		return 0, ""
	})
	id := w.publish(cardSpec{version: 1, kind: rows.CardUpdate, evidence: decisions(map[string]string{"a:A": start})})
	w.run()
	w.until(id, "SENT/1")
	same(t, w.openCalls(), "E1/a:A/1/100.5/90/OPEN")
	w.until(newer.Load(), "SENT/1")
	same(t, w.requests()[1].body["reply_parameters"], map[string]any{"message_id": 501})
}

func TestAReplacedCardThatFailsStaysReplaced(t *testing.T) {
	w := newWorld(t)
	w.answers(func(_ call, n int) (int, string) {
		if n == 1 {
			w.publish(cardSpec{version: 2, kind: rows.CardUpdate, immediate: true})
			return refuse(500)
		}
		return 0, ""
	})
	id := w.publish(cardSpec{version: 1, kind: rows.CardUpdate})
	w.run()
	w.until(id, "SUPERSEDED/1/HTTP 500")
	w.eventually(func() bool { return len(w.requests()) == 2 })
	w.quiet()
	same(t, w.query(`SELECT count(*)::text FROM tank.telegram_messages WHERE kind = 'NOTICE'`), "0")
}

func TestAFailedRecordIsRepeatedAndTheSendIsNot(t *testing.T) {
	w := newWorld(t)
	var tries atomic.Int32
	w.whenTouched(func(context.Context, store.Tx, string) error {
		switch tries.Add(1) {
		case 1, 2, 3, 4, 6:
			return errors.New("the database is away")
		case 5:
			panic("broken")
		}
		return nil
	})
	id := w.publish(cardSpec{version: 1, kind: rows.CardFull, evidence: decisions(map[string]string{"a:A": start})})
	w.run()
	w.until(id, "SENT/1")
	same(t, len(w.requests()), 1)
	same(t, tries.Load(), 7)
	same(t, w.touches("E1"), "1")
	same(t, w.openCalls(), "E1/a:A/1/100.5/90/OPEN")
	same(t, w.clock.longWaits(), []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second, 15 * time.Second})
	if logs := w.logs.String(); strings.Contains(logs, "the database is away") || strings.Contains(logs, "fake") {
		t.Fatal(logs)
	}
}

func TestARepeatedRecordOpensNoSecondCall(t *testing.T) {
	w := newWorld(t)
	id := w.publish(cardSpec{version: 1, kind: rows.CardFull, evidence: decisions(map[string]string{"a:A": start})})
	row, lane, ctx := w.row(id), w.lanes[0], testkit.Context(t)
	sent, err := lane.deliver(ctx, row)
	must(t, err)
	must(t, lane.record(ctx, row, sent, w.clock.Now()))
	w.execute(`UPDATE tank.calls SET closed_at = now(), closed_by = 'EXPIRED'`)
	sent.messageID = 999
	must(t, lane.record(ctx, row, sent, w.clock.Now().Add(time.Hour)))
	same(t, w.openCalls(), "E1/a:A/1/100.5/90/EXPIRED")
	same(t, *w.row(id).MessageID, 501)
	same(t, w.touches("E1"), "1")
}

func TestRecordingWaitsForTheEventLock(t *testing.T) {
	w := newWorld(t)
	id := w.publish(cardSpec{version: 1, kind: rows.CardFull, evidence: decisions(map[string]string{"a:A": start})})
	w.inTx(func(ctx context.Context, tx store.Tx) error {
		if _, err := eventsdb.Lock(ctx, tx, "E1"); err != nil {
			return err
		}
		w.run()
		w.eventually(func() bool {
			return w.query(`SELECT count(*)::text FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) == "1"
		})
		same(t, w.status(id), "PENDING/0")
		same(t, len(w.requests()), 1)
		return nil
	})
	w.until(id, "SENT/1")
	same(t, len(w.requests()), 1)
}

func TestASendThatReturnedIsRecordedAfterTheLockIsLostOrTheServiceStops(t *testing.T) {
	for name, end := range map[string]func(w *world, cancel context.CancelFunc){
		"lock":  func(w *world, _ context.CancelFunc) { close(w.lost) },
		"stop":  func(_ *world, cancel context.CancelFunc) { cancel() },
		"drain": func(w *world, _ context.CancelFunc) { go func() { _ = w.Drain(context.WithoutCancel(t.Context())) }() },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			ctx, cancel := context.WithCancel(testkit.Context(t))
			defer cancel()
			var tries atomic.Int32
			w.whenTouched(func(context.Context, store.Tx, string) error {
				if tries.Add(1) == 1 {
					end(w, cancel)
					return errors.New("first try")
				}
				return nil
			})
			id := w.publish(cardSpec{version: 1, kind: rows.CardFull, evidence: decisions(map[string]string{"a:A": start})})
			later := w.publish(cardSpec{version: 2, kind: rows.CardUpdate, immediate: true})
			err := w.Run(ctx)
			if (err == nil) != (name == "drain") {
				t.Fatalf("%v", err)
			}
			same(t, w.status(id), "SENT/1")
			same(t, w.openCalls(), "E1/a:A/1/100.5/90/OPEN")
			same(t, w.status(later), "PENDING/0")
			same(t, len(w.requests()), 1)
		})
	}
}

type killed struct {
	contracts.TelegramClient
	accepted chan struct{}
}

func (k killed) SendText(ctx context.Context, m contracts.TextMessage) (contracts.TelegramReceipt, error) {
	if _, err := k.TelegramClient.SendText(ctx, m); err != nil {
		return contracts.TelegramReceipt{}, err
	}
	close(k.accepted)
	<-ctx.Done()
	return contracts.TelegramReceipt{}, ctx.Err()
}

func TestAKillBetweenSendAndRecordSendsOnceMore(t *testing.T) {
	w := newWorld(t)
	accepted := make(chan struct{})
	w.restart(func(c contracts.TelegramClient) contracts.TelegramClient { return killed{c, accepted} })
	id := w.publish(cardSpec{version: 1, kind: rows.CardFull, evidence: decisions(map[string]string{"a:A": start})})
	stop := w.run()
	<-accepted
	_ = stop()
	same(t, w.status(id), "PENDING/0")
	w.restart(nil)
	w.run()
	w.until(id, "SENT/1")
	same(t, w.texts(), []string{"<b>FULL v1</b>", "<b>FULL v1</b>"})
	same(t, w.openCalls(), "E1/a:A/1/100.5/90/OPEN")
}

func TestFiveFailuresGiveOneNoticeAndNoCall(t *testing.T) {
	w := newWorld(t)
	w.answers(func(c call, n int) (int, string) {
		switch {
		case c.body["chat_id"] == json.Number("-1002"):
			return 0, ""
		case n == 2:
			return 429, `{"ok":false,"parameters":{"retry_after":20}}`
		}
		return refuse(400)
	})
	id := w.publish(cardSpec{version: 1, kind: rows.CardFull, evidence: decisions(map[string]string{"a:A": start}, "W1")})
	w.run()
	for n, c := range []struct {
		status string
		delay  time.Duration
	}{
		{"PENDING/1/HTTP 400", time.Second}, {"PENDING/2/HTTP 429", 20 * time.Second}, {"PENDING/3/HTTP 400", 4 * time.Second},
		{"PENDING/4/HTTP 400", 8 * time.Second},
	} {
		w.until(id, c.status)
		w.quiet()
		same(t, len(w.requests()), n+1)
		same(t, w.row(id).NextAttemptAt, w.clock.Now().Add(c.delay))
		same(t, w.touches("E1"), "1")
		w.rest(c.delay)
	}
	w.until(id, "FAILED/5/HTTP 400")
	w.eventually(func() bool { return len(w.requests()) == 6 })
	same(t, w.requests()[5].text(), "Delivery failed: E1:1")
	same(t, w.touches("E1"), "2")
	same(t, w.openCalls(), "")
	w.rest(time.Hour)
	same(t, len(w.requests()), 6)
	if logs := w.logs.String(); strings.Contains(logs, "secret text") || strings.Contains(logs, "FULL v1") || strings.Contains(logs, "fake") {
		t.Fatal(logs)
	}
}

func TestACardOlderThanADayIsNotSent(t *testing.T) {
	w := newWorld(t)
	id := w.publish(cardSpec{version: 1, kind: rows.CardFull})
	w.clock.Advance(24 * time.Hour)
	w.run()
	w.until(id, "FAILED/1/EXPIRED")
	w.eventually(func() bool { return len(w.requests()) == 1 })
	same(t, w.texts(), []string{"Delivery failed: E1:1"})
}

func TestAStoredRichMessageIsSentAsItIs(t *testing.T) {
	w := newWorld(t)
	w.execute(`INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at)
VALUES ('E1', 1, 'FULL', 'MAJOR', '{}', '{"text": "t", "rich_message": {"blocks": [{"type": "paragraph", "text": "a <b> &"}]}}', '{}', '{}', false, 'b', now())`)
	id := w.queue(contracts.OutMessage{
		Kind: rows.TelegramCard, Key: rows.TelegramKeyCard("E1", 1), ChatID: alertsChat, EventID: "E1", CardVersion: 1,
	})
	w.run()
	w.until(id, "SENT/1")
	same(t, w.requests()[0].method, "sendRichMessage")
	same(t, w.requests()[0].body["rich_message"], map[string]any{"blocks": []any{map[string]any{"type": "paragraph", "text": "a <b> &"}}})
}

func TestTwoRecordsOfOneSendAtTheSameTimeHaveOneEffect(t *testing.T) {
	w := newWorld(t)
	id := w.publish(cardSpec{version: 1, kind: rows.CardFull, evidence: decisions(map[string]string{"a:A": start, "b:B": start})})
	row, lane, ctx := w.row(id), w.lanes[0], testkit.Context(t)
	sent, err := lane.deliver(ctx, row)
	must(t, err)
	failures := make(chan error, 4)
	for range cap(failures) {
		go func() { failures <- lane.record(ctx, row, sent, w.clock.Now()) }()
	}
	for range cap(failures) {
		must(t, <-failures)
	}
	same(t, w.status(id), "SENT/1")
	same(t, w.touches("E1"), "1")
	same(t, w.openCalls(), "E1/a:A/1/100.5/90/OPEN E1/b:B/1/100.5/90/OPEN")
}

func TestARecordThatNeverSucceedsEndsTenSecondsAfterTheStop(t *testing.T) {
	w := newWorld(t)
	failed := make(chan struct{}, 100000)
	w.whenTouched(func(context.Context, store.Tx, string) error {
		failed <- struct{}{}
		return errors.New("away")
	})
	id := w.publish(cardSpec{version: 1, kind: rows.CardFull})
	stop := w.run()
	<-failed
	_ = stop()
	same(t, w.status(id), "PENDING/0")
	same(t, len(w.requests()), 1)
}

func TestAHeldUpdateIsNotSentAfterANewerExit(t *testing.T) {
	w := newWorld(t)
	first := w.publish(cardSpec{version: 1, kind: rows.CardFull, evidence: decisions(map[string]string{"a:A": start})})
	w.run()
	w.until(first, "SENT/1")
	held := w.publish(cardSpec{version: 2, kind: rows.CardUpdate, after: 15 * time.Minute})
	last := w.publish(cardSpec{version: 3, kind: rows.CardUpdate, immediate: true, evidence: decisions(map[string]string{"a:A": exit})})
	w.until(last, "SENT/1")
	w.rest(time.Hour)
	same(t, w.status(held), "SUPERSEDED/0")
	same(t, w.texts(), []string{"<b>FULL v1</b>", "<b>UPDATE v3</b>"})
	same(t, w.openCalls(), "E1/a:A/1/100.5/90/EXIT")
}

func TestItemsAreLockedBeforeTheMessageRow(t *testing.T) {
	w := newWorld(t)
	var tries atomic.Int32
	w.answers(func(_ call, n int) (int, string) {
		if n == 1 {
			return refuse(500)
		}
		return 0, ""
	})
	id := w.publish(cardSpec{version: 1, kind: rows.CardFull})
	busy := make(chan error, 10)
	w.whenTouched(func(context.Context, store.Tx, string) error {
		tries.Add(1)
		_, err := w.store.Exec(testkit.Context(t), `SELECT id FROM tank.telegram_messages WHERE id = $1 FOR NO KEY UPDATE NOWAIT`, id)
		busy <- err
		return nil
	})
	w.run()
	w.until(id, "PENDING/1/HTTP 500")
	w.rest(time.Second)
	w.until(id, "SENT/2")
	same(t, tries.Load(), 2)
	must(t, <-busy)
	must(t, <-busy)
}
