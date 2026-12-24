//go:build integration

package session

import (
	"context"
	"io"
	"io/fs"
	"net"
	"net/url"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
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
