//go:build integration

package supply

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/ratebudget"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const lendBorrow = "https://yields.llama.fi/lendBorrow"

func stored(t *testing.T, env *testkit.Env, documents record.Record, replay map[string][]any) (*Reader, *answers) {
	t.Helper()
	files := map[string][]byte{}
	for name, document := range documents {
		text, err := json.Marshal(document)
		if err != nil {
			t.Fatal(err)
		}
		files[name+".yaml"] = text
	}
	gen, err := config.NewTestGeneration(config.Settings{}, files, "config", "code")
	if err != nil {
		t.Fatal(err)
	}
	web := &answers{replay: replay}
	r, err := New(Deps{Store: env.Store, Gen: gen, Clock: env.Clock, Budgets: ratebudget.New(env.Clock), Transport: web, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	return r, web
}

func TestPort_test_restart_resumes_supply_cadences_from_stored_observations(t *testing.T) {
	env := testkit.NewEnv(t)
	token := record.Record{"token_id": "test:T", "contracts": []any{}, "fundamentals_status": "NOT_SUPPORTED"}
	replay := map[string][]any{lendBorrow: {jsonInt("200"), "[]"}}
	first, web := stored(t, env, registry(token), replay)
	if err := first.guarded(testkit.Context(t)); err != nil {
		t.Fatal(err)
	}
	newest, err := capturedb.NewestSupply(testkit.Context(t), env.Store, "test:T", env.Clock.Now())
	if err != nil || len(newest) != 5 || len(web.asked) != 1 {
		t.Fatalf("%v %v %v", newest, web.asked, err)
	}
	restarted, web := stored(t, env, registry(token), replay)
	if err := restarted.guarded(testkit.Context(t)); err != nil {
		t.Fatal(err)
	}
	if len(web.asked) != 0 || len(restarted.refreshed) != 5 {
		t.Fatalf("%v %v", web.asked, restarted.refreshed)
	}
	env.Clock.Advance(27 * time.Minute)
	if err := restarted.guarded(testkit.Context(t)); err != nil || len(web.asked) != 1 {
		t.Fatalf("%v %v", web.asked, err)
	}
}

func TestAStateOlderThanADayIsNotRestored(t *testing.T) {
	env := testkit.NewEnv(t)
	r, _ := stored(t, env, registry(record.Record{"token_id": "t"}), nil)
	if err := r.record(testkit.Context(t), record.Record{"token_id": "t"}, rows.SupplyInventory, "", "x", nil); err != nil {
		t.Fatal(err)
	}
	if err := r.resume(testkit.Context(t), env.Clock.Now().Add(24*time.Hour+time.Microsecond)); err != nil || len(r.refreshed) != 0 {
		t.Fatalf("%v %v", r.refreshed, err)
	}
}

func TestPort_test_lending_collect_flush_typed_storage_and_22_token_cache(t *testing.T) {
	env := testkit.NewEnv(t)
	address := func(digit int) string { return "0x" + strings.Repeat(strconv.Itoa(digit), 40) }
	var tokens []any
	for i := range 22 {
		contracts := []any{}
		if i < 2 {
			contracts = append(contracts, record.Record{"chain": "Base", "address": address(i + 1)})
		}
		tokens = append(tokens, record.Record{"token_id": "token:" + strconv.Itoa(i), "contracts": contracts})
	}
	documents := registry(tokens...)
	documents["registry"].(record.Record)["lending_pool_catalog"] = record.Record{"source_sha256": "public-fixture", "pools": []any{
		record.Record{"pool_id": "allowed", "project": "morpho-blue", "chain": "Base", "underlying_tokens": []any{address(1)}},
	}}
	amounts := `"totalSupplyUsd":"10.000000000000000001","totalBorrowUsd":"3.0000000000000000003","apyBaseBorrow":"2.125"`
	r, web := stored(t, env, documents, map[string][]any{lendBorrow: {jsonInt("200"),
		`[{"pool":"allowed","underlyingTokens":["` + address(1) + `"],` + amounts + `},{"pool":"unregistered","underlyingTokens":["` + address(2) + `"],` + amounts + `}]`}})
	for _, token := range r.tokens {
		if err := r.readLending(testkit.Context(t), token); err != nil {
			t.Fatal(err)
		}
	}
	read := func(tokenID string) rows.SupplyObs {
		found, err := capturedb.NewestSupply(testkit.Context(t), env.Store, tokenID, env.Clock.Now())
		if err != nil || len(found) != 1 {
			t.Fatalf("%v %v", found, err)
		}
		return found[0]
	}
	measured, unknown := read("token:0"), read("token:1")
	pool := record.List(measured.Payload, "pools")[0].(record.Record)
	if measured.Reason != nil || pool["utilization"] != "0.3" || pool["total_supply_usd"] != "10.000000000000000001" {
		t.Fatalf("%+v", measured)
	}
	if *unknown.Reason != "NO_MATCHED_LENDING_POOLS" || !record.Equal(record.Path(unknown.Payload, "identity_evidence", "unmapped_pool_ids"), []any{"unregistered"}) {
		t.Fatalf("%+v", unknown)
	}
	read("token:21")
	if len(web.asked) != 1 {
		t.Fatal(web.asked)
	}
}

func TestAHotTokenIsReadOnItsShorterCadence(t *testing.T) {
	env := testkit.NewEnv(t)
	ctx := testkit.Context(t)
	r, _ := stored(t, env, registry(record.Record{"token_id": "hot"}, record.Record{"token_id": "base"}), map[string][]any{lendBorrow: {jsonInt("200"), "[]"}})
	if _, err := env.Store.Exec(ctx, `INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, known_at, last_news_at)
VALUES ('E', 'x', 'OPEN', 'x', false, 'HIGH', @now::timestamptz, @now::timestamptz)`, pgx.NamedArgs{"now": env.Clock.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Store.Exec(ctx, `INSERT INTO tank.capture_targets (event_id, token_id, priority, active_from, anchor, backfill_status)
VALUES ('E', 'hot', 1, @now::timestamptz, @now::timestamptz, 'PENDING')`, pgx.NamedArgs{"now": env.Clock.Now()}); err != nil {
		t.Fatal(err)
	}
	inventories := func() (hot, base int) {
		for token, count := range map[string]*int{"hot": &hot, "base": &base} {
			found, err := capturedb.SupplySince(ctx, env.Store, token, rows.SupplyInventory, testkit.Now(), env.Clock.Now())
			if err != nil {
				t.Fatal(err)
			}
			*count = len(found)
		}
		return hot, base
	}
	for range 2 {
		if err := r.guarded(ctx); err != nil {
			t.Fatal(err)
		}
		env.Clock.Advance(14 * time.Minute)
	}
	if hot, base := inventories(); hot != 2 || base != 1 {
		t.Fatalf("%d %d", hot, base)
	}
}

func TestRunStopsWithItsContext(t *testing.T) {
	env := testkit.NewEnv(t)
	r, _ := stored(t, env, registry(), nil)
	ctx, cancel := context.WithCancel(testkit.Context(t))
	done := make(chan error)
	go func() { done <- r.Run(ctx) }()
	cancel()
	if err := <-done; err == nil {
		t.Fatal("the loop ended without the reason of its stop")
	}
}
