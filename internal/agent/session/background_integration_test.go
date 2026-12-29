//go:build integration

package session

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/timer"
)

func research(event string) contracts.Input {
	raw, err := json.Marshal(rows.ResearchPayload{Kind: "RESEARCH", EventID: event, CardKind: "FULL"})
	if err != nil {
		panic(err)
	}
	return contracts.Input{
		To: contracts.Address{EventID: event}, Kind: contracts.Research, Key: contracts.KeyResearch(event),
		Priority: contracts.ResearchPriority, Payload: raw,
	}
}

func wake(event string, minute int) contracts.Input {
	tick := testkit.Now().Add(time.Duration(minute) * time.Minute)
	raw, err := json.Marshal(rows.WakePayload{Kind: "SCHEDULE_WAKE", EventID: event, WatchID: "W", Question: "q"})
	if err != nil {
		panic(err)
	}
	return contracts.Input{
		To: contracts.Address{EventID: event}, Kind: contracts.ScheduleWake, Key: contracts.KeyScheduleWake("W", tick),
		Priority: contracts.WakePriority, IfIdle: true, Payload: raw,
	}
}

func (w *world) due(s *Service, busy []string, n int) string {
	w.t.Helper()
	jobs, err := source{s}.Due(w.ctx(), w.clock.Now(), busy, n)
	must(w.t, err)
	keys := make([]string, len(jobs))
	for i, j := range jobs {
		keys[i] = j.sessionID
	}
	return strings.Join(keys, " ")
}

func TestABackgroundInputIsNotPostedInAReplayOrWithOneSlot(t *testing.T) {
	w := newWorld(t)
	w.event("E")
	replay := w.serviceWith(func(settings *config.Settings) { settings.Replay = true })
	single := w.service()
	single.loop.Slots = 1
	for _, s := range []*Service{replay, single} {
		for _, in := range []contracts.Input{research("E"), wake("E", 0)} {
			posted, err := w.post(s, in)
			must(t, err)
			if !posted.Skipped || posted.Duplicate || posted.SessionID != "" {
				t.Fatalf("%+v", posted)
			}
		}
	}
	same(t, w.sessions(), "")
	same(t, w.list(`SELECT dedup_key FROM tank.agent_messages`, nil), "")

	live := w.service()
	posted, err := w.post(live, research("E"))
	must(t, err)
	if posted.Skipped || posted.Duplicate {
		t.Fatalf("%+v", posted)
	}
	same(t, w.list(`SELECT dedup_key || ' ' || priority FROM tank.agent_messages`, nil), "research:E 4")
	again, err := w.post(live, research("E"))
	must(t, err)
	if !again.Duplicate || again.Skipped {
		t.Fatalf("%+v", again)
	}
}

func TestAWakeIsPostedOnlyToAnIdleSession(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F", "G", "H")
	skipped := func(event string, minute int) bool {
		t.Helper()
		posted, err := w.post(s, wake(event, minute))
		must(t, err)
		return posted.Skipped
	}
	e := w.mustPost(s, fired("E", "1"))
	if !skipped("E", 0) {
		t.Fatal("a wake joined a waiting input")
	}
	same(t, w.waiting(e), "watch:1")

	f := w.mustPost(s, fired("F", "2"))
	w.exec(`DELETE FROM tank.agent_messages WHERE session_id = $1`, f)
	w.exec(`UPDATE tank.agent_sessions SET turn_started_at = $2 WHERE session_id = $1`, f, testkit.Now())
	if !skipped("F", 0) {
		t.Fatal("a wake joined a running turn")
	}
	w.exec(`UPDATE tank.agent_sessions SET turn_started_at = NULL, turn_attempts = 1 WHERE session_id = $1`, f)
	if !skipped("F", 0) {
		t.Fatal("a wake joined a turn that waits for its retry")
	}
	same(t, w.waiting(f), "")

	if skipped("G", 0) {
		t.Fatal("a wake to an event without a session was skipped")
	}
	if !skipped("G", 20) {
		t.Fatal("a second wake joined the first")
	}
	same(t, w.list(`SELECT dedup_key || ' ' || priority FROM tank.agent_messages WHERE dedup_key LIKE 'wake:%'`, nil),
		"wake:W:20261224T0000 3")

	h := w.mustPost(s, fired("H", "3"))
	w.settle(s)
	same(t, w.waiting(h), "")
	if skipped("H", 0) {
		t.Fatal("a wake to an idle session was skipped")
	}
}

