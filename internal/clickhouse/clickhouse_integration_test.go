//go:build integration

package clickhouse_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func table(t *testing.T) *clickhouse.Client {
	t.Helper()
	client := testkit.ClickHouse(t)
	err := client.Exec(context.Background(), "CREATE TABLE mkt.probe (`k` String, `ts` DateTime64(6, 'UTC'), `n` UInt64, "+
		"`flag` Nullable(Bool), `names` Array(String), `_version` UInt64) ENGINE = ReplacingMergeTree(_version) "+
		"PARTITION BY toYYYYMMDD(ts) ORDER BY (k)", nil)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func insert(t *testing.T, client *clickhouse.Client, rows ...record.Record) {
	t.Helper()
	var lines [][]byte
	for _, row := range rows {
		row["_version"] = client.NextVersion()
		line, err := record.Dumps(row, record.CanonicalStyle)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line)
	}
	if err := client.Insert(context.Background(), "mkt.probe", lines); err != nil {
		t.Fatal(err)
	}
}

func TestRoundTripKeepsValuesAndTheNewestVersion(t *testing.T) {
	client := table(t)
	if client.Database() == "mkt" {
		t.Fatal("the test must not use the shared database")
	}
	at := time.Date(2026, 10, 27, 13, 0, 0, 250000000, time.UTC)
	insert(t, client, record.Record{"k": "mkt it's \\ €", "ts": clickhouse.Time(at), "n": uint64(1), "flag": nil, "names": []any{}})
	insert(t, client, record.Record{"k": "mkt it's \\ €", "ts": clickhouse.Time(at), "n": uint64(18446744073709551615), "flag": true, "names": []any{"a'b"}})

	var q clickhouse.Query
	q.Where("`ts` = " + q.Param(at, "DateTime64(6, 'UTC')"))
	q.Where("`flag` = " + q.Param(true, "Bool"))
	q.Where("`names` = " + q.Param("['a\\'b']", "Array(String)"))
	q.Where("startsWith(`k`, " + q.Param("mkt it's", "String") + ")")
	q.Where("substring(`k`, 5) IN " + q.Param([]string{"other", "it's \\ €"}, "Array(String)"))
	rows, err := client.Rows(context.Background(), "SELECT * FROM mkt.probe FINAL WHERE "+q.Predicate(), q.Params())
	if err != nil || len(rows) != 1 {
		t.Fatalf("%v %v", rows, err)
	}
	row := rows[0]
	if row["k"] != "mkt it's \\ €" || record.PyStr(row["n"]) != "18446744073709551615" || row["flag"] != true {
		t.Fatalf("%v", row)
	}
	if stored, err := timeprec.ParseTime(row["ts"]); err != nil || !stored.Equal(at) {
		t.Fatalf("%v %v", row["ts"], err)
	}
	var none clickhouse.Query
	none.Where("`k` IN " + none.Param([]string{}, "Array(String)"))
	if rows, err := client.Rows(context.Background(), "SELECT * FROM mkt.probe WHERE "+none.Predicate(), none.Params()); err != nil || len(rows) != 0 {
		t.Fatalf("%v %v", rows, err)
	}
}

func TestInsertAcceptsMoreThanAHundredPartitions(t *testing.T) {
	client := table(t)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var rows []record.Record
	for day := range 150 {
		rows = append(rows, record.Record{"k": strconv.Itoa(day), "ts": clickhouse.Time(start.AddDate(0, 0, day)), "n": uint64(day), "names": []any{}})
	}
	insert(t, client, rows...)
	seen := 0
	for _, err := range client.Stream(context.Background(), "SELECT k FROM mkt.probe", nil) {
		if err != nil {
			t.Fatal(err)
		}
		seen++
	}
	if seen != 150 {
		t.Fatalf("%d rows", seen)
	}
}

func TestServerErrorsAreReported(t *testing.T) {
	client := testkit.ClickHouse(t)
	_, err := client.Rows(context.Background(), "SELECT * FROM mkt.absent", nil)
	if err == nil || !strings.HasPrefix(err.Error(), "ClickHouse 404: ") || !strings.Contains(err.Error(), "Code: 60. DB::Exception") {
		t.Fatalf("%v", err)
	}
	var q clickhouse.Query
	q.Where("1 = " + q.Param(nil, "UInt8"))
	if _, err := client.Rows(context.Background(), "SELECT 1 WHERE "+q.Predicate(), q.Params()); err == nil {
		t.Fatal("a missing parameter was accepted")
	}
	failed := false
	for _, err := range client.Stream(context.Background(), "SELECT throwIf(number = 3000000) FROM numbers(4000000)", nil) {
		failed = failed || err != nil && strings.Contains(err.Error(), "Code: 395.")
	}
	if !failed {
		t.Fatal("an error in the middle of the answer was lost")
	}
}
