//go:build integration

package loop_test

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type line struct {
	listener net.Listener
	target   string
	work     sync.WaitGroup

	mu      sync.Mutex
	down    bool
	open    map[net.Conn]bool
	commits int
	lose    func(commit int) bool
}

func newLine(t *testing.T, target string) *line {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	l := &line{listener: listener, target: target, open: map[net.Conn]bool{}}
	l.work.Go(func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			l.work.Go(func() { l.join(conn) })
		}
	})
	t.Cleanup(func() {
		_ = listener.Close()
		l.set(true)
		l.work.Wait()
	})
	return l
}

func (l *line) join(from net.Conn) {
	to, err := net.Dial("tcp", l.target)
	if err != nil {
		_ = from.Close()
		return
	}
	l.mu.Lock()
	if l.down {
		l.mu.Unlock()
		_, _ = from.Close(), to.Close()
		return
	}
	l.open[from], l.open[to] = true, true
	l.mu.Unlock()
	var both sync.WaitGroup
	lost := make(chan struct{})
	pass := func(a, b net.Conn, asks bool) {
		defer func() { _, _ = a.Close(), b.Close() }()
		part := make([]byte, 64<<10)
		for {
			n, err := b.Read(part)
			if err != nil {
				return
			}
			if asks && bytes.HasSuffix(part[:n], []byte("commit\x00")) && l.loses() {
				close(lost)
			}
			select {
			case <-lost:
				if !asks {
					return
				}
			default:
			}
			if _, err := a.Write(part[:n]); err != nil {
				return
			}
		}
	}
	both.Go(func() { pass(from, to, false) })
	pass(to, from, true)
	both.Wait()
}

func (l *line) loses() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.commits++
	return l.lose != nil && l.lose(l.commits)
}

func (w *world) through(t *testing.T) *line {
	t.Helper()
	config := w.store.Pool().Config().ConnConfig
	address, err := url.Parse(w.store.Pool().Config().ConnString())
	must(t, err)
	cable := newLine(t, net.JoinHostPort(config.Host, address.Port()))
	address.Host = cable.listener.Addr().String()
	weak, err := store.Open(testkit.Context(t), store.Config{
		URL: address.String(), Clock: clock.System{}, Log: slog.New(slog.DiscardHandler),
	})
	must(t, err)
	t.Cleanup(weak.Close)
	w.store = weak
	return cable
}

func (l *line) set(down bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.down = down
	if down {
		for conn := range l.open {
			_ = conn.Close()
		}
		clear(l.open)
	}
}

func TestDatabaseOutageInsideATurn(t *testing.T) {
	w := newWorld(t, nil)
	input := w.input("q")
	stable := w.store
	cable := w.through(t)
	w.wire.think = func(_ context.Context, r request) (string, error) {
		cable.set(true)
		if r.output("c1") == "" {
			return complete(calls("c1", "bash", `{"command":"x"}`), calls("c2", "save", `{"name":"a"}`)), nil
		}
		return complete(says("m", "done")), nil
	}
	w.bash = func(context.Context, string) (string, []contracts.ImageRef, error) {
		cable.set(true)
		return "ran", nil, nil
	}
	w.clock.hook = func() {
		w.clock.mu.Lock()
		waits := len(w.clock.waits)
		w.clock.mu.Unlock()
		if waits%3 == 0 {
			cable.set(false)
		}
	}
	got, err := w.run(testkit.Context(t), input)
	must(t, err)
	w.store = stable
	same(t, "answer", got, "done")
	same(t, "effects", w.effects(), "a")
	same(t, "requests", len(w.wire.requests()), 2)
	shape := w.shape()
	for part, times := range map[string]int{"ASSISTANT": 2, "c1=OK": 1, "c2=OK": 1} {
		same(t, part, strings.Count(shape, part), times)
	}
	same(t, "first waits", w.clock.waits[:3], "[2s 4s 8s]")
}

func TestACommitWithoutAnAnswerIsNotRepeated(t *testing.T) {
	w := newWorld(t, script)
	w.crowd(full)
	input := w.input("q")
	stable := w.store
	cable := w.through(t)
	cable.mu.Lock()
	cable.lose = func(int) bool { return true }
	cable.mu.Unlock()
	got, err := w.run(testkit.Context(t), input)
	must(t, err)
	w.store = stable
	same(t, "answer", got, "done")
	same(t, "effects", w.effects(), "a b")
	shape := w.shape()
	for part, times := range map[string]int{"SUMMARY": 1, "ASSISTANT": 7, "c1=OK": 1, "c2=OK": 1, "c3=OK": 1} {
		same(t, part, strings.Count(shape, part), times)
	}
	same(t, "commits", cable.commits, 6)
	same(t, "requests", len(w.wire.requests()), 3)
}

func TestADatabaseThatDoesNotAnswerIsAnOutage(t *testing.T) {
	w := newWorld(t, script)
	w.silent = 2
	got, err := w.run(testkit.Context(t), w.input("q"))
	must(t, err)
	same(t, "answer", got, "done")
	same(t, "effects", w.effects(), "a b")
	same(t, "waits", w.clock.waits, "[2s 4s]")
}
