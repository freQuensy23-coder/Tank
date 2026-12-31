//go:build integration

package session

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/agent/modelctx"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestATurnTakesOneInputAndFinishes(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.item("A")
	id := w.postItem(s, "E", "A", contracts.ItemAdded).SessionID
	w.mustPost(s, milestone("E", "W"))
	w.clock.Advance(time.Hour)
	w.onRun(func(_ context.Context, turn contracts.Turn) (string, error) {
		current := w.session(id)
		if current.TurnStartedAt == nil || current.PromptVersion != "prompt-2" || *current.SandboxSpec != "spec-2" ||
			current.TurnAttempts != 0 || !current.LastInputAt.Equal(testkit.Now().Add(time.Hour)) {
			t.Errorf("%+v", current)
		}
		w.decide(turn)
		return "done", nil
	})
	w.settle(s)
	turns := w.ran()
	if len(turns) != 2 || turns[0].Kind != contracts.ItemAdded || turns[0].ItemID != "A" || turns[0].NewsKey != "item:A" ||
		turns[1].Kind != contracts.Milestone || turns[1].MilestoneID != "W" || turns[1].NewsKey != "milestone:W" || turns[1].ItemID != "" || turns[0].Prompt.System != "system" || turns[0].Box == nil || *turns[0].Input.Seq != 1 || *turns[1].Input.Seq != 2 {
		t.Fatalf("%+v", turns)
	}
	var content rows.InputContent
	must(t, json.Unmarshal(turns[0].Input.Content, &content))
	same(t, *content.Text, `ITEM_ADDED {"kind":"ITEM_ADDED","item_id":"A","event_id":"E"} until `+modelctx.EndsAt(w.clock.Now().Add(30*time.Minute)))
	same(t, turns[0].Effort, s.agent.ResearchEffort)
	same(t, w.read(id), "item:A | milestone:W")
	same(t, w.waiting(id), "")
	session := w.session(id)
	if session.TurnStartedAt != nil || session.Status != rows.SessionOpen {
		t.Fatalf("%+v", session)
	}
	same(t, w.browsers, 2)
	same(t, w.opened[0].Sheets, map[string]string{"T": "revision 3"})
	same(t, len(w.recorded()), 0)
	same(t, s.Running(), 0)
}

func TestWithoutFactSheetsTheFolderGetsNone(t *testing.T) {
	w := newWorld(t)
	s := w.serviceWith(func(settings *config.Settings) { settings.TokenContextEnabled = false })
	w.event("E")
	id := w.mustPost(s, milestone("E", "W"))
	w.settle(s)
	same(t, w.session(id).SheetRevisions, map[string]int32{})
	same(t, len(w.opened[0].Sheets), 0)
}

func TestAQuestionIsAnsweredOnce(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, milestone("E", "W"))
	w.settle(s)
	for i, text := range []string{"because", " \n"} {
		w.onRun(func(context.Context, contracts.Turn) (string, error) { return text, nil })
		w.mustPost(s, question(id, int64(i+1)))
		w.settle(s)
	}
	same(t, strings.Join(w.recorded(), " | "), "1 true because | 2 true "+EmptyText)
	turns := w.ran()
	var content rows.InputContent
	must(t, json.Unmarshal(turns[1].Input.Content, &content))
	same(t, *content.Text, "question 1")
	same(t, w.opened[1].Attachments[0].Filename, "1")
}

func TestTheNoticeOfAReplacedSandboxComesBeforeTheText(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, milestone("E", "W"))
	w.replaced = true
	w.mustPost(s, question(id, 1))
	w.settle(s)
	var content rows.InputContent
	must(t, json.Unmarshal(w.ran()[0].Input.Content, &content))
	same(t, *content.Text, ReplacedNotice+"\n\nquestion 1")
}

