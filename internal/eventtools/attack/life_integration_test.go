//go:build integration

package attack_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/opsnotice"
	"github.com/freQuensy23-coder/Tank/internal/outbox"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/timer"
	"github.com/freQuensy23-coder/Tank/internal/watch/watchtest"
)

const wrongs = `
SELECT 'merged event with a waiting card ' || event_id FROM tank.events e JOIN tank.telegram_messages t USING (event_id)
 WHERE lifecycle = 'MERGED' AND t.kind = 'CARD' AND t.status = 'PENDING'
UNION ALL SELECT 'merged event with news ' || event_id FROM tank.events e JOIN tank.event_items r USING (event_id)
 WHERE lifecycle = 'MERGED'
UNION ALL SELECT 'merged event with an armed watch ' || event_id FROM tank.events e JOIN tank.watches w USING (event_id)
 WHERE lifecycle = 'MERGED' AND w.status = 'ARMED'
UNION ALL SELECT 'merged event with waiting input ' || m.dedup_key FROM tank.events e JOIN tank.agent_sessions s USING (event_id)
 JOIN tank.agent_messages m USING (session_id) WHERE lifecycle = 'MERGED' AND m.seq IS NULL
UNION ALL SELECT 'merge told ' || n || ' times ' || event_id FROM (SELECT e.event_id, (SELECT count(*) FROM tank.agent_messages m
 WHERE m.dedup_key = 'merge:' || e.event_id) n FROM tank.events e WHERE lifecycle = 'MERGED') x WHERE n <> 1
UNION ALL SELECT concat('fired rule told ', n, ' times ', watch_id) FROM (SELECT w.watch_id, (SELECT count(*) FROM tank.agent_messages m
 WHERE m.dedup_key = 'watch:' || w.watch_id) n FROM tank.watches w WHERE kind = 'METRIC' AND status = 'FIRED') x WHERE n <> 1
UNION ALL SELECT 'closed event with work ' || event_id FROM tank.events e WHERE lifecycle = 'CLOSED'
 AND EXISTS (SELECT 1 FROM tank.telegram_messages t WHERE t.event_id = e.event_id AND kind = 'CARD' AND status = 'PENDING')
UNION ALL SELECT 'live milestones of one name ' || event_id FROM tank.watches WHERE kind = 'MILESTONE'
 AND status IN ('ARMED', 'FIRED') GROUP BY event_id, lower(text) HAVING count(*) > 1
UNION ALL SELECT 'item without its message ' || item_id FROM tank.items i WHERE status = 'WITH_AGENT' AND NOT EXISTS (
 SELECT 1 FROM tank.agent_messages m WHERE m.session_id = i.session_id AND m.seq IS NULL
 AND m.content -> 'payload' ->> 'item_id' = i.item_id)
UNION ALL SELECT 'card sent before an older one ' || a.event_id FROM tank.telegram_messages a JOIN tank.telegram_messages b
 ON a.event_id = b.event_id AND a.kind = 'CARD' AND b.kind = 'CARD' AND a.card_version < b.card_version
 WHERE b.status = 'SENT' AND a.message_id > b.message_id
UNION ALL SELECT 'event with two first cards ' || c.event_id FROM tank.cards c JOIN tank.telegram_messages t
 ON t.event_id = c.event_id AND t.card_version = c.version AND t.kind = 'CARD' AND t.status IN ('SENT', 'PENDING')
 WHERE c.kind = 'FIRST' GROUP BY c.event_id HAVING count(*) > 1`

type chat struct {
	contracts.TelegramClient
	sent atomic.Int64
	rng  *rand.Rand
	mu   sync.Mutex
}

func (c *chat) answer(method string) (contracts.TelegramReceipt, error) {
	c.mu.Lock()
	luck := c.rng.IntN(10)
	c.mu.Unlock()
	time.Sleep(time.Duration(luck) * time.Millisecond)
	switch luck {
	case 0:
		return contracts.TelegramReceipt{}, &contracts.TelegramAPIError{Method: method, HTTPStatus: 500}
	case 1:
		return contracts.TelegramReceipt{}, &contracts.TelegramAPIError{Method: method, HTTPStatus: 429, After: time.Minute}
	}
	return contracts.TelegramReceipt{MessageID: c.sent.Add(1)}, nil
}

func (c *chat) SendText(context.Context, contracts.TextMessage) (contracts.TelegramReceipt, error) {
	return c.answer("sendMessage")
}

