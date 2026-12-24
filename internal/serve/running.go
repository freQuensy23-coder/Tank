package serve

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/store"
)

const runningSQL = `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype = 'advisory' AND granted AND objsubid = 1
AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
AND (classid::bigint << 32) | objid::bigint = @id::bigint)`

func Running(ctx context.Context, q store.Querier) (bool, error) {
	running, _, err := store.One[bool](ctx, q, runningSQL, pgx.NamedArgs{"id": store.LockID(Lock)})
	return running, err
}
