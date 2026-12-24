//go:build integration

package marketdb_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func run(t *testing.T, client *clickhouse.Client, statements ...string) {
	t.Helper()
	for _, statement := range statements {
		if err := client.Exec(testkit.Context(t), statement, nil); err != nil {
			t.Fatal(err)
		}
	}
}

func value(t *testing.T, client *clickhouse.Client, query string) string {
	t.Helper()
	found, err := client.Rows(testkit.Context(t), "SELECT toString(("+query+")) AS value", clickhouse.Params{"database": client.Database()})
	if err != nil {
		t.Fatal(err)
	}
	return record.Str(found[0], "value")
}

func TestCheckAcceptsTheBaselineAndNamesEveryDifference(t *testing.T) {
	client, ctx := testkit.ClickHouse(t), testkit.Context(t)
	if err := marketdb.Check(ctx, client, client.Database()); err != nil {
		t.Fatal(err)
	}
	run(t, client,
		"ALTER TABLE mkt.klines_1m DROP COLUMN volume_usd", "ALTER TABLE mkt.klines_1m MODIFY COLUMN h Decimal(38, 18)",
		"ALTER TABLE mkt.readings ADD COLUMN extra UInt8", "DROP TABLE mkt.trades SYNC",
		"DROP TABLE mkt.liq_obs SYNC", "CREATE TABLE mkt.liq_obs (instrument_id String) ENGINE = MergeTree ORDER BY instrument_id",
	)
	err := marketdb.Check(ctx, client, client.Database())
	if fault.KindOf(err) != "RuntimeError" {
		t.Fatal(err)
	}
	for _, want := range []string{
		"klines_1m.volume_usd is missing", "klines_1m.h is Decimal(38, 18) and not Decimal(76, 18)", "readings.extra is unknown", "trades is missing",
		"liq_obs.event_hash is missing", "the engine of liq_obs is MergeTree and not ReplacingMergeTree(_version)",
		"the partition key of liq_obs is  and not toYYYYMMDD(ts)", "the sorting key of liq_obs is instrument_id and not instrument_id, ts, event_hash",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%s is not in %s", want, err)
		}
	}
	if strings.Contains(err.Error(), "book_summaries") {
		t.Error(err)
	}
	if err := marketdb.Check(ctx, client, "x y"); fault.KindOf(err) != "ValueError" {
		t.Error(err)
	}
}

func TestAReplayDatabaseIsCreatedAndDropped(t *testing.T) {
	client, ctx := testkit.ClickHouse(t), testkit.Context(t)
	replay := strings.Replace(client.Database(), "mkt_test_", "mkt_replay_", 1)
	t.Cleanup(func() {
		if err := marketdb.DropReplay(context.WithoutCancel(ctx), client, replay); err != nil {
			t.Error(err)
		}
	})
	if err := marketdb.Create(ctx, client, replay); err != nil {
		t.Fatal(err)
	}
	if err := marketdb.Check(ctx, client, replay); err != nil {
		t.Fatal(err)
	}
	if err := marketdb.ApplyRetention(ctx, client.WithDatabase(replay)); fault.KindOf(err) != "ValueError" {
		t.Fatal(err)
	}
	for range 2 {
		if err := marketdb.DropReplay(ctx, client, replay); err != nil {
			t.Fatal(err)
		}
	}
	if err := marketdb.Check(ctx, client, replay); err == nil {
		t.Fatal("the replay database is still there")
	}
	for _, other := range []string{"mkt", client.Database(), "mkt_replay_x; DROP DATABASE mkt", ""} {
		if err := marketdb.DropReplay(ctx, client, other); fault.KindOf(err) != "ValueError" {
			t.Errorf("%q: %v", other, err)
		}
	}
	if err := marketdb.Check(ctx, client, client.Database()); err != nil {
		t.Fatal(err)
	}
}

