//go:build integration

package session

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type relay struct {
	t       *testing.T
	target  string
	address string

	mu     sync.Mutex
	accept net.Listener
	open   []net.Conn
	work   sync.WaitGroup
}

func (r *relay) up() {
	r.t.Helper()
	address := r.address
	if address == "" {
		address = "127.0.0.1:0"
	}
	listener, err := net.Listen("tcp", address)
	must(r.t, err)
	r.mu.Lock()
	r.accept, r.address = listener, listener.Addr().String()
	r.mu.Unlock()
	r.work.Go(func() {
		for {
			near, err := listener.Accept()
			if err != nil {
				return
			}
			far, err := net.Dial("tcp", r.target)
			if err != nil {
				_ = near.Close()
				continue
			}
			r.mu.Lock()
			if r.accept != listener {
				_, _ = near.Close(), far.Close()
				r.mu.Unlock()
				return
			}
			r.open = append(r.open, near, far)
			r.mu.Unlock()
			for _, pair := range [][2]net.Conn{{near, far}, {far, near}} {
				r.work.Go(func() {
					_, _ = io.Copy(pair[0], pair[1])
					_ = pair[0].Close()
				})
			}
		}
	})
}

func (r *relay) down() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.accept != nil {
		_ = r.accept.Close()
	}
	for _, conn := range r.open {
		_ = conn.Close()
	}
	r.accept, r.open = nil, nil
}

func throughRelay(t *testing.T, w *world) (*Service, *relay) {
	t.Helper()
	target, err := url.Parse(w.env.Store.Pool().Config().ConnString())
	must(t, err)
	r := &relay{t: t, target: target.Host}
	r.up()
	t.Cleanup(func() {
		r.down()
		r.work.Wait()
	})
	target.Host = r.address
	s := w.service()
	s.Store, err = store.Open(w.ctx(), store.Config{URL: target.String(), Clock: w.clock})
	must(t, err)
	t.Cleanup(s.Store.Close)
	return s, r
}

func TestPostgresGoesAwayAroundTheEndOfATurn(t *testing.T) {
	for name, during := range map[string]func(w *world, cut func()){
		"while the sandbox opens": func(w *world, cut func()) {
			w.open = func(string, contracts.SessionFiles) error { cut(); return nil }
		},
		"after the last answer": func(w *world, cut func()) {
			w.run = func(context.Context, contracts.Turn) (string, error) { cut(); return "answer", nil }
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			s, r := throughRelay(t, w)
			w.event("E")
			id := w.mustPost(s, fired("E", "W"))
			w.onRun(func(context.Context, contracts.Turn) (string, error) { return "answer", nil })
			w.settle(s)
			w.mustPost(s, question(id, 1))
			var once sync.Once
			w.mu.Lock()
			during(w, func() { once.Do(r.down) })
			w.mu.Unlock()
			stop := w.start(s)
			defer stop()
			testkit.Eventually(t, patience, func() bool { return len(w.clock.waits()) >= 4 })
			same(t, w.session(id).TurnAttempts, 0)
			r.up()
			testkit.Eventually(t, patience, func() bool { return len(w.recorded()) > 0 && s.loop.Idle() })
			same(t, w.recorded(), "[1 true answer]")
			same(t, w.clock.waits()[:4], []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second})
			session := w.session(id)
			if session.TurnAttempts != 0 || session.TurnStartedAt != nil || session.Status != "OPEN" {
				t.Fatalf("%+v", session)
			}
			same(t, w.read(id), "watch:W | telegram:1")
		})
	}
}

func TestAFullDiskCostsNoAttempt(t *testing.T) {
	for _, reason := range []error{syscall.ENOSPC, syscall.EDQUOT, syscall.EROFS, syscall.EMFILE, syscall.ENFILE, syscall.ENOMEM} {
		t.Run(reason.Error(), func(t *testing.T) {
			w := newWorld(t)
			s := w.service()
			w.event("E")
			id := w.mustPost(s, fired("E", "W"))
			var full atomic.Bool
			full.Store(true)
			w.mu.Lock()
			w.open = func(string, contracts.SessionFiles) error {
				if full.Load() {
					return &fs.PathError{Op: "mkdir", Path: "agent-sessions", Err: reason}
				}
				return nil
			}
			w.mu.Unlock()
			w.onRun(func(context.Context, contracts.Turn) (string, error) { return "answer", nil })
			stop := w.start(s)
			defer stop()
			testkit.Eventually(t, patience, func() bool { return len(w.clock.waits()) >= 4 })
			same(t, w.session(id).TurnAttempts, 0)
			full.Store(false)
			testkit.Eventually(t, patience, func() bool { return w.read(id) == "watch:W" && s.loop.Idle() })
			session := w.session(id)
			if session.TurnAttempts != 0 || session.TurnStartedAt != nil || session.Status != "OPEN" {
				t.Fatalf("%+v", session)
			}
		})
	}
}

func noModel(lost time.Duration) error {
	return &contracts.TurnFailure{Type: "codex_upstream_unavailable", Reason: "x", Unavailable: true, Lost: lost}
}

