//go:build integration

package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func (w *world) researchOf(event, kind string) string {
	w.t.Helper()
	sent, _, err := store.One[time.Time](testkit.Context(w.t), w.store, `SELECT min(sent_at) FROM tank.telegram_messages
WHERE kind = 'CARD' AND event_id = @event`, pgx.NamedArgs{"event": event})
	must(w.t, err)
	return event + ` RESEARCH research:` + event + ` 4 {"kind":"RESEARCH","event_id":"` + event + `","card_kind":"` + kind +
		`","card_sent_at":"` + timeprec.ISO(sent) + `"}`
}

func TestTheResearchIsAskedBeforeTheOpsCardIsTouched(t *testing.T) {
	w := newWorld(t)
	var asked atomic.Int32
	w.whenTouched(func(context.Context, store.Tx, string) error {
		w.mu.Lock()
		defer w.mu.Unlock()
		asked.Store(int32(w.asked))
		return nil
	})
	id := w.publish(cardSpec{version: 1, kind: rows.CardFull})
	w.run()
	w.until(id, "SENT/1")
	same(t, asked.Load(), 1)
	same(t, w.posts(), []string{w.researchOf("E1", "FULL")})
}

func TestTheFirstDeliveredCardOfAnEventAsksForResearchOnce(t *testing.T) {
	w := newWorld(t)
	first := w.publish(cardSpec{version: 1, kind: rows.CardPreliminary})
	same(t, w.posts(), []string{})
	w.run()
	w.until(first, "SENT/1")
	same(t, w.posts(), []string{w.researchOf("E1", "PRELIMINARY")})

	full := w.publish(cardSpec{version: 2, kind: rows.CardFull, immediate: true})
	w.until(full, "SENT/1")
	update := w.publish(cardSpec{version: 3, kind: rows.CardUpdate, immediate: true})
	w.until(update, "SENT/1")
	same(t, w.posts(), []string{w.researchOf("E1", "PRELIMINARY")})

	other := w.publish(cardSpec{event: "E2", version: 1, kind: rows.CardPartial})
	w.until(other, "SENT/1")
	same(t, w.posts(), []string{w.researchOf("E1", "PRELIMINARY"), w.researchOf("E2", "PARTIAL")})
}

func TestACardThatWasNotDeliveredAsksForNoResearch(t *testing.T) {
	w := newWorld(t)
	var tries atomic.Int32
	w.answers(func(c call, _ int) (int, string) {
		if c.body["chat_id"] != json.Number("-1002") && tries.Add(1) <= 5 {
			return refuse(400)
		}
		return 0, ""
	})
	lost := w.publish(cardSpec{version: 1, kind: rows.CardFull})
	w.run()
	for n, delay := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second} {
		w.until(lost, fmt.Sprintf("PENDING/%d/HTTP 400", n+1))
		w.quiet()
		w.rest(delay)
	}
	w.until(lost, "FAILED/5/HTTP 400")
	same(t, w.posts(), []string{})
	next := w.publish(cardSpec{version: 2, kind: rows.CardFull, immediate: true})
	w.until(next, "SENT/1")
	same(t, w.posts(), []string{w.researchOf("E1", "FULL")})
}

func TestACardOfAnEventThatIsNotOpenAsksForNoResearch(t *testing.T) {
	w := newWorld(t)
	w.execute(`UPDATE tank.events SET lifecycle = 'CLOSED' WHERE event_id = 'E1'`)
	id := w.publish(cardSpec{version: 1, kind: rows.CardFull})
	w.run()
	w.until(id, "SENT/1")
	same(t, w.posts(), []string{})
}

func TestARepeatedRecordOfTheFirstCardAsksForResearchOnce(t *testing.T) {
	w := newWorld(t)
	var tries atomic.Int32
	w.whenTouched(func(context.Context, store.Tx, string) error {
		if tries.Add(1) < 3 {
			return errors.New("the database is away")
		}
		return nil
	})
	id := w.publish(cardSpec{version: 1, kind: rows.CardFull})
	row, lane, ctx := w.row(id), w.lanes[0], testkit.Context(t)
	sent, err := lane.deliver(ctx, row)
	must(t, err)
	for range 2 {
		if err := lane.record(ctx, row, sent, w.clock.Now()); err == nil {
			t.Fatal("the record must fail")
		}
	}
	same(t, w.posts(), []string{})
	must(t, lane.record(ctx, row, sent, w.clock.Now()))
	must(t, lane.record(ctx, row, sent, w.clock.Now()))
	same(t, w.posts(), []string{w.researchOf("E1", "FULL")})
}

func TestAShortCardLinksItsSourceAndAnUpdateStartsNoSecondResearch(t *testing.T) {
	w := newWorld(t)
	first := w.publish(cardSpec{version: 1, kind: rows.CardFirst, linked: true})
	w.run()
	w.until(first, "SENT/1")
	update := w.publish(cardSpec{version: 2, kind: rows.CardUpdate, immediate: true, linked: true})
	w.until(update, "SENT/1")
	same(t, w.posts(), []string{w.researchOf("E1", "FIRST")})
	sent := []string{}
	for _, c := range w.requests() {
		if c.body["chat_id"] == json.Number("-1001") {
			sent = append(sent, c.body["text"].(string))
		}
	}
	same(t, sent, []string{
		"<b>FIRST v1</b>\n<a href=\"https://a.test/1\">a.test</a> · 14:30 UTC",
		"<b>UPDATE v2</b>\n<a href=\"https://a.test/1\">a.test</a> · 14:30 UTC",
	})
}
