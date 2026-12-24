package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	core "github.com/freQuensy23-coder/Tank/internal/store"
)

type lockConn interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Ping(ctx context.Context) error
	Close(ctx context.Context) error
	PID() uint32
}

type pgLockConn struct{ *pgx.Conn }

func (c pgLockConn) PID() uint32 { return c.PgConn().PID() }

type connector func(ctx context.Context) (lockConn, error)

type Lock struct {
	key     string
	id      int64
	connect connector
	clock   clock.Clock
	log     *slog.Logger
	timing  lockTiming

	mu       sync.Mutex
	conn     lockConn
	held     atomic.Bool
	lost     chan struct{}
	lostOnce sync.Once
	stop     context.CancelFunc
	done     chan struct{}
}

type lockTiming struct {
	poll, ping, retry, retryMax, connectMax time.Duration
}

var defaultLockTiming = lockTiming{
	poll: 2 * time.Second, ping: 5 * time.Second, retry: time.Second, retryMax: 30 * time.Second, connectMax: 10 * time.Second,
}

const (
	lockCloseTime  = 5 * time.Second
	listenRetry    = time.Second
	listenRetryMax = 30 * time.Second
)

func (s *Store) Lock(ctx context.Context, key string) (*Lock, error) {
	return s.lock(ctx, key, defaultLockTiming)
}