func TestBackgroundTurnsLeaveOneSlotFree(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E", "F", "G", "H", "I")
	same(t, s.loop.Slots, 4)
	ids := map[string]string{}
	for _, event := range []string{"E", "F", "G", "H"} {
		w.telegramReport(event)
		ids[event] = w.mustPost(s, research(event))
	}
	same(t, w.due(s, nil, 4), ids["E"]+" "+ids["F"]+" "+ids["G"])
	same(t, w.due(s, []string{ids["E"], ids["F"], ids["G"]}, 1), "")

	var mu sync.Mutex
	background, most := 0, 0
	release := make(chan struct{})
	w.onRun(func(ctx context.Context, turn contracts.Turn) (string, error) {
		if turn.Kind != contracts.Research {
			return "", nil
		}
		mu.Lock()
		background++
		most = max(most, background)
		mu.Unlock()
		select {
		case <-release:
		case <-ctx.Done():
		}
		mu.Lock()
		background--
		mu.Unlock()
		return "", nil
	})
	stop := w.start(s)
	defer stop()
	testkit.Eventually(t, patience, func() bool { return len(w.ran()) == 3 })
	i := w.mustPost(s, fired("I", "1"))
	testkit.Eventually(t, patience, func() bool { return w.read(i) == "watch:1" && w.session(i).TurnStartedAt == nil })
	same(t, w.waiting(ids["H"]), "research:H")
	close(release)
	testkit.Eventually(t, patience, func() bool { return len(w.ran()) == 5 && s.loop.Idle() })
	mu.Lock()
	defer mu.Unlock()
	same(t, most, 3)
	same(t, w.read(ids["H"]), "research:H")
}

func TestABackgroundTurnThatWaitsForItsRetryKeepsTheBackgroundSlot(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	s.loop.Slots = 2
	w.event("E", "F", "G")
	w.telegramReport("E")
	w.telegramReport("F")
	e := w.mustPost(s, research("E"))
	w.onRun(failing("overloaded"))
	w.settle(s)
	if session := w.session(e); session.TurnAttempts != 1 || session.TurnStartedAt == nil {
		t.Fatalf("%+v", session)
	}
	f := w.mustPost(s, research("F"))
	same(t, w.due(s, nil, 2), "")
	g := w.mustPost(s, fired("G", "1"))
	same(t, w.due(s, nil, 2), g)
	w.clock.Advance(pauseAfterFailure)
	same(t, w.due(s, nil, 2), e+" "+g)
	same(t, w.due(s, []string{g}, 1), e)

	w.onRun(func(context.Context, contracts.Turn) (string, error) { return "", nil })
	w.settle(s)
	same(t, w.read(e)+" / "+w.read(f)+" / "+w.read(g), "research:E / research:F / watch:1")
}

func TestAnUrgentInputFreesABackgroundTurnThatWaitsForItsRetry(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	s.loop.Slots = 2
	w.event("E", "F")
	e := w.mustPost(s, research("E"))
	w.onRun(failing("overloaded"))
	w.settle(s)
	f := w.mustPost(s, research("F"))
	w.clock.Advance(pauseAfterFailure)
	same(t, w.due(s, []string{f}, 1), "")
	w.mustPost(s, fired("E", "1"))
	same(t, w.due(s, []string{f}, 1), e)

	w.onRun(func(ctx context.Context, turn contracts.Turn) (string, error) {
		if turn.Input.DedupKey != nil && *turn.Input.DedupKey == "research:E" {
			<-ctx.Done()
			return "", ctx.Err()
		}
		return "", nil
	})
	w.settle(s)
	same(t, w.read(e), "research:E | watch:1 | research:E:1 | research:E:3")
	if session := w.session(e); session.Status != rows.SessionOpen || session.TurnAttempts != 0 {
		t.Fatalf("%+v", session)
	}
}