func TestATurnWaitsForTheModel(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.item("A")
	id := w.postItem(s, contracts.Address{NewSubject: true}, "A", contracts.NewItem).SessionID
	var back atomic.Bool
	w.onRun(func(context.Context, contracts.Turn) (string, error) {
		if !back.Load() {
			return "", noModel(time.Second)
		}
		w.finishItem("A")
		return "answer", nil
	})
	stop := w.start(s)
	defer stop()
	testkit.Eventually(t, patience, func() bool { return len(w.clock.waits()) >= 8 })
	session := w.session(id)
	if session.Status != "OPEN" || session.TurnAttempts != 0 || session.TurnStartedAt == nil || session.NextTurnAt != nil {
		t.Fatalf("%+v", session)
	}
	same(t, w.itemState("A"), "WITH_AGENT - "+id)
	same(t, w.clock.waits()[:8], []time.Duration{
		2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second, 64 * time.Second,
		2 * time.Minute, 2 * time.Minute,
	})
	back.Store(true)
	testkit.Eventually(t, patience, func() bool { return w.session(id).TurnStartedAt == nil && s.loop.Idle() })
	same(t, w.itemState("A"), "DONE - "+id)
	same(t, w.session(id).Status, "OPEN")
	same(t, w.sessions(), id)
}

func TestTheWaitForTheModelHasAnEnd(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.item("A")
	id := w.postItem(s, contracts.Address{NewSubject: true}, "A", contracts.NewItem).SessionID
	w.onRun(func(context.Context, contracts.Turn) (string, error) { return "", noModel(2 * time.Hour) })
	w.settle(s)
	same(t, len(w.ran()), 4)
	same(t, w.session(id).TurnAttempts, 1)
	w.clock.Advance(pauseAfterFailure)
	w.settle(s)
	same(t, len(w.ran()), 8)
	same(t, *w.session(id).StatusReason, "codex_upstream_unavailable")
	same(t, w.itemState("A"), "FAILED SESSION_FAILED "+id)
}

func TestAReplayDoesNotWaitForTheModel(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	s.replay = true
	w.event("E")
	id := w.mustPost(s, fired("E", "W"))
	w.onRun(func(context.Context, contracts.Turn) (string, error) { return "", noModel(time.Second) })
	w.settle(s)
	same(t, len(w.ran()), 1)
	same(t, w.session(id).TurnAttempts, 1)
}

func TestTheWaitForTheModelIsNotTimeOfABackgroundTurn(t *testing.T) {
	const lost = 3 * time.Hour
	for _, in := range []contracts.Input{research("E"), wake("E", 0)} {
		t.Run(string(in.Kind), func(t *testing.T) {
			w := newWorld(t)
			s := w.service()
			w.event("E")
			id := w.mustPost(s, in)
			var runs atomic.Int32
			w.onRun(func(ctx context.Context, turn contracts.Turn) (string, error) {
				if !contracts.Background(turn.Kind) {
					return "", nil
				}
				if runs.Add(1) == 1 {
					w.clock.Advance(lost)
					<-ctx.Done()
					return "", noModel(lost)
				}
				<-ctx.Done()
				return "", ctx.Err()
			})
			began := w.clock.Now()
			stop := w.start(s)
			testkit.Eventually(t, patience, func() bool { return runs.Load() == 2 })
			stop()
			s = w.service()
			stop = w.start(s)
			defer stop()
			testkit.Eventually(t, patience, func() bool { return runs.Load() == 3 })
			shifted := began.Add(lost + firstOutageWait)
			if started := w.session(id).TurnStartedAt; started == nil || !started.Equal(shifted) {
				t.Fatalf("started %v, want %s", started, shifted)
			}
			facts, err := agentdb.Stall(w.ctx(), w.env.Store, w.clock.Now())
			must(t, err)
			if facts.RunningSince == nil || !facts.RunningSince.Equal(began) {
				t.Fatalf("the stall alarm sees the turn since %v, want %s", facts.RunningSince, began)
			}
			turns := w.ran()
			same(t, turns[0].Notice, "")
			if last := turns[len(turns)-1].Notice; last != fmt.Sprintf(movedNotice, timeprec.ISO(shifted), timeprec.ISO(shifted.Add(s.limits[in.Kind]))) {
				t.Fatalf("the turn was told %q", last)
			}
			w.clock.Advance(5 * time.Minute)
			time.Sleep(100 * time.Millisecond)
			same(t, w.read(id), in.Key)
			w.mustPost(s, fired("E", "1"))
			testkit.Eventually(t, patience, func() bool { return strings.Contains(w.read(id), "watch:1") })
			if in.Kind == contracts.Research {
				w.heldTurn(s, id, "research:E:1")
				same(t, w.list(researchTurns, nil), "research:E - 0 | research:E:1 30 1")
				same(t, w.list(`SELECT round((content->'payload'->>'spent_minutes')::numeric)::text
FROM tank.agent_messages WHERE dedup_key LIKE 'research:E:%'`, nil), "5")
			}
		})
	}
}