func (c *chat) SendRich(context.Context, int64, json.RawMessage, *int64) (contracts.TelegramReceipt, error) {
	return c.answer("sendRichMessage")
}

func (c *chat) SendDocument(context.Context, contracts.FileMessage) (contracts.TelegramReceipt, error) {
	return c.answer("sendDocument")
}

func (c *chat) SendPhoto(context.Context, contracts.FileMessage) (contracts.TelegramReceipt, error) {
	return c.answer("sendPhoto")
}

func (c *chat) EditText(context.Context, int64, int64, string) error {
	_, err := c.answer("editMessageText")
	return err
}

type pacedClock struct{ *clock.Fake }

func (pacedClock) Sleep(ctx context.Context, _ time.Duration) error {
	return clock.System{}.Sleep(ctx, 5*time.Millisecond)
}

type truthOfTimer struct {
	truths
	*watchtest.Truth
}

func (t truthOfTimer) Compute(ctx context.Context, eventID, tokenID string, cutoff time.Time) (*rows.Analysis, error) {
	return t.truths.Compute(ctx, eventID, tokenID, cutoff)
}

func (w *world) copied(n int) string {
	w.t.Helper()
	id, reading := fmt.Sprintf("EVT-%026d", n), fmt.Sprintf("OBS-%026d", n)
	w.exec(`INSERT INTO tank.events SELECT (jsonb_populate_record(e, jsonb_build_object('event_id', $2::text,
 'known_at', e.known_at + make_interval(secs => $3::int)))).* FROM tank.events e WHERE event_id = $1`, bound, id, n)
	w.exec(`INSERT INTO tank.event_items SELECT (jsonb_populate_record(r,
 replace(to_jsonb(r)::text, 'OBS-00000000000000000000000001', $2)::jsonb || jsonb_build_object('event_id', $3::text))).*
FROM tank.event_items r WHERE event_id = $1`, bound, reading, id)
	w.exec(`INSERT INTO tank.token_analyses SELECT (jsonb_populate_record(a,
 jsonb_build_object('event_id', $2::text, 'analysis_id', a.analysis_id || $2::text))).* FROM tank.token_analyses a WHERE event_id = $1`,
		bound, id)
	return id
}

func (w *world) fresh(n int) string {
	w.t.Helper()
	id := fmt.Sprintf("ITM-%026d", n)
	w.exec(`INSERT INTO tank.items (item_id, source_id, external_id, title, observed_at, status)
VALUES ($1::text, 'S14', $1::text, 'Protocol launches', $2, 'NEW')`, id, w.base.Clock.Now())
	return id
}

func TestTheLifeOfEventsUnderToolsTimerSenderAndNews(t *testing.T) {
	for seed := range uint64(3) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			live(t, rand.New(rand.NewPCG(seed, 7)))
		})
	}
}

