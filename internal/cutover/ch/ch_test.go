package ch

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

var firstDay = time.Date(2026, time.November, 3, 0, 0, 0, 0, time.UTC)

func TestNewNeedsAClientAndAClock(t *testing.T) {
	if _, err := New(Deps{Clock: testkit.Clock()}); err == nil {
		t.Fatal("no client")
	}
	client, err := clickhouse.New("http://127.0.0.1:1", nil, nil, "mkt")
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Deps{ClickHouse: client, Clock: testkit.Clock()})
	if err != nil || c.archive != "mkt_old" || c.chunkRows != defaultChunkRows || c.retention == nil {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestADayIsCutWithoutGaps(t *testing.T) {
	for _, rows := range []uint64{101, 250, 1000, 100_000_000} {
		parts := sliced(firstDay, rows, 100)
		if !parts[0].from.Equal(firstDay) || !parts[len(parts)-1].until.Equal(firstDay.Add(day)) || len(parts) > 1440 {
			t.Fatal(rows, len(parts))
		}
		for i := 1; i < len(parts); i++ {
			if !parts[i].from.Equal(parts[i-1].until) || !parts[i].from.Before(parts[i].until) {
				t.Fatal(rows, parts[i-1], parts[i])
			}
		}
	}
}

func TestCompareNamesEachDifference(t *testing.T) {
	klines := targets()[0]
	sums := func(first float64) total {
		values := make([]float64, len(summed(klines.columns)))
		values[0] = first
		return total{Rows: 2, Hash: 7, Sums: values, Sizes: slices.Clone(values)}
	}
	part := chunk{firstDay, firstDay.Add(day)}
	if found := compare(klines, part, []total{sums(10)}, []total{sums(10.000000001)}); len(found) != 0 {
		t.Fatal(found)
	}
	other := sums(10.1)
	other.Hash = 8
	found := compare(klines, part, []total{sums(10)}, []total{other})
	if len(found) != 2 || !strings.HasSuffix(found[0], "has other values") || !strings.HasSuffix(found[1], "has the sum 10.1 of o and not 10") {
		t.Fatal(found)
	}
	if found := compare(klines, part, nil, []total{sums(1)}); len(found) != 1 || !strings.HasSuffix(found[0], "has 2 rows and not 0") {
		t.Fatal(found)
	}
}

func TestReportJoinsTheSameFlawOfTwoChunks(t *testing.T) {
	report := Report{}
	report.flaw(Flaw{Table: "b", Rows: 2, First: "2026-11-02", Last: "2026-11-03", Example: "late"})
	report.flaw(Flaw{Table: "a", Rows: 1})
	report.flaw(Flaw{Table: "b", Rows: 3, First: "2026-11-01", Last: "2026-11-01", Example: "early"})
	report.arrange()
	want := []Flaw{{Table: "a", Rows: 1}, {Table: "b", Rows: 5, First: "2026-11-01", Last: "2026-11-03", Example: "early"}}
	if !slices.Equal(report.NotConverted, want) {
		t.Fatalf("%+v", report.NotConverted)
	}
}

func TestOnlyKnownColumnsAreWritten(t *testing.T) {
	for _, made := range targets() {
		for _, from := range made.sources {
			if from.target != made.name || columnNames(from.columns) != columnNames(made.columns) {
				t.Errorf("%s: %s", from.table, columnNames(from.columns))
			}
			if statement := from.insert("mkt_old", "mkt", firstDay, firstDay.Add(day)); strings.Contains(statement, "trades") || strings.Contains(statement, "preserved_days") {
				t.Error(statement)
			}
		}
	}
}
