//go:build integration

package store_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestTextColumnsKeepOtherValuesAsJSON(t *testing.T) {
	s := testkit.Postgres(t)
	for _, check := range []struct {
		value any
		want  string
	}{
		{json.Number("5"), "5"}, {1.5, "1.5"}, {true, "true"}, {"", ""}, {[]any{1, nil}, "[1, null]"},
		{record.Record{"b": 1, "a": "ю"}, `{"a": "\u044e", "b": 1}`},
	} {
		put(t, s, model.Tokens, "t", record.Record{"token_id": "t", "symbol": check.value})
		if got := one[string](t, s, "SELECT symbol FROM reg.tokens"); got != check.want {
			t.Errorf("%v is stored as %s, want %s", check.value, got, check.want)
		}
	}
}

func TestRefusedValuesCarryTheErrorNamesOfTheDriver(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	const at = "2026-12-24T01:02:03Z"
	for _, check := range []struct {
		column string
		value  any
		kind   fault.Kind
	}{
		{"input_tokens", true, "DatatypeMismatch"},
		{"input_tokens", "x", "InvalidTextRepresentation"},
		{"input_tokens", json.Number("99999999999999999999"), "NumericValueOutOfRange"},
		{"cost_usd", json.Number("123456789012345678901234567890"), "NumericValueOutOfRange"},
		{"cost_usd", record.Record{"a": 1}, "ProgrammingError"},
		{"at", "nope", fault.ValueError},
		{"note", "a\x00b", "UntranslatableCharacter"},
		{"model", nil, "CheckViolation"},
	} {
		_, err := s.Put(ctx, model.LLMUsage, "k", merged(record.Record{"at": at}, record.Record{check.column: check.value}))
		if kind := fault.KindOf(err); kind != string(check.kind) {
			t.Errorf("%s=%v: %s (%v), want %s", check.column, check.value, kind, err, check.kind)
		}
	}
	_, err := s.Exec(ctx, "SELECT * FROM absent")
	refused(t, err, "UndefinedTable", "absent")
}

func TestReadsInsideATransactionSeeItsWrites(t *testing.T) {
	s, at := testkit.Postgres(t), now()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		put(t, tx, model.Events, "e", record.Record{"event_id": "e", "known_to_us_at": iso(at)})
		query := store.RangeQuery{TimeField: "known_to_us_at", Limit: 5}
		listed, err := tx.List(ctx, model.Events, nil, 5)
		must(t, err)
		latest, err := tx.Latest(ctx, model.Events, query)
		must(t, err)
		rows, err := tx.Page(ctx, model.Events, query)
		must(t, err)
		_, before, err := tx.LatestBefore(ctx, model.Events, "known_to_us_at", at.Add(time.Second), nil)
		must(t, err)
		counts := []int{
			len(listed), len(latest), len(rows),
			len(collect(t, tx.All(ctx, model.Events, nil, 5))),
			len(collect(t, tx.Range(ctx, model.Events, query))),
			len(collect(t, tx.Metadata(ctx, model.Events, []string{"event_id"}, nil, 5))),
			len(collect(t, tx.LateArrivals(ctx, model.Events, store.LateQuery{ArrivalField: "known_to_us_at", TimeField: "public_at", TimeEnd: now()}))),
		}
		for i, count := range counts {
			if count != 1 {
				t.Errorf("read %d returned %d rows", i, count)
			}
		}
		if !before {
			t.Error("latest before missed the event")
		}
		none, err := s.List(store.Detached(ctx), model.Events, nil, 5)
		if err != nil || len(none) != 0 {
			t.Errorf("another connection sees %d rows, %v", len(none), err)
		}
		return nil
	})
}