func (s *Store) lock(ctx context.Context, key string, timing lockTiming) (*Lock, error) {
	l := &Lock{key: key, clock: s.clock, log: s.log, timing: timing}
	l.connect = func(ctx context.Context) (lockConn, error) {
		conn, err := pgx.Connect(ctx, s.url)
		if err != nil {
			return nil, err
		}
		return pgLockConn{conn}, nil
	}
	if err := l.acquire(ctx); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *Lock) acquire(ctx context.Context) error {
	conn, err := l.connect(ctx)
	if err != nil {
		return err
	}
	l.id = core.LockID(l.key)
	var logged time.Duration
	for first := true; ; first = false {
		held, err := tryLock(ctx, conn, l.id)
		if err == nil && held {
			break
		}
		if err == nil {
			if waited := l.clock.Mono(); first || waited-logged >= time.Minute {
				l.log.Warn("waiting for the writer lock: another process holds it", "key", l.key)
				logged = waited
			}
			err = l.clock.Sleep(ctx, l.timing.poll)
		}
		if err != nil {
			closeQuietly(ctx, conn)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
	}
	l.conn, l.lost, l.done = conn, make(chan struct{}), make(chan struct{})
	watch, stop := context.WithCancel(context.WithoutCancel(ctx))
	l.stop = stop
	l.held.Store(true)
	go l.watch(watch)
	return nil
}

func closeQuietly(ctx context.Context, conn interface{ Close(context.Context) error }) {
	safe, cancel := context.WithTimeout(context.WithoutCancel(ctx), lockCloseTime)
	defer cancel()
	_ = conn.Close(safe)
}

func tryLock(ctx context.Context, conn lockConn, id int64) (bool, error) {
	var held bool
	err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", id).Scan(&held)
	return held, err
}

func holder(ctx context.Context, conn lockConn, id int64) (uint32, error) {
	var pid int64
	err := conn.QueryRow(ctx, `SELECT pid FROM pg_locks WHERE locktype = 'advisory' AND granted
		AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
		AND classid::bigint = $1 AND objid::bigint = $2 AND objsubid = 1 LIMIT 1`,
		int64(uint32(uint64(id)>>32)), int64(uint32(uint64(id)))).Scan(&pid)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return uint32(pid), err
}

func (l *Lock) watch(ctx context.Context) {
	defer close(l.done)
	raised := fault.Guard(func() error {
		l.keep(ctx)
		return nil
	})
	if raised != nil {
		l.log.Error("writer lock watch failed: stopping", "key", l.key, "class", fault.KindOf(raised), "at", fault.Site(raised))
	}
	err := fault.Guard(func() error { return l.free(ctx) })
	if err != nil {
		l.log.Warn("writer lock not released", "key", l.key, "class", fault.KindOf(err), "at", fault.Site(err))
	}
	if raised != nil {
		l.markLost()
	}
}

func (l *Lock) free(ctx context.Context) error {
	if !l.held.Swap(false) {
		return nil
	}
	l.mu.Lock()
	conn := l.conn
	l.mu.Unlock()
	defer closeQuietly(ctx, conn)
	safe, cancel := context.WithTimeout(context.WithoutCancel(ctx), lockCloseTime)
	defer cancel()
	_, err := conn.Exec(safe, "SELECT pg_advisory_unlock($1)", l.id)
	return err
}

func (l *Lock) keep(ctx context.Context) {
	for l.clock.Sleep(ctx, l.timing.ping) == nil {
		l.mu.Lock()
		conn := l.conn
		l.mu.Unlock()
		probe, cancel := context.WithTimeout(context.WithoutCancel(ctx), l.timing.ping)
		err := conn.Ping(probe)
		cancel()
		if err == nil || ctx.Err() != nil {
			continue
		}
		l.held.Store(false)
		stale := conn.PID()
		closeQuietly(ctx, conn)
		l.log.Error("writer lock connection lost: writes pause while it is re-acquired", "key", l.key, "kind", fault.KindOf(err))
		if !l.reacquire(ctx, stale) {
			return
		}
	}
}

func (l *Lock) reacquire(ctx context.Context, stale uint32) bool {
	backoff := l.timing.retry
	for ctx.Err() == nil {
		attempt, cancel := context.WithTimeout(ctx, l.timing.connectMax)
		other, err := l.attempt(attempt, stale)
		cancel()
		if err == nil && other == 0 {
			l.log.Info("writer lock re-acquired", "key", l.key)
			return true
		}
		if err == nil {
			l.log.Error("writer lock held by another writer: stopping", "key", l.key, "pid", other)
			l.markLost()
			return false
		}
		l.log.Warn("writer lock not re-acquired yet", "key", l.key, "kind", fault.KindOf(err), "retry_in", backoff.String())
		if l.clock.Sleep(ctx, backoff) != nil {
			return false
		}
		backoff = min(2*backoff, l.timing.retryMax)
	}
	return false
}

func (l *Lock) attempt(ctx context.Context, stale uint32) (uint32, error) {
	conn, err := l.connect(ctx)
	if err != nil {
		return 0, err
	}
	for tries := 0; tries < 2; tries++ {
		held, err := tryLock(ctx, conn, l.id)
		if err != nil {
			closeQuietly(ctx, conn)
			return 0, err
		}
		if held {
			l.mu.Lock()
			l.conn = conn
			l.mu.Unlock()
			l.held.Store(true)
			return 0, nil
		}
		pid, err := holder(ctx, conn, l.id)
		if err != nil {
			closeQuietly(ctx, conn)
			return 0, err
		}
		if pid == 0 {
			continue
		}
		if pid != stale {
			closeQuietly(ctx, conn)
			return pid, nil
		}

		if _, err := conn.Exec(ctx, "SELECT pg_terminate_backend($1)", int64(pid)); err != nil {
			closeQuietly(ctx, conn)
			return 0, fmt.Errorf("terminate the stale lock session %d: %w", pid, err)
		}
	}
	closeQuietly(ctx, conn)
	return 0, errors.New("writer lock still held by the stale session")
}

func (l *Lock) markLost() { l.lostOnce.Do(func() { close(l.lost) }) }

func (l *Lock) Held() bool { return l.held.Load() }

func (l *Lock) Lost() <-chan struct{} { return l.lost }

func (l *Lock) Release() {
	l.stop()
	<-l.done
}

func (s *Store) Listen(ctx context.Context, channel string) (<-chan string, error) {
	conn, err := s.listen(ctx, channel)
	if err != nil {
		return nil, err
	}
	out := make(chan string, 64)
	go func() {
		defer close(out)
		s.follow(ctx, conn, channel, out)
	}()
	return out, nil
}

func (s *Store) follow(ctx context.Context, conn *pgx.Conn, channel string, out chan<- string) {
	for conn != nil {
		err := fault.Guard(func() error { return relay(ctx, conn, out) })
		if ctx.Err() != nil {
			return
		}
		s.log.Warn("notification connection lost; reconnecting", "channel", channel, "class", fault.KindOf(err), "at", fault.Site(err))
		if conn = s.listenAgain(ctx, channel); conn != nil {
			deliver(out, "")
		}
	}
}

func relay(ctx context.Context, conn *pgx.Conn, out chan<- string) error {
	defer closeQuietly(ctx, conn)
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		deliver(out, n.Payload)
	}
}

func (s *Store) listenAgain(ctx context.Context, channel string) *pgx.Conn {
	for backoff := listenRetry; s.clock.Sleep(ctx, backoff) == nil; backoff = min(2*backoff, listenRetryMax) {
		var conn *pgx.Conn
		err := fault.Guard(func() (err error) {
			conn, err = s.listen(ctx, channel)
			return err
		})
		if err == nil {
			return conn
		}
	}
	return nil
}

func deliver(out chan<- string, payload string) {
	select {
	case out <- payload:
	default:
	}
}

func (s *Store) listen(ctx context.Context, channel string) (*pgx.Conn, error) {
	conn, err := pgx.Connect(ctx, s.url)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Exec(ctx, "LISTEN "+pgx.Identifier{channel}.Sanitize()); err != nil {
		closeQuietly(ctx, conn)
		return nil, fmt.Errorf("LISTEN %s: %w", channel, err)
	}
	return conn, nil
}
