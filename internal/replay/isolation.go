package replay

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	EmptyStep = "Empty the replay database"

	sharedDatabase = "Replay requires an explicit isolated --database-url distinct from production"
	marketPrefix   = "mkt_replay_"
	databaseDigits = 32

	tablesSQL = `SELECT c.relname FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = 'tank' AND c.relkind IN ('r', 'p') AND c.relname <> 'schema_migrations'
ORDER BY c.relname COLLATE "C"`
)

func CheckDatabaseURL(isolated, production string) error {
	if isolated == "" || isolated == production {
		return refuse(sharedDatabase)
	}
	target, err := pgx.ParseConfig(isolated)
	if err != nil {
		return refuse("The replay --database-url is not a valid PostgreSQL URL")
	}
	running, err := pgx.ParseConfig(production)
	if err != nil {
		return refuse("The production database URL is not a valid PostgreSQL URL")
	}
	if target.Host == running.Host && target.Port == running.Port && databaseName(target) == databaseName(running) {
		return refuse(sharedDatabase)
	}
	return nil
}

func databaseName(c *pgx.ConnConfig) string {
	if c.Database == "" {
		return c.User
	}
	return c.Database
}

func RequireEmpty(ctx context.Context, s *store.Store) error {
	if err := s.CheckVersion(ctx); err != nil {
		return refuse("replay requires a prepared repository: %s; run the workflow step %q first", err.Error(), EmptyStep)
	}
	tables, err := store.Collect[string](ctx, s, tablesSQL, nil)
	if err != nil {
		return err
	}
	for _, table := range tables {
		used, _, err := store.One[bool](ctx, s, "SELECT EXISTS (SELECT FROM tank."+pgx.Identifier{table}.Sanitize()+")", nil)
		if err != nil {
			return err
		}
		if used {
			return refuse("replay requires an empty isolated repository: %s; run the workflow step %q first", table, EmptyStep)
		}
	}
	return nil
}

func newMarketName() string {
	return marketPrefix + record.SHA256Bytes([]byte(clock.SystemIDs{}.NewID("RPL")))[:databaseDigits]
}

func dropMarket(ctx context.Context, ch *clickhouse.Client, database string) error {
	if !strings.HasPrefix(database, marketPrefix) {
		return refuse("The production database is not dropped")
	}
	return marketdb.DropReplay(ctx, ch, database)
}
