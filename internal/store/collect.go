package store

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

type named pgx.NamedArgs

func (n named) RewriteQuery(ctx context.Context, conn *pgx.Conn, sql string, args []any) (string, []any, error) {
	names := make(pgx.NamedArgs, len(n))
	for name := range n {
		names[name] = name
	}
	text, values, err := names.RewriteQuery(ctx, conn, sql, args)
	if err != nil {
		return "", nil, err
	}
	for i, value := range values {
		name, given := value.(string)
		if !given {
			return "", nil, fault.Value("Parameter %d of the statement has no value", i+1)
		}
		values[i] = n[name]
	}
	return text, values, nil
}

func Collect[T any](ctx context.Context, q Querier, sql string, args pgx.NamedArgs) ([]T, error) {
	found, err := q.Query(ctx, sql, named(args))
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(found, scanner[T]())
	return items, translate(ctx, err)
}

func One[T any](ctx context.Context, q Querier, sql string, args pgx.NamedArgs) (row T, found bool, err error) {
	selected, err := q.Query(ctx, sql, named(args))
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
	return q.Exec(ctx, sql, named(args))
}

func scanner[T any]() pgx.RowToFunc[T] {
	kind := reflect.TypeFor[T]()
	single := reflect.PointerTo(kind).Implements(reflect.TypeFor[sql.Scanner]())
	if kind.Kind() != reflect.Struct || kind == reflect.TypeFor[time.Time]() || single {
		return pgx.RowTo[T]
	}
	return pgx.RowToStructByName[T]
}
