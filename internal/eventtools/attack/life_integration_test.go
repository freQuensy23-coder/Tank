//go:build integration

package attack_test

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/outbox"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/timer"
)

const wrongs = `
SELECT 'merged story with an article ' || item_id FROM tank.events e JOIN tank.items i USING (event_id)
 WHERE lifecycle = 'MERGED'
UNION ALL SELECT 'merged story with an armed date ' || milestone_id FROM tank.events e JOIN tank.milestones m USING (event_id)
 WHERE lifecycle = 'MERGED' AND m.status = 'ARMED'
UNION ALL SELECT 'merged story with waiting input ' || m.dedup_key FROM tank.events e JOIN tank.agent_sessions s USING (event_id)
 JOIN tank.agent_messages m USING (session_id) WHERE lifecycle = 'MERGED' AND m.seq IS NULL AND m.kind = 'INPUT'
UNION ALL SELECT 'decision with ' || n || ' alerts ' || decision_id FROM (SELECT d.decision_id, d.send, (SELECT count(*)
 FROM tank.telegram_messages t WHERE t.decision_id = d.decision_id AND t.kind = 'ALERT') n FROM tank.decisions d) x
 WHERE n <> CASE WHEN send THEN 1 ELSE 0 END
UNION ALL SELECT 'fired date told ' || n || ' times ' || milestone_id FROM (SELECT x.milestone_id, (SELECT count(*)
 FROM tank.agent_messages m WHERE m.dedup_key = 'milestone:' || x.milestone_id) n FROM tank.milestones x WHERE status = 'FIRED') y
 WHERE n <> 1
UNION ALL SELECT 'armed dates of one name ' || event_id FROM tank.milestones WHERE status = 'ARMED'
 GROUP BY event_id, lower(trim(text)) HAVING count(*) > 1
UNION ALL SELECT 'article without its message ' || item_id FROM tank.items i WHERE status = 'WITH_AGENT' AND NOT EXISTS (
 SELECT 1 FROM tank.agent_messages m WHERE m.session_id = i.session_id AND m.seq IS NULL
 AND m.content -> 'payload' ->> 'item_id' = i.item_id)
UNION ALL SELECT 'article in the session of another story ' || item_id FROM tank.items i JOIN tank.agent_sessions s USING (session_id)
 WHERE i.status = 'WITH_AGENT' AND i.event_id <> s.event_id
UNION ALL SELECT 'article done without a decision ' || item_id FROM tank.items i WHERE status = 'DONE'
 AND NOT EXISTS (SELECT 1 FROM tank.decisions d WHERE d.item_id = i.item_id)`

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
	telegram := &chat{rng: rand.New(rand.NewPCG(rng.Uint64(), 1))}
	sender, err := outbox.NewSender(outbox.SenderDeps{
		Store: w.base.Store, Clock: pacedClock{w.base.Clock}, Log: quiet, Outbox: w.box, Client: telegram,
		OpsCards: w.cards, Notices: w.notices,
	})
	must(t, err)
	minute, err := timer.New(timer.Deps{Store: w.base.Store, Gen: w.gen, Clock: w.base.Clock, Log: quiet, Sessions: w.work})
	must(t, err)
	ctx, stop := context.WithCancel(w.ctx())
	var sending sync.WaitGroup
	sending.Go(func() { _ = sender.Run(ctx) })
	defer sending.Wait()
	defer stop()

	const count = 6
	made, stories := 100, make([]string, count)
	begin := func(n int) {
		made++
		stories[n], _ = w.story(made)
	}
	for n := range count {
		begin(n)
	}
	random := func() (tool, raw string) {
		switch pick := rng.IntN(20); {
		case pick < 6:
			return "decide", alert(fmt.Sprint("Step ", rng.IntN(1000)))
		case pick < 10:
			return "decide", silence()
		case pick < 13:
			return "decide", sameStory(stories[rng.IntN(count)])
		case pick < 15:
			return "get_market_truth", every()["get_market_truth"]
		case pick < 18:
			due := w.base.Clock.Now().Add(time.Duration(rng.IntN(40)) * time.Hour)
			return "schedule_milestone", milestone([]string{"Vote", "vote", "Launch"}[rng.IntN(3)], due)
		}
		return "get_event", `{}`
	}
	answers := map[string]int{}
	for round := range 60 {
		for n, story := range stories {
			if w.list(`SELECT event_id FROM tank.events WHERE event_id = $1 AND lifecycle = 'OPEN'`, story) == "" {
				begin(n)
			}
			made++
			must(t, w.post(stories[n], w.fresh(made)))
		}
		var calls []contracts.ToolCall
		for _, owned := range strings.Split(w.list(
			`SELECT item_id || ' ' || session_id FROM tank.items WHERE status = 'WITH_AGENT' ORDER BY item_id DESC LIMIT 12`), " | ") {
			item, session, _ := strings.Cut(owned, " ")
			tool, raw := random()
			calls = append(calls, w.about(item, session, tool, raw))
		}
		made++
		news, target := w.fresh(made), stories[rng.IntN(count)]
		var around sync.WaitGroup
		around.Go(func() {
			if err := w.post(target, news); err != nil {
				t.Errorf("round %d, news: %v", round, err)
			}
		})
		around.Go(func() {
			if err := minute.Tick(w.ctx(), w.base.Clock.Now()); err != nil {
				t.Errorf("round %d, timer: %v", round, err)
			}
		})
		for i, result := range w.together(calls...) {
			if result.Status == rows.ToolError {
				t.Errorf("round %d, %s: %s", round, calls[i].Tool, result.Text)
			}
			answers[fmt.Sprint(calls[i].Tool, " ", result.Status)]++
		}
		around.Wait()
		if found := w.list(wrongs); found != "" {
			t.Fatalf("round %d: %s", round, found)
		}
		w.base.Clock.Advance([]time.Duration{time.Minute, 20 * time.Minute, 3 * time.Hour, 3 * time.Hour, 30 * time.Hour}[rng.IntN(5)])
	}
	same(t, w.deadlocks(), "0")
	t.Log(answers, telegram.sent.Load(), w.list(`SELECT concat(lifecycle, ' ', count(*)) FROM tank.events GROUP BY lifecycle`),
		w.list(`SELECT concat(kind, ' ', status, ' ', count(*)) FROM tank.telegram_messages GROUP BY kind, status ORDER BY 1`),
		w.list(`SELECT concat(status, ' ', count(*)) FROM tank.milestones GROUP BY status ORDER BY 1`))
}
