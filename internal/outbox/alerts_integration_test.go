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

const sourceLink = "\n\n" + `<a href="https://a.test/?a=1&amp;b=2">Source</a>`

func alertTexts(texts ...string) (alerts []string) {
	for _, text := range texts {
		alerts = append(alerts, text+sourceLink)
	}
	return alerts
}

func (w *world) threads() (replies []any) {
	for _, c := range w.requests() {
		reply, _ := c.body["reply_parameters"].(map[string]any)
		replies = append(replies, reply["message_id"])
	}
	return replies
}

func (w *world) merge(survivor, absorbed string) {
	w.t.Helper()
	w.inTx(func(ctx context.Context, tx store.Tx) error {
		if _, err := eventsdb.Lock(ctx, tx, survivor, absorbed); err != nil {
			return err
		}
		return eventsdb.Merge(ctx, tx, survivor, absorbed)
	})
}

func TestAnAlertIsTheTextOfTheDecisionAndItsSource(t *testing.T) {
	w := newWorld(t)
	first := w.publish("E1", "Fees & burn <now>")
	w.run()
	w.until(first, "SENT/1")
	made := w.requests()[0]
	same(t, made.method, "sendMessage")
	same(t, made.body["text"], "Fees &amp; burn &lt;now&gt;"+sourceLink)
	same(t, made.body["parse_mode"], "HTML")
	same(t, made.body["chat_id"], alertsChat)
	same(t, made.body["reply_parameters"], nil)
	same(t, w.touches("I1"), "1")
}

func TestAnAlertAboutADateHasNoCard(t *testing.T) {
	w := newWorld(t)
	id := w.decide(rows.Decision{EventID: "E1", Text: optional("The vote passed")})
	w.run()
	w.until(id, "SENT/1")
	same(t, w.texts(), []string{"The vote passed"})
	same(t, w.touches("I1"), "0")
}

func TestLaterAlertsAnswerTheFirstDeliveredOne(t *testing.T) {
	w := newWorld(t)
	first := w.publish("E1", "one")
	w.run()
	w.until(first, "SENT/1")
	second := w.publish("E1", "two")
	w.until(second, "SENT/1")
	third := w.publish("E1", "three")
	w.until(third, "SENT/1")
	other := w.publish("E2", "other")
	w.until(other, "SENT/1")
	same(t, w.threads(), []any{nil, 501, 501, nil})
}

func TestAnAlertIsSentWhenTheFirstOneWasDeletedInTelegram(t *testing.T) {
	w := newWorld(t)
	first := w.publish("E1", "one")
	w.run()
	w.until(first, "SENT/1")
	w.answers(func(c call, _ int) (int, string) {
		reply, _ := c.body["reply_parameters"].(map[string]any)
		if reply != nil && reply["allow_sending_without_reply"] != true {
			return refuse(400)
		}
		return 0, ""
	})
	second := w.publish("E1", "Correction: one was wrong")
	w.until(second, "SENT/1")
	same(t, w.threads(), []any{nil, 501})
}

func TestTheThreadGoesOnAfterAMerge(t *testing.T) {
	w := newWorld(t)
	first := w.publish("E1", "one")
	w.run()
	w.until(first, "SENT/1")
	w.merge("E2", "E1")
	second := w.publish("E2", "two")
	w.until(second, "SENT/1")
	w.merge("E3", "E2")
	third := w.publish("E3", "three")
	w.until(third, "SENT/1")
	same(t, w.threads(), []any{nil, 501, 501})
}

func TestTheThreadStartsWithTheSecondAlertWhenTheFirstFailed(t *testing.T) {
	w := newWorld(t)
	w.publish("E1", "one")
	w.execute(`UPDATE tank.telegram_messages SET status = 'FAILED', attempts = 5, error = 'HTTP 400'`)
	second := w.publish("E1", "two")
	w.run()
	w.until(second, "SENT/1")
	third := w.publish("E1", "three")
	w.until(third, "SENT/1")
	same(t, w.threads(), []any{nil, 501})
}

