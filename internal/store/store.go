package store

import (
	"context"
	"iter"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type Config struct {
	URL     string
	MinConn int32
	MaxConn int32
	Clock   clock.Clock
	Log     *slog.Logger
}

type Store struct{ pool *pgxpool.Pool }

func Open(ctx context.Context, cfg Config) (*Store, error)
func (s *Store) Close()
func (s *Store) Pool() *pgxpool.Pool
func (s *Store) Migrate(ctx context.Context) error
func (s *Store) ApplyGrants(ctx context.Context) error
func (s *Store) TableColumns(ctx context.Context) (map[string][]string, error)

type Filter map[string]any

type Cursor struct {
	Time *time.Time
	Key  string
}

type RangeQuery struct {
	TimeField string
	Start     *time.Time
	End       *time.Time
	Filter    Filter
	Fields    []string
	After     *Cursor
	Desc      bool
	Limit     int
}

type LateQuery struct {
	ArrivalField string
	TimeField    string
	Since        time.Time
	End          time.Time
	TimeEnd      time.Time
	Filter       Filter
	Batch        int
}

type Row struct {
	Key      string
	Document record.Record
	Time     *time.Time
}

type PutOption func(*putOptions)

type putOptions struct{ immutable bool }

func Immutable() PutOption

type DB interface {
	Get(ctx context.Context, c model.Collection, key string) (record.Record, error)
	Find(ctx context.Context, c model.Collection, key string) (doc record.Record, found bool, err error)
	Put(ctx context.Context, c model.Collection, key string, r record.Record, opts ...PutOption) (record.Record, error)
	Delete(ctx context.Context, c model.Collection, key string) error
	List(ctx context.Context, c model.Collection, f Filter, limit int) ([]record.Record, error)
	All(ctx context.Context, c model.Collection, f Filter, batch int) iter.Seq2[record.Record, error]
	Metadata(ctx context.Context, c model.Collection, fields []string, f Filter, batch int) iter.Seq2[record.Record, error]
	Page(ctx context.Context, c model.Collection, q RangeQuery) ([]Row, error)
	Range(ctx context.Context, c model.Collection, q RangeQuery) iter.Seq2[record.Record, error]
	Latest(ctx context.Context, c model.Collection, q RangeQuery) ([]record.Record, error)
	LatestBefore(ctx context.Context, c model.Collection, field string, cutoff time.Time, f Filter) (doc record.Record, found bool, err error)
	LateArrivals(ctx context.Context, c model.Collection, q LateQuery) iter.Seq2[record.Record, error]

	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (rowsAffected int64, err error)

	InTx(ctx context.Context, fn func(ctx context.Context, tx Tx) error) error
	WithLock(ctx context.Context, key string, fn func(ctx context.Context, tx Tx) error) error
	WithLockWait(ctx context.Context, key string, wait time.Duration, fn func(ctx context.Context, tx Tx) error) error
}

type Tx interface {
	DB
	AfterCommit(fn func(ctx context.Context))
	Pgx() pgx.Tx
}

type SessionLock struct{ lost chan struct{} }

func (s *Store) AcquireSessionLock(ctx context.Context, key string) (lock *SessionLock, ok bool, err error)
func (l *SessionLock) Lost() <-chan struct{}
func (l *SessionLock) Release(ctx context.Context) error

func LockID(key string) int64
func Detached(ctx context.Context) context.Context

var (
	ErrNotFound    error
	ErrNotOpen     error
	ErrLockTimeout error
	ErrStoreInTx   error
)

type ImmutableRecordError struct {
	Collection model.Collection
	Key        string
}

func (e *ImmutableRecordError) Error() string
func (e *ImmutableRecordError) ErrorKind() string

func (s *Store) Get(ctx context.Context, c model.Collection, key string) (record.Record, error)
func (s *Store) Find(ctx context.Context, c model.Collection, key string) (record.Record, bool, error)
func (s *Store) Put(ctx context.Context, c model.Collection, key string, r record.Record, opts ...PutOption) (record.Record, error)
func (s *Store) Delete(ctx context.Context, c model.Collection, key string) error
func (s *Store) List(ctx context.Context, c model.Collection, f Filter, limit int) ([]record.Record, error)
func (s *Store) All(ctx context.Context, c model.Collection, f Filter, batch int) iter.Seq2[record.Record, error]
func (s *Store) Metadata(ctx context.Context, c model.Collection, fields []string, f Filter, batch int) iter.Seq2[record.Record, error]
func (s *Store) Page(ctx context.Context, c model.Collection, q RangeQuery) ([]Row, error)
func (s *Store) Range(ctx context.Context, c model.Collection, q RangeQuery) iter.Seq2[record.Record, error]
func (s *Store) Latest(ctx context.Context, c model.Collection, q RangeQuery) ([]record.Record, error)
func (s *Store) LatestBefore(ctx context.Context, c model.Collection, field string, cutoff time.Time, f Filter) (record.Record, bool, error)
func (s *Store) LateArrivals(ctx context.Context, c model.Collection, q LateQuery) iter.Seq2[record.Record, error]
func (s *Store) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
func (s *Store) Exec(ctx context.Context, sql string, args ...any) (int64, error)
func (s *Store) InTx(ctx context.Context, fn func(ctx context.Context, tx Tx) error) error
func (s *Store) WithLock(ctx context.Context, key string, fn func(ctx context.Context, tx Tx) error) error
func (s *Store) WithLockWait(ctx context.Context, key string, wait time.Duration, fn func(ctx context.Context, tx Tx) error) error

var _ DB = (*Store)(nil)