func live(t *testing.T, rng *rand.Rand) {
	w := newWorld(t)
	quiet := slog.New(slog.DiscardHandler)
	notices, err := opsnotice.New(opsnotice.Deps{Store: w.base.Store, Gen: w.gen, Outbox: w.box, OpsChat: opsChat})
	must(t, err)
	telegram := &chat{rng: rand.New(rand.NewPCG(rng.Uint64(), 1))}
	sender, err := outbox.NewSender(outbox.SenderDeps{
		Store: w.base.Store, Gen: w.gen, Clock: pacedClock{w.base.Clock}, Log: quiet, Outbox: w.box,
		Client: telegram, OpsCards: w.cards, Notices: notices, Sessions: w.work,
	})
	must(t, err)
	holds := &watchtest.Truth{Answer: func(context.Context, watchtest.Read) (record.Record, error) {
		return record.Record{}, nil
	}}
	minute, err := timer.New(timer.Deps{
		Store: w.base.Store, Gen: w.gen, Clock: w.base.Clock, Log: quiet, Truth: truthOfTimer{truths{w}, holds}, Sessions: w.work,
	})
	must(t, err)
	defer minute.Close()
	ctx, stop := context.WithCancel(w.ctx())
	var sending sync.WaitGroup
	sending.Go(func() { _ = sender.Run(ctx) })
	defer sending.Wait()
	defer stop()

	const count = 6
	made := 100
	events, sessions, items := make([]string, count), make([]string, count), []string{}
	begin := func(n int) {
		made++
		events[n] = w.copied(made)
		sessions[n] = w.session(fmt.Sprint("SES-L", made), events[n])
		must(t, os.MkdirAll(filepath.Join(w.work.Folder(sessions[n]), "workspace"), 0o755))
		items = append(items, w.fresh(made))
	}
	for n := range count {
		begin(n)
	}
	random := func(n int) contracts.ToolCall {
		tool, raw := "", ""
		switch pick := rng.IntN(24); {
		case pick < 12:
			relation := []string{"NEW_FACT", "SAME_FACT", "CONTRADICTION", "NEW_FACT"}[rng.IntN(4)]
			class := []string{"LOW", "MATERIAL", "MAJOR", "SHOCK"}[rng.IntN(4)]
			tool, raw = "report_event", report(`"`+relation+`"`, class, fmt.Sprint("Step ", rng.IntN(1000)))
		case pick < 16:
			tool, raw = "get_market_truth", every()["get_market_truth"]
		case pick < 17:
			tool, raw = "set_watch_condition", metric(rng.IntN(8))
		case pick < 18:
			state := []string{"APPROVED", "LIVE"}[rng.IntN(2)]
			tool, raw = "set_watch_condition", fmt.Sprintf(`{"action": "ARM", "token_id": %q,
"conditions": [{"metric": "event.state", "op": "==", "value": %q}]}`, token, state)
		case pick < 19:
			due := w.base.Clock.Now().Add(6 * time.Hour).Format(time.RFC3339)
			tool, raw = "set_watch_condition", fmt.Sprintf(`{"action": "ARM", "review_at": %q, "review_question": "Done?"}`, due)
		case pick < 21:
			due := w.base.Clock.Now().Add(time.Duration(rng.IntN(40)) * time.Hour)
			tool, raw = "schedule_milestone", milestone([]string{"Vote", "vote", "Launch"}[rng.IntN(3)], due)
		case pick < 22:
			tool, raw = "get_event", `{}`
		default:
			tool, raw = "merge_into", merge(events[rng.IntN(count)])
		}
		return w.call(sessions[n], tool, raw, items[rng.IntN(len(items))])
	}
	accepted := map[string]int{}
	for round := range 60 {
		var calls []contracts.ToolCall
		for n := range count {
			if rng.IntN(3) == 0 && w.list(`SELECT event_id FROM tank.events WHERE event_id = $1 AND lifecycle = 'OPEN'`, events[n]) == "" {
				begin(n)
			}
			calls = append(calls, random(n), random(n))
		}
		made++
		news, target := w.fresh(made), events[rng.IntN(count)]
		items = append(items, news)
		var around sync.WaitGroup
		around.Go(func() {
			err := w.base.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
				item, err := newsdb.Get(ctx, tx, news)
				if err != nil {
					return err
				}
				_, err = w.work.PostItem(ctx, tx, contracts.Address{EventID: target}, *item, contracts.ItemAdded, 0)
				return err
			})
			if err != nil {
				t.Errorf("round %d, news: %v", round, err)
			}
		})
		around.Go(func() {
			if err := minute.Tick(w.ctx(), w.base.Clock.Now()); err != nil {
				t.Errorf("round %d, timer: %v", round, err)
			}
		})
		for i, result := range w.together(calls...) {
			switch {
			case result.Status == rows.ToolError:
				t.Errorf("round %d, %s: %s", round, calls[i].Tool, result.Text)
			case result.Status == rows.ToolOK && !strings.Contains(result.Text, `"EVENT_SCOPE"`) && !strings.Contains(result.Text, `"published":false`):
				accepted[calls[i].Tool]++
			}
		}
		around.Wait()
		if found := w.list(wrongs); found != "" {
			t.Fatalf("round %d: %s", round, found)
		}
		w.base.Clock.Advance([]time.Duration{time.Minute, 20 * time.Minute, 3 * time.Hour, 3 * time.Hour, 30 * time.Hour}[rng.IntN(5)])
	}
	same(t, w.deadlocks(), "0")
	t.Log(accepted, telegram.sent.Load(), w.list(`SELECT concat(lifecycle, ' ', count(*)) FROM tank.events GROUP BY lifecycle`),
		w.list(`SELECT concat(kind, ' ', status, ' ', count(*)) FROM tank.telegram_messages GROUP BY kind, status ORDER BY 1`),
		w.list(`SELECT concat(kind, ' ', status, ' ', count(*)) FROM tank.watches GROUP BY kind, status ORDER BY 1`))
}
