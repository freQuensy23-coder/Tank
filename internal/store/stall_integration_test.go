//go:build integration

package store_test

import (
	"context"
	"net"
	"net/url"
	"sync"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type stall struct {
	mu     sync.Mutex
	frozen bool
	open   []net.Conn
	work   sync.WaitGroup
}

func (s *stall) freeze() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frozen = true
}

func (s *stall) pass(to, from net.Conn) {
	part := make([]byte, 64<<10)
	for {
		n, err := from.Read(part)
		if err != nil {
			_ = to.Close()
			return
		}
		s.mu.Lock()
		frozen := s.frozen
		s.mu.Unlock()
		if frozen {
			continue
		}
		if _, err := to.Write(part[:n]); err != nil {
			_ = from.Close()
			return
		}
	}
}

func stalling(t *testing.T) (*store.Store, *stall) {
	t.Helper()
	address, err := url.Parse(testkit.PostgresURL(t))
	must(t, err)
	target := address.Host
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	address.Host = listener.Addr().String()
	line := &stall{}
	line.work.Go(func() {
		for {
			near, err := listener.Accept()
			if err != nil {
				return
			}
			far, err := net.Dial("tcp", target)
			if err != nil {
				_ = near.Close()
				continue
			}
			line.mu.Lock()
			line.open = append(line.open, near, far)
			line.mu.Unlock()
			line.work.Go(func() { line.pass(far, near) })
			line.work.Go(func() { line.pass(near, far) })
		}
	})
	s, err := store.Open(testkit.Context(t), store.Config{URL: address.String(), MaxConn: 1})
	t.Cleanup(func() {
		_ = listener.Close()
		line.mu.Lock()
		for _, conn := range line.open {
			_ = conn.Close()
		}
		line.mu.Unlock()
		if s != nil {
			s.Close()
		}
		line.work.Wait()
	})
	must(t, err)
	return s, line
}

func TestATransactionThatTheServerDoesNotAnswerIsAnOutage(t *testing.T) {
	for name, at := range map[string]struct {
		before, during bool
		ran            int
	}{
		"begin":  {before: true},
		"commit": {during: true, ran: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, line := stalling(t)
			exec(t, s, "SELECT 1")
			if at.before {
				line.freeze()
			}
			ctx, ran := testkit.Context(t), 0
			err := s.InTx(ctx, func(context.Context, store.Tx) error {
				ran++
				if at.during {
					line.freeze()
				}
				return nil
			})
			must(t, ctx.Err())
			refused(t, err, "OperationalError", "")
			if !store.Outage(err) || ran != at.ran {
				t.Fatalf("got %v after %d runs", err, ran)
			}
		})
	}
}
