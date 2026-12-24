package read

import (
	"context"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type noMarket struct{}

func (noMarket) Rows(context.Context, string, clickhouse.Params) ([]record.Record, error) {
	return nil, nil
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func ptr[T any](v T) *T { return &v }

func tools(t *testing.T, market MarketPort) *Set {
	t.Helper()
	gen := testkit.Generation(t)
	names, err := identity.New(identity.Deps{Gen: gen})
	must(t, err)
	s, err := New(Deps{Gen: gen, Clock: testkit.Clock(), Identity: names, Market: market})
	must(t, err)
	return s
}

func asRecords(value any) []record.Record { return records(record.Record{"list": value}, "list") }

func text(value any) string {
	s, _ := value.(string)
	return s
}

func given(run func(args []any) (any, error)) func(golden.Case) (any, error) {
	return func(c golden.Case) (any, error) {
		args, err := golden.Args(c)
		if err != nil {
			return nil, err
		}
		return run(args)
	}
}
