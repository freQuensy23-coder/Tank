package store

import (
	"context"
	"net"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

var keepAlive = net.KeepAliveConfig{Enable: true, Idle: 5 * time.Second, Interval: 5 * time.Second, Count: 3}

type SessionLock struct {
	lost    chan struct{}
	conn    *pgx.Conn
	id      int64
	stop    context.CancelFunc
	stopped chan struct{}
	release sync.Once
	err     error
}

func (s *Store) AcquireSessionLock(ctx context.Context, key string) (*SessionLock, bool, error) {
	if err := s.ready(ctx); err != nil {
		return nil, false, err
	}
	config := s.pool.Config().ConnConfig
	config.DialFunc = (&net.Dialer{Timeout: config.ConnectTimeout, KeepAliveConfig: keepAlive}).DialContext
	config.AfterConnect = nil
	config.BuildContextWatcherHandler = func(conn *pgconn.PgConn) ctxwatch.Handler {
		return &pgconn.DeadlineContextWatcherHandler{Conn: conn.Conn()}
	}
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return nil, false, translate(ctx, err)
	}
	var ok bool
	id := LockID(key)
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", id).Scan(&ok); err != nil || !ok {
		safe, cancel := critical(ctx)
		defer cancel()
		_ = conn.Close(safe)
		return nil, false, translate(ctx, err)
	}
	watch, stop := context.WithCancel(context.WithoutCancel(ctx))
	lock := &SessionLock{lost: make(chan struct{}), conn: conn, id: id, stop: stop, stopped: make(chan struct{})}
	go lock.watch(watch)
	return lock, true, nil
}

func (l *SessionLock) watch(ctx context.Context) {
	defer close(l.stopped)
	defer func() {
		if recover() != nil {
			close(l.lost)
		}
	}()
	for {
		_, err := l.conn.WaitForNotification(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			close(l.lost)
			return
		}
	}
}

func (l *SessionLock) Lost() <-chan struct{} { return l.lost }

func (l *SessionLock) Release(ctx context.Context) error {
	l.release.Do(func() {
		l.stop()
		<-l.stopped
		safe, cancel := critical(ctx)
		defer cancel()
		defer func() { _ = l.conn.Close(safe) }()
		if l.conn.IsClosed() {
			return
		}
		var held bool
		err := l.conn.QueryRow(safe, "SELECT pg_advisory_unlock($1)", l.id).Scan(&held)
		if err == nil && !held {
			err = fault.Runtime("Session lock was no longer held")
		}
		l.err = translate(safe, err)
	})
	return l.err
}