func TestAnUrgentInputOfABackgroundSessionTakesAnOrdinarySlot(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	s.loop.Slots = 2
	w.event("E", "F")
	e := w.mustPost(s, research("E"))
	f := w.mustPost(s, research("F"))
	w.mustPost(s, fired("F", "1"))
	same(t, w.due(s, []string{e}, 1), f)
}

func TestAScheduledWakeGoesBeforeAWaitingResearch(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	s.loop.Slots = 2
	w.event("A", "B", "C")
	w.telegramReport("B")
	w.telegramReport("C")
	b := w.mustPost(s, research("B"))
	c := w.mustPost(s, research("C"))
	a := w.mustPost(s, wake("A", 0))
	same(t, w.list(`SELECT dedup_key || ' ' || priority FROM tank.agent_messages ORDER BY id`, nil),
		"research:B 4 | research:C 4 | wake:W:20261224T0000 3")
	same(t, w.due(s, nil, 2), a)
	same(t, w.due(s, []string{a}, 1), "")
	w.settle(s)
	var order []string
	for _, turn := range w.ran() {
		order = append(order, turn.Session.SessionID)
	}
	same(t, order, []string{a, b, c})
}

func (w *world) telegramReport(event string) {
	w.t.Helper()
	w.exec(`INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, content, status, created_at)
VALUES ('OUT', 'ANSWER', $1, -1, $2, '{}', 'PENDING', $3)`, rows.TelegramKeyReport(event, 0), event, testkit.Now())
}

func TestAnUrgentInputEndsARunningBackgroundTurn(t *testing.T) {
	for _, c := range []struct {
		name      string
		in        contracts.Input
		published bool
		read      string
		resumed   string
	}{
		{"research", research("E"), false, "research:E | watch:1 | research:E:1 | research:E:3", "4 true"},
		{"research with its report", research("E"), true, "research:E | watch:1", ""},
		{"wake", wake("E", 0), false, "wake:W:20261224T0000 | watch:1", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			s := w.service()
			w.event("E")
			id := w.mustPost(s, c.in)
			var first sync.Once
			running := make(chan struct{})
			w.onRun(func(ctx context.Context, turn contracts.Turn) (string, error) {
				held := false
				if contracts.Background(turn.Kind) {
					first.Do(func() { held = true })
				}
				if !held {
					return "", nil
				}
				close(running)
				<-ctx.Done()
				return "", ctx.Err()
			})
			stop := w.start(s)
			defer stop()
			<-running
			time.Sleep(100 * time.Millisecond)
			if w.session(id).TurnStartedAt == nil {
				t.Fatal("the turn ended without an urgent input")
			}
			if c.published {
				w.telegramReport("E")
			}
			w.mustPost(s, fired("E", "1"))
			testkit.Eventually(t, patience, func() bool { return w.read(id) == c.read && s.loop.Idle() })
			session := w.session(id)
			if session.Status != rows.SessionOpen || session.TurnStartedAt != nil || session.TurnAttempts != 0 {
				t.Fatalf("%+v", session)
			}
			same(t, w.waiting(id), "")
			same(t, w.list(`SELECT priority::text || ' ' || (content->'payload'->>'resumed')
FROM tank.agent_messages WHERE dedup_key LIKE 'research:E:%' ORDER BY id LIMIT 1`, nil), c.resumed)
			w.mu.Lock()
			defer w.mu.Unlock()
			same(t, len(w.notices)+len(w.answers)+len(w.findings), 0)
		})
	}
}

func TestABackgroundMessageCarriesTheStartOfItsTurn(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.telegramReport("E")
	w.mustPost(s, research("E"))
	w.settle(s)
	turn := w.ran()[0]
	var content rows.InputContent
	must(t, json.Unmarshal(turn.Input.Content, &content))
	if started := turn.Session.TurnStartedAt; started == nil || content.Text == nil ||
		!strings.HasSuffix(*content.Text, " started "+timeprec.ISO(*started)) {
		t.Fatalf("%v %s", started, turn.Input.Content)
	}
}

