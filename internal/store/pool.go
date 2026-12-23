package store

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/freQuensy23-coder/Tank/internal/clock"
)

const (
	defaultMinConn  = 1
	defaultMaxConn  = 16
	maxIdleTime     = 120 * time.Second
	maxLifetime     = 600 * time.Second
	criticalTimeout = 5 * time.Second
)

type Config struct {
	URL     string
	MinConn int32
	MaxConn int32
	Clock   clock.Clock
	Log     *slog.Logger
}

type Store struct {
	pool   *pgxpool.Pool
	clock  clock.Clock
	log    *slog.Logger
	closed atomic.Bool
}

func Open(ctx context.Context, cfg Config) (*Store, error) {
	parsed, err := pgxpool.ParseConfig(cfg.URL)
	if err != nil {
		return nil, translate(ctx, err)
	}
	parsed.MinConns, parsed.MaxConns = defaultMinConn, defaultMaxConn
	if cfg.MinConn > 0 {
		parsed.MinConns = cfg.MinConn
	}
	if cfg.MaxConn > 0 {
		parsed.MaxConns = cfg.MaxConn
	}
	parsed.MaxConnIdleTime = maxIdleTime
	parsed.MaxConnLifetime = maxLifetime
	parsed.ConnConfig.BuildContextWatcherHandler = func(conn *pgconn.PgConn) ctxwatch.Handler {
		return &pgconn.CancelRequestContextWatcherHandler{Conn: conn, DeadlineDelay: criticalTimeout}
	}
	pool, err := pgxpool.NewWithConfig(ctx, parsed)
	if err != nil {
		return nil, translate(ctx, err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, translate(ctx, err)
	}
	s := &Store{pool: pool, clock: cfg.Clock, log: cfg.Log}
	if s.clock == nil {
		s.clock = clock.System{}
	}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	return s, nil
}

func (s *Store) Close() {
	if s.pool != nil && !s.closed.Swap(true) {
		s.pool.Close()
	}
}

func (s *Store) Pool() *pgxpool.Pool { return s.pool }

func (s *Store) ready(ctx context.Context) error {
	if inside(ctx, s) {
		return ErrStoreInTx
	}
	return s.opened()
}

func (s *Store) opened() error {
	if s.pool == nil || s.closed.Load() {
		return ErrNotOpen
	}
	return nil
}

func (s *Store) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	found, err := s.pool.Query(ctx, sql, args...)
	return wrapRows(ctx, found, err)
}

func (s *Store) Exec(ctx context.Context, sql string, args ...any) (int64, error) {
	if err := s.ready(ctx); err != nil {
		return 0, err
	}
	tag, err := s.pool.Exec(ctx, sql, args...)
	return tag.RowsAffected(), translate(ctx, err)
}

const tankColumnsSQL = `SELECT n.nspname || '.' || c.relname, array_agg(a.attname::text ORDER BY a.attnum)
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN pg_catalog.pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
WHERE c.relkind IN ('r', 'p') AND n.nspname = ANY($1)
GROUP BY 1`

func (s *Store) TableColumns(ctx context.Context) (map[string][]string, error) {
	schemas := []string{"reg", "ingest", "evt", "mkt", "ana", "out", "ops", "scout", "qa"}
	found, err := s.Query(ctx, tankColumnsSQL, schemas)
	if err != nil {
		return nil, err
	}
	result := map[string][]string{}
	var table string
	var columns []string
	_, err = pgx.ForEachRow(found, []any{&table, &columns}, func() error {
		result[table] = append([]string(nil), columns...)
		return nil
	})
	if err != nil {
		return nil, translate(ctx, err)
	}
	return result, nil
}

type rows struct {
	pgx.Rows
	ctx context.Context
}

func (r rows) Err() error { return translate(r.ctx, r.Rows.Err()) }

func wrapRows(ctx context.Context, found pgx.Rows, err error) (pgx.Rows, error) {
	if err != nil {
		if found != nil {
			found.Close()
		}
		return nil, translate(ctx, err)
	}
	return rows{Rows: found, ctx: ctx}, nil
}
