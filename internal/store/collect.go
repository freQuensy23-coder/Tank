package store

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"time"

	"github.com/jackc/pgx/v5"
)

func Collect[T any](ctx context.Context, q Querier, sql string, args pgx.NamedArgs) ([]T, error) {
	found, err := q.Query(ctx, sql, args)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(found, scanner[T]())
	return items, translate(ctx, err)
}

func One[T any](ctx context.Context, q Querier, sql string, args pgx.NamedArgs) (row T, found bool, err error) {
	selected, err := q.Query(ctx, sql, args)
	if err != nil {
		return row, false, err
	}
	row, err = pgx.CollectExactlyOneRow(selected, scanner[T]())
	if errors.Is(err, pgx.ErrNoRows) {
		return row, false, nil
	}
	return row, err == nil, translate(ctx, err)
}

func Affected(ctx context.Context, q Querier, sql string, args pgx.NamedArgs) (int64, error) {
	return q.Exec(ctx, sql, args)
}

func scanner[T any]() pgx.RowToFunc[T] {
	kind := reflect.TypeFor[T]()
	single := reflect.PointerTo(kind).Implements(reflect.TypeFor[sql.Scanner]())
	if kind.Kind() != reflect.Struct || kind == reflect.TypeFor[time.Time]() || single {
		return pgx.RowTo[T]
	}
	return pgx.RowToStructByName[T]
}
