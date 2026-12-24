package testkit

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/freQuensy23-coder/Tank/internal/clock"
)

const (
	tooManyConnections = "53300"
	longestRoomWait    = 2 * time.Minute
	roomInterval       = 50 * time.Millisecond
	roomQuery          = "SELECT count(*) * 2 < current_setting('max_connections')::int FROM pg_stat_activity WHERE backend_type = 'client backend'"
)

func connect(ctx context.Context, target string) (conn *pgx.Conn, err error) {
	err = whenThereIsRoom(ctx, func(ctx context.Context) (err error) {
		conn, err = pgx.Connect(ctx, target)
		return err
	})
	return conn, err
}

func whenThereIsRoom(ctx context.Context, open func(ctx context.Context) error) error {
	real := clock.System{}
	for start := real.Mono(); ; {
		err := open(ctx)
		var refused *pgconn.PgError
		if !errors.As(err, &refused) || refused.Code != tooManyConnections || real.Mono()-start >= longestRoomWait {
			return err
		}
		if real.Sleep(ctx, roomInterval) != nil {
			return err
		}
	}
}

func waitForRoom(ctx context.Context, admin *pgx.Conn) error {
	real := clock.System{}
	for start := real.Mono(); real.Mono()-start < longestRoomWait; {
		var room bool
		if err := admin.QueryRow(ctx, roomQuery).Scan(&room); err != nil || room {
			return err
		}
		if err := real.Sleep(ctx, roomInterval); err != nil {
			return err
		}
	}
	return nil
}