func TestAResumedTurnIsToldAboutAReplacedSandbox(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.mustPost(s, milestone("E", "1"))
	w.onRun(failing("overloaded"))
	w.settle(s)
	w.replaced = true
	w.onRun(w.deciding(""))
	w.clock.Advance(time.Minute)
	w.settle(s)
	turns := w.ran()
	same(t, len(turns), 2)
	same(t, turns[0].Notice, "")
	same(t, turns[1].Notice, ReplacedNotice)
}

func TestTheOrderOfWork(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	s.loop.Slots = 1
	w.event("E", "F", "G")
	e := w.mustPost(s, milestone("E", "1"))
	f := w.mustPost(s, milestone("F", "2"))
	w.mustPost(s, milestone("E", "3"))
	late := milestone("G", "4")
	late.Priority = rows.NewsPriority + 1
	w.mustPost(s, late)
	w.mustPost(s, milestone("F", "5"))
	w.mustPost(s, question(f, 6))
	w.settle(s)
	var order []string
	for _, turn := range w.ran() {
		order = append(order, *turn.Input.DedupKey)
	}
	same(t, strings.Join(order, " "), "telegram:6 milestone:2 milestone:5 milestone:1 milestone:3 milestone:4")
	same(t, w.read(e), "milestone:1 | milestone:3")
}

func TestNewsHoldsAllPlacesButOne(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	s.loop.Slots = 3
	var mu sync.Mutex
	running, most := map[string]bool{}, 0
	w.onRun(func(ctx context.Context, turn contracts.Turn) (string, error) {
		mu.Lock()
		if running[turn.Session.SessionID] {
			t.Error("two turns of one session")
		}
		running[turn.Session.SessionID] = true
		most = max(most, len(running))
		mu.Unlock()
		testkit.Eventually(t, patience, func() bool {
			mu.Lock()
			defer mu.Unlock()
			return most >= 2
		})
		_ = w.clock.Sleep(ctx, time.Second)
		mu.Lock()
		delete(running, turn.Session.SessionID)
		mu.Unlock()
		w.decide(turn)
		return "", nil
	})
	stop := w.start(s)
	defer stop()
	for i := range 12 {
		event := "E" + string(rune('a'+i))
		w.event(event)
		w.mustPost(s, milestone(event, "1"))
		w.mustPost(s, milestone(event, "2"))
	}
	testkit.Eventually(t, patience, func() bool { return len(w.ran()) == 24 && s.loop.Idle() })
	same(t, most, 2)
	same(t, w.list(`SELECT count(*)::text FROM tank.agent_messages WHERE seq IS NULL`, nil), 0)
}

func TestAPausedTurnKeepsItsSlot(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	s.loop.Slots = 1
	w.event("E", "F")
	e := w.mustPost(s, milestone("E", "1"))
	w.mustPost(s, milestone("F", "2"))
	w.onRun(failing("overloaded"))
	w.settle(s)
	same(t, len(w.ran()), 1)
	session := w.session(e)
	if session.TurnAttempts != 1 || session.TurnStartedAt == nil || !session.NextTurnAt.Equal(testkit.Now().Add(time.Minute)) {
		t.Fatalf("%+v", session)
	}
	w.onRun(w.deciding(""))
	w.clock.Advance(time.Minute)
	w.settle(s)
	turns := w.ran()
	if len(turns) != 3 || turns[1].Session.SessionID != e || turns[1].Input.ID != turns[0].Input.ID || turns[1].Session.NextTurnAt != nil {
		t.Fatalf("%+v", turns)
	}
	session = w.session(e)
	if session.TurnAttempts != 0 || session.TurnStartedAt != nil || session.NextTurnAt != nil {
		t.Fatalf("%+v", session)
	}
}

type slow struct{ error }

func (slow) RetryAfter() time.Duration { return 5 * time.Minute }

func TestThePauseIsOneMinuteWhateverTheProviderAsks(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, milestone("E", "1"))
	w.onRun(func(context.Context, contracts.Turn) (string, error) { return "", slow{errors.New("x")} })
	w.settle(s)
	same(t, w.session(id).NextTurnAt.UTC(), testkit.Now().Add(time.Minute))
}