func TestAnAlertCannotOvertakeTheOneBeforeIt(t *testing.T) {
	w := newWorld(t)
	w.answers(func(_ call, n int) (int, string) {
		if n == 1 {
			return refuse(503)
		}
		return 0, ""
	})
	first := w.publish("E1", "one")
	second := w.publish("E1", "two")
	other := w.publish("E2", "other")
	w.run()
	w.until(first, "PENDING/1/HTTP 503")
	w.until(other, "SENT/1")
	w.quiet()
	same(t, w.texts(), alertTexts("one", "other"))
	w.rest(time.Second)
	w.until(second, "SENT/1")
	same(t, w.texts()[2:], alertTexts("one", "two"))
	same(t, w.threads()[2:], []any{nil, 503})
	same(t, w.touches("I1"), "3")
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
	id := w.publish("E1", "one")
	w.run()
	w.until(id, "SENT/1")
	same(t, len(w.requests()), 1)
	same(t, tries.Load(), 7)
	same(t, w.touches("I1"), "1")
	same(t, w.clock.longWaits(), []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second, 15 * time.Second})
	if logs := w.logs.String(); strings.Contains(logs, "the database is away") || strings.Contains(logs, "fake") {
		t.Fatal(logs)
	}
}

func TestARepeatedRecordHasNoSecondEffect(t *testing.T) {
	w := newWorld(t)
	id := w.publish("E1", "one")
	row, lane, ctx := w.row(id), w.lanes[0], testkit.Context(t)
	sent, err := lane.deliver(ctx, row)
	must(t, err)
	must(t, lane.record(ctx, row, sent, w.clock.Now()))
	before := *w.row(id).SentAt
	sent.messageID = 999
	must(t, lane.record(ctx, row, sent, w.clock.Now().Add(time.Hour)))
	same(t, *w.row(id).SentAt, before)
	same(t, *w.row(id).MessageID, 501)
	same(t, w.touches("I1"), "1")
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
			id := w.publish("E1", "one")
			later := w.publish("E1", "two")
			err := w.Run(ctx)
			if (err == nil) != (name == "drain") {
				t.Fatalf("%v", err)
			}
			same(t, w.status(id), "SENT/1")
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
	id := w.publish("E1", "one")
	stop := w.run()
	<-accepted
	_ = stop()
	same(t, w.status(id), "PENDING/0")
	w.restart(nil)
	w.run()
	w.until(id, "SENT/1")
	same(t, w.texts(), alertTexts("one", "one"))
}

func TestFiveFailuresGiveOneNotice(t *testing.T) {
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
	id := w.publish("E1", "one")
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
		same(t, w.touches("I1"), "1")
		w.rest(c.delay)
	}
	w.until(id, "FAILED/5/HTTP 400")
	w.eventually(func() bool { return len(w.requests()) == 6 })
	same(t, w.requests()[5].text(), "Delivery failed: D1")
	same(t, w.touches("I1"), "2")
	w.rest(time.Hour)
	same(t, len(w.requests()), 6)
	if logs := w.logs.String(); strings.Contains(logs, "secret text") || strings.Contains(logs, "a.test") || strings.Contains(logs, "fake") {
		t.Fatal(logs)
	}
}

func TestAnAlertOlderThanADayIsNotSent(t *testing.T) {
	w := newWorld(t)
	id := w.publish("E1", "one")
	w.clock.Advance(24 * time.Hour)
	w.run()
	w.until(id, "FAILED/1/EXPIRED")
	w.eventually(func() bool { return len(w.requests()) == 1 })
	same(t, w.texts(), []string{"Delivery failed: D1"})
}

func TestTwoRecordsOfOneSendAtTheSameTimeHaveOneEffect(t *testing.T) {
	w := newWorld(t)
	id := w.publish("E1", "one")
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
	same(t, w.touches("I1"), "1")
}

func TestARecordThatNeverSucceedsEndsTenSecondsAfterTheStop(t *testing.T) {
	w := newWorld(t)
	failed := make(chan struct{}, 100000)
	w.whenTouched(func(context.Context, store.Tx, string) error {
		failed <- struct{}{}
		return errors.New("away")
	})
	id := w.publish("E1", "one")
	stop := w.run()
	<-failed
	_ = stop()
	same(t, w.status(id), "PENDING/0")
	same(t, len(w.requests()), 1)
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
	id := w.publish("E1", "one")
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
