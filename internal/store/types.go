package store

import (
	"context"
	"iter"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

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

func Immutable() PutOption {
	return func(o *putOptions) { o.immutable = true }
}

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

var (
	_ DB = (*Store)(nil)
	_ Tx = (*level)(nil)
)