func TestARestartAtEveryStep(t *testing.T) {
	for name, stage := range map[string]func(w *world, crash func()){
		"while the prompt is built": func(w *world, crash func()) {
			w.build = func() error { crash(); return context.Canceled }
		},
		"while the sandbox opens": func(w *world, crash func()) {
			w.open = func(string, contracts.SessionFiles) error { crash(); return context.Canceled }
		},
		"while the turn runs": func(w *world, crash func()) {
			w.run = func(ctx context.Context, _ contracts.Turn) (string, error) { crash(); return "", ctx.Err() }
		},
		"after the last answer": func(w *world, crash func()) {
			w.run = func(context.Context, contracts.Turn) (string, error) { crash(); return "answer", nil }
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			first := w.service()
			w.event("E")
			id := w.mustPost(first, milestone("E", "W"))
			w.settle(first)
			w.mustPost(first, question(id, 1))
			ctx, crash := context.WithCancel(w.ctx())
			w.mu.Lock()
			stage(w, crash)
			w.mu.Unlock()
			if err := first.Run(ctx); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			same(t, len(w.recorded()), 0)
			same(t, w.session(id).TurnAttempts, 0)

			w.mu.Lock()
			w.build, w.open = nil, nil
			w.run = func(context.Context, contracts.Turn) (string, error) { return "answer", nil }
			w.mu.Unlock()
			w.settle(w.service())
			same(t, strings.Join(w.recorded(), " | "), "1 true answer")
			same(t, w.read(id), "milestone:W | telegram:1")
			session := w.session(id)
			if session.TurnAttempts != 0 || session.TurnStartedAt != nil {
				t.Fatalf("%+v", session)
			}
		})
	}
}

func TestARestartAfterThePostAndInThePause(t *testing.T) {
	w := newWorld(t)
	w.event("E")
	id := w.mustPost(w.service(), milestone("E", "W"))
	w.onRun(failing("overloaded"))
	w.settle(w.service())
	same(t, w.session(id).TurnAttempts, 1)
	w.settle(w.service())
	same(t, len(w.ran()), 1)
	w.clock.Advance(time.Minute)
	w.settle(w.service())
	same(t, len(w.ran()), 2)
	same(t, w.session(id).Status, "FAILED")
}

func TestAReleaseChangesTheVersionsOfARunningTurn(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, milestone("E", "W"))
	w.onRun(failing("x"))
	w.settle(s)
	w.exec(`UPDATE tank.agent_sessions SET model = 'old', prompt_version = 'old', sandbox_spec = 'old', next_turn_at = NULL`)
	w.onRun(func(_ context.Context, turn contracts.Turn) (string, error) {
		current := w.session(id)
		if current.Model != s.agent.ModelID || current.PromptVersion != "prompt-2" || *current.SandboxSpec != "spec-2" ||
			turn.Session.Model != s.agent.ModelID {
			t.Errorf("%+v", current)
		}
		w.decide(turn)
		return "", nil
	})
	w.settle(s)
	turns := w.ran()
	same(t, len(turns), 2)
	same(t, turns[1].Notice, changedNotice)

	w.exec(`UPDATE tank.agent_sessions SET prompt_version = 'old'`)
	w.onRun(w.deciding(""))
	w.mustPost(s, milestone("E", "W2"))
	w.mustPost(s, milestone("E", "W3"))
	w.settle(s)
	var told []bool
	for _, turn := range w.ran() {
		var content rows.InputContent
		must(t, json.Unmarshal(turn.Input.Content, &content))
		told = append(told, strings.HasPrefix(*content.Text, changedNotice+"\n\n"))
	}
	same(t, told, "[false false true false]")
}