func (w *world) blocked() (running func() int) {
	var mu sync.Mutex
	count := 0
	w.onRun(func(ctx context.Context, _ contracts.Turn) (string, error) {
		mu.Lock()
		count++
		mu.Unlock()
		<-ctx.Done()
		return "", ctx.Err()
	})
	return func() int {
		mu.Lock()
		defer mu.Unlock()
		return count
	}
}

func TestABackgroundTurnIsEndedAtItsTimeLimit(t *testing.T) {
	for _, c := range []struct {
		in    contracts.Input
		limit time.Duration
	}{{research("E"), 30 * time.Minute}, {wake("E", 0), 10 * time.Minute}} {
		t.Run(string(c.in.Kind), func(t *testing.T) {
			w := newWorld(t)
			s := w.service()
			same(t, s.limits[c.in.Kind], c.limit)
			w.event("E")
			w.telegramReport("E")
			id := w.mustPost(s, c.in)
			running := w.blocked()
			stop := w.start(s)
			defer stop()
			testkit.Eventually(t, patience, func() bool { return running() == 1 })
			w.clock.Advance(c.limit - time.Second)
			time.Sleep(100 * time.Millisecond)
			if w.session(id).TurnStartedAt == nil {
				t.Fatal("the turn ended before its limit")
			}
			w.clock.Advance(time.Second)
			testkit.Eventually(t, patience, func() bool { return w.session(id).TurnStartedAt == nil && s.loop.Idle() })
			session := w.session(id)
			if session.Status != rows.SessionOpen || session.TurnAttempts != 0 || session.NextTurnAt != nil {
				t.Fatalf("%+v", session)
			}
			same(t, running(), 1)
			same(t, w.read(id), c.in.Key)
			same(t, w.waiting(id), "")
			w.mu.Lock()
			defer w.mu.Unlock()
			same(t, len(w.notices)+len(w.answers)+len(w.findings), 0)
		})
	}
}

func TestAnOrdinaryTurnHasNoTimeLimit(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, fired("E", "1"))
	running := w.blocked()
	stop := w.start(s)
	testkit.Eventually(t, patience, func() bool { return running() == 1 })
	w.clock.Advance(6 * time.Hour)
	time.Sleep(100 * time.Millisecond)
	if w.session(id).TurnStartedAt == nil {
		t.Fatal("an ordinary turn was ended")
	}
	stop()
}

func TestAWaitingResearchDoesNotHoldBackTheReminder(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	s.reminders = 1
	w.event("E")
	w.telegramReport("E")
	w.exec(`UPDATE tank.events SET class = NULL`)
	w.item("A")
	id := w.postItem(s, contracts.Address{EventID: "E"}, "A", contracts.ItemAdded).SessionID
	w.onRun(func(_ context.Context, turn contracts.Turn) (string, error) {
		if turn.Kind == contracts.ItemAdded && turn.Input.Seq != nil && *turn.Input.Seq == 1 {
			w.finishItem("A")
			w.mustPost(s, research("E"))
		}
		return "", nil
	})
	w.settle(s)
	same(t, w.read(id), "item:A | reminder:1 | research:E")
	same(t, w.session(id).RemindersSent, 1)
}

