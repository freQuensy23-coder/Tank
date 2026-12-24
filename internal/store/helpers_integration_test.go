//go:build integration

package store_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const addFeed = "INSERT INTO tank.feeds (source_id, feed, cursor) VALUES ($1, 'f', '{}')"

func probe(t *testing.T, size int32) *store.Store {
	t.Helper()
	s, err := store.Open(testkit.Context(t), store.Config{URL: testkit.PostgresURL(t), MaxConn: size})
	must(t, err)
	t.Cleanup(s.Close)
	exec(t, s, addFeed, "one")
	return s
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func refused(t *testing.T, err error, kind fault.Kind, text string) {
	t.Helper()
	var kinded fault.Kinded
	if !errors.As(err, &kinded) || kinded.ErrorKind() != string(kind) || !strings.Contains(err.Error(), text) {
		t.Fatalf("got error %v, want %s with %q", err, kind, text)
	}
}

func exec(t *testing.T, q store.Querier, sql string, args ...any) {
	t.Helper()
	_, err := q.Exec(testkit.Context(t), sql, args...)
	must(t, err)
}

func one[T any](t *testing.T, q store.Querier, sql string, args pgx.NamedArgs) T {
	t.Helper()
	value, found, err := store.One[T](testkit.Context(t), q, sql, args)
	must(t, err)
	if !found {
		t.Fatalf("no row: %s", sql)
	}
	return value
}

func feeds(t *testing.T, q store.Querier) string {
	t.Helper()
	names, err := store.Collect[string](testkit.Context(t), q, "SELECT source_id FROM tank.feeds ORDER BY source_id", nil)
	must(t, err)
	return strings.Join(names, ",")
}

func idle(t *testing.T, s *store.Store) {
	t.Helper()
	if stat := s.Pool().Stat(); stat.AcquiredConns() != 0 {
		t.Fatalf("%d connections are still acquired", stat.AcquiredConns())
	}
}

func inTx(t *testing.T, s *store.Store, fn func(ctx context.Context, tx store.Tx) error) {
	t.Helper()
	must(t, s.InTx(testkit.Context(t), fn))
}
