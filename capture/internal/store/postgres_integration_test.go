//go:build integration

package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

var quick = lockTiming{poll: 50 * time.Millisecond, ping: 200 * time.Millisecond, retry: 50 * time.Millisecond, retryMax: 500 * time.Millisecond, connectMax: 5 * time.Second}

const writerKey = "tank:capture:writer"

func opened(t *testing.T, url string) *Store {
	t.Helper()
	s, err := Open(testkit.Context(t), Config{URL: url})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func (l *Lock) backend() uint32 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.conn.PID()
}

func TestOpenNamesItselfAndChecksTheSchema(t *testing.T) {
	ctx := testkit.Context(t)
	s := opened(t, testkit.PostgresURL(t))
	var name string
	if err := s.Pool().QueryRow(ctx, "SELECT current_setting('application_name')").Scan(&name); err != nil || name != "tank-capture" {
		t.Fatalf("%q %v", name, err)
	}
	if most := s.Pool().Config().MaxConns; most != maxConnections {
		t.Fatalf("%d connections", most)
	}
	if _, err := Open(ctx, Config{URL: testkit.EmptyPostgresURL(t)}); err == nil {
		t.Fatal("a database without the schema was accepted")
	}
}

func TestOnlyOneWriterHoldsTheLock(t *testing.T) {
	ctx, url := testkit.Context(t), testkit.PostgresURL(t)
	a, b := opened(t, url), opened(t, url)
	first, err := a.lock(ctx, writerKey, quick)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Release()
	waiting, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	if _, err := b.lock(waiting, writerKey, quick); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a held lock must exclude: %v", err)
	}
	first.Release()
	second, err := b.Lock(ctx, writerKey)
	if err != nil || !second.Held() {
		t.Fatal(err)
	}
	second.Release()
	if second.Held() || lost(second) {
		t.Fatal("a released lock is neither held nor lost")
	}
}

func TestLockSurvivesATerminatedBackend(t *testing.T) {
	ctx := testkit.Context(t)
	s := opened(t, testkit.PostgresURL(t))
	l, err := s.lock(ctx, writerKey, quick)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	first := l.backend()
	pid, err := holder(ctx, l.conn, l.id)
	if err != nil || pid != first {
		t.Fatalf("the lock is held by %d, want %d: %v", pid, first, err)
	}
	if _, err := s.Pool().Exec(ctx, "SELECT pg_terminate_backend($1)", int64(first)); err != nil {
		t.Fatal(err)
	}
	testkit.Eventually(t, 20*time.Second, func() bool { return l.Held() && l.backend() != first })
	if lost(l) {
		t.Fatal("a re-acquired lock must not report Lost")
	}
}

func TestLockTakenByAnotherWriterAfterALossIsLost(t *testing.T) {
	ctx, url := testkit.Context(t), testkit.PostgresURL(t)
	a, b := opened(t, url), opened(t, url)
	l, err := a.lock(ctx, writerKey, quick)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	other, err := l.connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer closeQuietly(ctx, other)
	if _, err := b.Pool().Exec(ctx, "SELECT pg_terminate_backend($1)", int64(l.backend())); err != nil {
		t.Fatal(err)
	}
	for {
		held, err := tryLock(ctx, other, l.id)
		if err != nil {
			t.Fatal(err)
		}
		if held {
			break
		}
	}
	testkit.Eventually(t, 20*time.Second, func() bool { return lost(l) })
	if l.Held() {
		t.Fatal("two writers")
	}
}

func TestListenDeliversAndReconnects(t *testing.T) {
	ctx, cancel := context.WithCancel(testkit.Context(t))
	defer cancel()
	s := opened(t, testkit.PostgresURL(t))
	events, err := s.Listen(ctx, "tank_capture")
	if err != nil {
		t.Fatal(err)
	}
	expect := func(want string) {
		t.Helper()
		select {
		case payload := <-events:
			if payload != want {
				t.Fatalf("got %q, want %q", payload, want)
			}
		case <-ctx.Done():
			t.Fatalf("no %q notification", want)
		}
	}
	notify := func(payload string) {
		t.Helper()
		if _, err := s.Pool().Exec(ctx, "SELECT pg_notify('tank_capture', $1)", payload); err != nil {
			t.Fatal(err)
		}
	}
	notify("hot_tokens")
	expect("hot_tokens")
	if _, err := s.Pool().Exec(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity
		WHERE query LIKE 'LISTEN%' AND datname = current_database() AND pid <> pg_backend_pid()`); err != nil {
		t.Fatal(err)
	}
	expect("")
	notify("again")
	expect("again")
	cancel()
	for range events {
	}
}