func TestTheReaderToolsOfASession(t *testing.T) {
	w := newWorld(t)
	live := w.service()
	call := func(s *Service, name string, trigger contracts.InputKind, args record.Record) (answer any, err error) {
		asked := contracts.ToolCall{SessionID: "S", CallID: "c", EventID: "E", Trigger: trigger}
		if name == "publish_research" {
			err = w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
				answer, err = s.PublishReport(ctx, tx, asked, args)
				return err
			})
			return answer, err
		}
		for _, tool := range s.Tools() {
			if tool.Name == name {
				err = w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
					answer, err = tool.Handle(ctx, tx, asked, args, nil)
					return err
				})
			}
		}
		return answer, err
	}
	report := record.Record{"verdict": "important"}
	answer, err := call(live, "publish_research", contracts.Research, report)
	must(t, err)
	same(t, answer, 2)
	answer, err = call(live, "post_finding", contracts.ScheduleWake, record.Record{"text": "new"})
	must(t, err)
	same(t, answer, record.Record{"posted": true, "parts": int64(1), "delivery_status": "QUEUED"})
	same(t, w.findings, "[E report important E new]")

	for _, trigger := range []contracts.InputKind{contracts.NewItem, contracts.ConditionFired, contracts.ScheduleWake, contracts.UserQuestion} {
		_, err := call(live, "publish_research", trigger, report)
		if err == nil || !strings.Contains(err.Error(), "only in the RESEARCH turn") {
			t.Fatalf("%s: %v", trigger, err)
		}
	}
	replay := w.serviceWith(func(settings *config.Settings) { settings.Replay = true })
	for _, name := range []string{"publish_research", "post_finding"} {
		_, err := call(replay, name, contracts.Research, record.Record{"text": "x"})
		if err == nil || !strings.Contains(err.Error(), "not available in a replay") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	same(t, len(w.findings), 2)
}

func TestATickOfTheWakeScheduleReachesOnlyAnIdleSession(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	minutes, due := int32(20), testkit.Now().Add(20*time.Minute)
	w.tx(func(ctx context.Context, tx store.Tx) error {
		return eventsdb.AddWatch(ctx, tx, rows.Watch{
			WatchID: "W", EventID: "E", Kind: rows.WatchSchedule, Origin: "ANALYST", Text: "Did they confirm?", DueAt: &due,
			ExpiresAt: testkit.Now().Add(48 * time.Hour), Status: rows.WatchArmed, CreatedAt: testkit.Now(), EveryMin: &minutes,
		})
	})
	ticker, err := timer.New(timer.Deps{Store: w.env.Store, Gen: w.env.Gen, Clock: w.clock, Sessions: s})
	must(t, err)
	t.Cleanup(ticker.Close)
	tick := func(minute int) {
		t.Helper()
		w.clock.Set(testkit.Now().Add(time.Duration(minute) * time.Minute))
		must(t, ticker.Tick(w.ctx(), w.clock.Now()))
	}
	wakes := func() string {
		return w.list(`SELECT dedup_key FROM tank.agent_messages WHERE dedup_key LIKE 'wake:%' ORDER BY id`, nil)
	}

	id := w.mustPost(s, fired("E", "1"))
	release := make(chan struct{})
	w.onRun(func(ctx context.Context, turn contracts.Turn) (string, error) {
		if turn.Kind == contracts.ConditionFired {
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		return "", nil
	})
	stop := w.start(s)
	testkit.Eventually(t, patience, func() bool { return w.session(id).TurnStartedAt != nil })
	tick(20)
	same(t, wakes(), "")
	close(release)
	testkit.Eventually(t, patience, func() bool { return w.session(id).TurnStartedAt == nil && s.loop.Idle() })
	stop()

	w.mustPost(s, fired("E", "2"))
	tick(40)
	same(t, wakes(), "")
	same(t, w.waiting(id), "watch:2")
	w.settle(s)

	tick(60)
	same(t, wakes(), "wake:W:20261224T0100")
	same(t, w.list(`SELECT priority::text || ' ' || (content->'payload'->>'question') FROM tank.agent_messages WHERE dedup_key LIKE 'wake:%'`, nil),
		"3 Did they confirm?")
	w.settle(s)
	turns := w.ran()
	if last := turns[len(turns)-1]; last.Kind != contracts.ScheduleWake || len(turns) != 3 {
		t.Fatalf("%+v", turns)
	}
	same(t, w.read(id), "watch:1 | watch:2 | wake:W:20261224T0100")
	same(t, w.list(`SELECT status || ' ' || to_char(due_at AT TIME ZONE 'UTC', 'HH24:MI') FROM tank.watches`, nil), "ARMED 01:20")
}