func TestAnOutageSpendsNoAttempt(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, milestone("E", "W"))
	calls := 0
	w.onRun(func(_ context.Context, turn contracts.Turn) (string, error) {
		if calls++; calls <= 6 {
			return "", fault.Wrap("AdminShutdown", nil, "gone")
		}
		w.decide(turn)
		return "", nil
	})
	w.settle(s)
	same(t, calls, 7)
	same(t, w.clock.waits(), "[2s 4s 8s 16s 30s 30s]")
	same(t, w.session(id).TurnAttempts, 0)
	same(t, w.read(id), "milestone:W")
}

func TestASandboxThatIsDownSpendsNoAttempt(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, milestone("E", "W"))
	calls := 0
	w.ready = errors.New("docker is down")
	w.open = func(string, contracts.SessionFiles) error {
		if calls++; calls <= 2 {
			return errors.New("cannot open")
		}
		return nil
	}
	w.settle(s)
	same(t, calls, 3)
	same(t, w.read(id), "milestone:W")
}

func TestAnInputThatCannotBeTakenEndsItsSession(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.item("A")
	id := w.postItem(s, "E", "A", contracts.ItemAdded).SessionID
	w.mustPost(s, milestone("E", "W"))
	w.open = func(sessionID string, _ contracts.SessionFiles) error {
		if sessionID == id {
			return fault.Value("bad folder")
		}
		return nil
	}
	w.settle(s)
	session := w.session(id)
	if session.TurnAttempts != 1 || session.TurnStartedAt != nil || session.NextTurnAt == nil {
		t.Fatalf("%+v", session)
	}
	same(t, w.waiting(id), "item:A | milestone:W")
	w.clock.Advance(time.Minute)
	w.settle(s)
	session = w.session(id)
	same(t, session.Status+" "+rows.SessionStatus(*session.StatusReason), "FAILED ValueError")
	same(t, w.itemState("A"), "FAILED SESSION_FAILED "+id)
	same(t, w.read(id), "item:A")
	same(t, w.list(`SELECT content::text FROM tank.agent_messages WHERE dedup_key = 'item:A'`, nil),
		`{"payload":{"kind":"ITEM_ADDED","item_id":"A","event_id":"E"}}`)
	same(t, len(w.ran()), 1)
	same(t, w.ran()[0].Kind, "MILESTONE")
	same(t, strings.Join(w.notices, ""), id+" ITEM_ADDED ValueError")
}

func TestAnAttemptIsForgottenWhenItsInputMovedAway(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, milestone("E", "W"))
	w.exec(`UPDATE tank.agent_sessions SET turn_attempts = 1`)
	w.exec(`DELETE FROM tank.agent_messages`)
	w.settle(s)
	same(t, w.session(id).TurnAttempts, 0)
	same(t, len(w.ran()), 0)
}

func TestAPanicOfATurnIsAFailure(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, milestone("E", "W"))
	w.onRun(func(context.Context, contracts.Turn) (string, error) { panic("private") })
	w.failTwice(s)
	same(t, *w.session(id).StatusReason, "Panic")
	same(t, strings.Join(w.notices, ""), id+" MILESTONE Panic")
}

func TestAfterTheLockIsLostNothingIsWritten(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, milestone("E", "W"))
	w.settle(s)
	w.mustPost(s, question(id, 1))
	before := ""
	w.onRun(func(ctx context.Context, _ contracts.Turn) (string, error) {
		before = w.list(`SELECT s::text FROM tank.agent_sessions s`, nil)
		close(w.lost)
		<-ctx.Done()
		return "answer", nil
	})
	if err := s.Run(w.ctx()); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	same(t, w.list(`SELECT s::text FROM tank.agent_sessions s`, nil), before)
	same(t, len(w.recorded()), 0)
}

