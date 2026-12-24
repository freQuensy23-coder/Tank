package store

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type fakeServer struct {
	mu        sync.Mutex
	holder    uint32
	next      uint32
	down      int
	halfOpen  bool
	conns     map[uint32]*fakeConn
	connects  int
	terminate []uint32
}

func newFakeServer() *fakeServer { return &fakeServer{next: 100, conns: map[uint32]*fakeConn{}} }

func (f *fakeServer) connect(context.Context) (lockConn, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.connects++
	if f.down > 0 {
		f.down--
		return nil, errors.New("connection refused")
	}
	f.next++
	c := &fakeConn{server: f, pid: f.next}
	f.conns[c.pid] = c
	return c, nil
}

func (f *fakeServer) kill(pid uint32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.conns[pid]; c != nil {
		c.dead = true
	}
	if f.holder == pid {
		f.holder = 0
	}
}

func (f *fakeServer) sever(pid uint32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.conns[pid]; c != nil {
		c.dead = true
	}
}

func (f *fakeServer) holderPID() uint32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.holder
}

type fakeRow struct {
	value any
	err   error
}

func (r fakeRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	switch d := dest[0].(type) {
	case *bool:
		*d = r.value.(bool)
	case *int64:
		*d = r.value.(int64)
	}
	return nil
}

type fakeConn struct {
	server *fakeServer
	pid    uint32
	dead   bool
	broken bool
}

func (c *fakeConn) QueryRow(_ context.Context, sql string, _ ...any) pgx.Row {
	f := c.server
	f.mu.Lock()
	defer f.mu.Unlock()
	if c.dead {
		return fakeRow{err: errors.New("conn closed")}
	}
	switch {
	case strings.Contains(sql, "pg_try_advisory_lock"):
		if f.holder == 0 || f.holder == c.pid {
			f.holder = c.pid
			return fakeRow{value: true}
		}
		return fakeRow{value: false}
	case strings.Contains(sql, "pg_locks"):
		if f.holder == 0 {
			return fakeRow{err: pgx.ErrNoRows}
		}
		return fakeRow{value: int64(f.holder)}
	}
	return fakeRow{err: errors.New("unexpected query " + sql)}
}

func (c *fakeConn) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	f := c.server
	f.mu.Lock()
	if c.dead {
		f.mu.Unlock()
		return pgconn.CommandTag{}, errors.New("conn closed")
	}
	f.mu.Unlock()
	switch {
	case strings.Contains(sql, "pg_terminate_backend"):
		pid := uint32(args[0].(int64))
		f.mu.Lock()
		f.terminate = append(f.terminate, pid)
		f.mu.Unlock()
		f.kill(pid)
	case strings.Contains(sql, "pg_advisory_unlock"):
		f.mu.Lock()
		if f.holder == c.pid {
			f.holder = 0
		}
		f.mu.Unlock()
	}
	return pgconn.CommandTag{}, nil
}

func (c *fakeConn) Ping(context.Context) error {
	c.server.mu.Lock()
	defer c.server.mu.Unlock()
	if c.broken {
		panic("secret of the driver")
	}
	if c.dead {
		return errors.New("conn closed")
	}
	return nil
}

func (c *fakeConn) Close(context.Context) error {
	f := c.server
	f.mu.Lock()
	defer f.mu.Unlock()
	c.dead = true
	if !f.halfOpen && f.holder == c.pid {
		f.holder = 0
	}
	return nil
}

func (c *fakeConn) PID() uint32 { return c.pid }

func acquireFast(ctx context.Context, server *fakeServer) (*Lock, error) {
	l := &Lock{
		key: "tank:capture:writer", connect: server.connect, clock: clock.System{}, log: slog.New(slog.DiscardHandler),
		timing: lockTiming{poll: 5 * time.Millisecond, ping: 10 * time.Millisecond, retry: 5 * time.Millisecond, retryMax: 20 * time.Millisecond, connectMax: time.Second},
	}
	return l, l.acquire(ctx)
}

func lost(l *Lock) bool {
	select {
	case <-l.Lost():
		return true
	default:
		return false
	}
}

func TestLockReacquiresAfterConnectionLoss(t *testing.T) {
	f := newFakeServer()
	l, err := acquireFast(testkit.Context(t), f)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	first := f.holderPID()
	f.mu.Lock()
	f.down = 3
	f.mu.Unlock()
	f.kill(first)
	testkit.Eventually(t, 10*time.Second, func() bool { return l.Held() && f.holderPID() != 0 && f.holderPID() != first })
	if lost(l) {
		t.Fatal("a re-acquired lock must not report Lost")
	}
}

func TestLockTerminatesItsOwnStaleSession(t *testing.T) {
	f := newFakeServer()
	f.halfOpen = true
	l, err := acquireFast(testkit.Context(t), f)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	stale := f.holderPID()
	f.sever(stale)
	testkit.Eventually(t, 10*time.Second, func() bool { return l.Held() && f.holderPID() != stale && f.holderPID() != 0 })
	f.mu.Lock()
	terminated := append([]uint32(nil), f.terminate...)
	f.mu.Unlock()
	if len(terminated) != 1 || terminated[0] != stale || lost(l) {
		t.Fatalf("terminated %v lost %v", terminated, lost(l))
	}
}

func TestLockLostToAnotherWriter(t *testing.T) {
	f := newFakeServer()
	l, err := acquireFast(testkit.Context(t), f)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	first := f.holderPID()
	f.mu.Lock()
	f.down = 1
	f.mu.Unlock()
	f.kill(first)
	other, err := f.connect(context.Background())
	if err != nil {
		other, _ = f.connect(context.Background())
	}
	if held, err := tryLock(context.Background(), other, l.id); err != nil || !held {
		t.Fatalf("other writer: %v %v", held, err)
	}
	testkit.Eventually(t, 10*time.Second, func() bool { return lost(l) })
	if l.Held() || f.holderPID() != other.PID() {
		t.Fatal("the other writer's lock must stay with it")
	}
}

func TestAPanicOfTheLockWatchStopsTheWriter(t *testing.T) {
	f, log := newFakeServer(), &bytes.Buffer{}
	l, err := acquireFast(testkit.Context(t), f)
	if err != nil {
		t.Fatal(err)
	}
	l.Release()
	l.log = slog.New(slog.NewTextHandler(log, nil))
	if err := l.acquire(testkit.Context(t)); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.conns[f.holder].broken = true
	f.mu.Unlock()
	testkit.Eventually(t, 10*time.Second, func() bool { return lost(l) })
	if l.Held() || f.holderPID() != 0 {
		t.Fatal("a writer nobody watches still holds the lock")
	}
	l.Release()
	if text := log.String(); !strings.Contains(text, "class=Panic at=lock_test.go:") || strings.Contains(text, "secret") {
		t.Fatalf("log %q", text)
	}
}

func TestReleaseFreesTheLockAfterTheCallerIsCancelled(t *testing.T) {
	f := newFakeServer()
	ctx, cancel := context.WithCancel(testkit.Context(t))
	l, err := acquireFast(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if !l.Held() {
		t.Fatal("the lock ended with the context of the caller")
	}
	l.Release()
	if f.holderPID() != 0 || l.Held() || lost(l) {
		t.Fatal("the lock is not free")
	}
}

func TestLockReleaseUnlocks(t *testing.T) {
	f := newFakeServer()
	l, err := acquireFast(testkit.Context(t), f)
	if err != nil {
		t.Fatal(err)
	}
	l.Release()
	l.Release()
	if f.holderPID() != 0 || l.Held() {
		t.Fatal("release leaves the lock free")
	}
}
