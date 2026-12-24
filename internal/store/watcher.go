package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"
)

const watcherKey = "tank.watcher"

type watcher struct {
	ctxwatch.Handler
	request ctxwatch.Handler
}

func newWatcher(conn *pgconn.PgConn) ctxwatch.Handler {
	w := &watcher{
		Handler: &pgconn.DeadlineContextWatcherHandler{Conn: conn.Conn()},
		request: &pgconn.CancelRequestContextWatcherHandler{Conn: conn, DeadlineDelay: criticalTimeout},
	}
	conn.CustomData()[watcherKey] = w
	return w
}

func connected(_ context.Context, conn *pgconn.PgConn) error {
	if w, ok := conn.CustomData()[watcherKey].(*watcher); ok {
		w.Handler = w.request
	}
	delete(conn.CustomData(), watcherKey)
	return nil
}