func TestDrainFinishesRunningTurnsAndStartsNone(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	must(t, w.service().Drain(w.ctx()))
	w.event("E")
	id := w.mustPost(s, milestone("E", "1"))
	w.mustPost(s, milestone("E", "2"))
	started, release := make(chan struct{}), make(chan struct{})
	w.onRun(func(_ context.Context, turn contracts.Turn) (string, error) {
		close(started)
		<-release
		w.decide(turn)
		return "", nil
	})
	stop := w.start(s)
	defer stop()
	<-started
	same(t, s.Running(), 1)
	short, cancel := context.WithCancel(w.ctx())
	cancel()
	if err := s.Drain(short); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(release)
	must(t, s.Drain(w.ctx()))
	same(t, w.read(id), "milestone:1")
	same(t, w.waiting(id), "milestone:2")
	same(t, w.list(`SELECT session_id FROM tank.agent_sessions WHERE turn_started_at IS NOT NULL`, pgx.NamedArgs{}), "")
}

func TestAnArticlePostedDuringATurnRunsAfterIt(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.item("A", "B")
	id := w.postItem(s, "E", "A", contracts.ItemAdded).SessionID
	w.onRun(func(_ context.Context, turn contracts.Turn) (string, error) {
		if turn.ItemID == "A" {
			w.postItem(s, "E", "B", contracts.ItemAdded)
		}
		w.decide(turn)
		return "", nil
	})
	w.settle(s)
	same(t, w.read(id), "item:A | item:B")
}

func TestAPostAndAFinishDoNotLoseEachOther(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	id := w.mustPost(s, milestone("E", "0"))
	stop := w.start(s)
	defer stop()
	for i := range 25 {
		w.mustPost(s, milestone("E", "x"+string(rune('a'+i))))
	}
	testkit.Eventually(t, patience, func() bool { return len(w.ran()) == 26 && s.loop.Idle() })
	same(t, w.waiting(id), "")
	w.tx(func(ctx context.Context, tx store.Tx) error {
		found, err := s.Session(ctx, tx, id)
		if err == nil && found.TurnStartedAt != nil {
			t.Error("a turn is still marked as running")
		}
		return err
	})
}

func TestAQuestionFindsAPlaceBesideTheNews(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	s.loop.Slots = 4
	release := make(chan struct{})
	w.onRun(func(_ context.Context, turn contracts.Turn) (string, error) {
		if contracts.News(turn.Kind) {
			<-release
			w.decide(turn)
		}
		return "answer", nil
	})
	var ids []string
	for _, event := range []string{"E", "F", "G", "H"} {
		w.event(event)
		ids = append(ids, w.mustPost(s, milestone(event, "1")))
	}
	stop := w.start(s)
	defer stop()
	testkit.Eventually(t, patience, func() bool { return len(w.ran()) == 3 })
	w.mustPost(s, question(ids[3], 1))
	testkit.Eventually(t, patience, func() bool { return len(w.recorded()) == 1 })
	same(t, w.recorded(), "[1 true answer]")
	same(t, w.read(ids[3])+" / "+w.waiting(ids[3]), "telegram:1 / milestone:1")
	same(t, len(w.ran()), 4)
	close(release)
	testkit.Eventually(t, patience, func() bool { return len(w.ran()) == 5 && s.loop.Idle() })
}

func TestAnOfficialArticleIsReadBeforeAMediaArticleAndInterruptsNothing(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.event("E")
	w.item("A", "MEDIA", "OFFICIAL")
	w.exec(`UPDATE tank.items SET priority = 0 WHERE item_id = 'OFFICIAL'`)
	id := w.postItem(s, "E", "A", contracts.ItemAdded).SessionID
	w.onRun(func(ctx context.Context, turn contracts.Turn) (string, error) {
		if turn.ItemID == "A" {
			w.postItem(s, "E", "MEDIA", contracts.ItemAdded)
			w.postItem(s, "E", "OFFICIAL", contracts.ItemAdded)
			time.Sleep(100 * time.Millisecond)
		}
		if ctx.Err() != nil {
			t.Error("an article interrupted another one")
		}
		w.decide(turn)
		return "", nil
	})
	w.settle(s)
	same(t, w.read(id), "item:A | item:OFFICIAL | item:MEDIA")
}