func TestTradesOfTheOldVersionStayWhenTheTablesAreCreated(t *testing.T) {
	client, ctx := testkit.ClickHouse(t), testkit.Context(t)
	run(t, client,
		"INSERT INTO mkt.trades (instrument_id, trade_id, ts, price, qty_native, _version) VALUES ('i', 't', now(), 1, 1, 1)",
		"DROP TABLE mkt.klines_1m SYNC", "DROP TABLE mkt.flow_bars_1m SYNC", "DROP TABLE mkt.book_summaries SYNC", "DROP TABLE mkt.readings SYNC", "DROP TABLE mkt.liq_obs SYNC",
	)
	if err := marketdb.Create(ctx, client, client.Database()); err != nil {
		t.Fatal(err)
	}
	if err := marketdb.Check(ctx, client, client.Database()); err != nil {
		t.Fatal(err)
	}
	if got := value(t, client, "SELECT count() FROM mkt.trades"); got != "1" {
		t.Fatal(got)
	}
}

func TestRetentionIsAppliedOnceAndReplacesAnOldView(t *testing.T) {
	client, ctx := testkit.ClickHouse(t), testkit.Context(t)
	const postgres = "postgresql(tank_postgres, schema = 'tank', `table` = 'preserved_market_days')"
	if strings.Count(marketdb.Retention(), postgres) != 1 {
		t.Fatal("the source of the kept days has changed")
	}
	from := func(table string) string { return strings.Replace(marketdb.Retention(), postgres, "mkt."+table, 1) }
	for _, days := range []string{"60", "50"} {
		run(t, client, fmt.Sprintf("CREATE VIEW mkt.days_%s AS SELECT toNullable(toDate(now('UTC')) - %s) AS day", days, days))
	}
	view := "SELECT uuid FROM system.tables WHERE database = {database:String} AND name = 'preserved_days_refresh'"
	apply := func(script string) string {
		if err := marketdb.ApplyRetentionScript(ctx, client, script); err != nil {
			t.Fatal(err)
		}
		run(t, client, "SYSTEM WAIT VIEW mkt.preserved_days_refresh")
		return value(t, client, view)
	}
	run(t, client, `INSERT INTO mkt.trades (instrument_id, trade_id, ts, price, qty_native, _version)
SELECT 'i', toString(d), toStartOfDay(now64(6, 'UTC')) - toIntervalDay(d) + toIntervalHour(12), 1, 1, 1 FROM (SELECT arrayJoin([0, 29, 40, 50, 60]) AS d)`)
	run(t, client, "SYSTEM STOP TTL MERGES mkt.trades")
	first := apply(from("days_60"))
	mutations := value(t, client, "SELECT count() FROM system.mutations WHERE database = {database:String}")
	if again := apply(from("days_60")); again != first {
		t.Fatal("the view was made again")
	}
	if after := value(t, client, "SELECT count() FROM system.mutations WHERE database = {database:String}"); after != mutations {
		t.Fatalf("%s mutations became %s", mutations, after)
	}
	slower := apply(strings.Replace(from("days_60"), "EVERY 5 MINUTE", "EVERY 7 MINUTE", 1))
	if slower == first {
		t.Fatal("the view kept its old interval")
	}
	if other := apply(from("days_50")); other == slower {
		t.Fatal("the old view stayed")
	}
	if kept := value(t, client, "SELECT count() FROM mkt.preserved_days FINAL WHERE day IN (toDate(now('UTC')) - 60, toDate(now('UTC')) - 50, toDate('1970-01-01'))"); kept != "3" {
		t.Fatalf("%s kept days", kept)
	}
	run(t, client, "SYSTEM START TTL MERGES mkt.trades", `INSERT INTO mkt.book_summaries (instrument_id, exchange_ts, mid, spread_bps, recorded_at, _version)
SELECT 'i', now64(6, 'UTC') - toIntervalHour(h), 1, 1, now(), 1 FROM (SELECT arrayJoin([0, 60, 100]) AS h)`,
		"OPTIMIZE TABLE mkt.book_summaries FINAL", "OPTIMIZE TABLE mkt.trades FINAL")
	if left := value(t, client, "SELECT count() FROM mkt.book_summaries"); left != "2" {
		t.Errorf("%s order books", left)
	}
	if left := value(t, client, "SELECT arrayStringConcat(arraySort(groupArray(trade_id)), ' ') FROM mkt.trades"); left != "0 29 50 60" {
		t.Errorf("trades %s", left)
	}
	if err := marketdb.Check(ctx, client, client.Database()); err != nil {
		t.Error(err)
	}
}
