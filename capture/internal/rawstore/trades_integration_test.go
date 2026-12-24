//go:build integration

package rawstore

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestTradesInsertAndDeduplicate(t *testing.T) {
	ch, ctx := testkit.ClickHouse(t), testkit.Context(t)
	w := writer(ch, &bytes.Buffer{})
	at := time.Date(2026, 10, 21, 12, 0, 1, 500000000, time.UTC)
	for _, id := range []string{"1", "2", "1"} {
		w.Add(print(id, at))
		if err := w.Flush(ctx, at); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := ch.Rows(ctx, "SELECT toString(count()) AS n, toString(min(price)) AS p, toString(min(ts)) AS ts FROM "+Table+" FINAL", nil)
	if err != nil || len(rows) != 1 || rows[0]["n"] != "2" || rows[0]["p"] != "84758.8" || rows[0]["ts"] != "2026-10-21 12:00:01.500000" {
		t.Fatalf("rows = %v %v", rows, err)
	}
}

func TestATradeClickHouseRefusesDoesNotTakeTheOthers(t *testing.T) {
	ch, ctx := testkit.ClickHouse(t), testkit.Context(t)
	log := &bytes.Buffer{}
	w := writer(ch, log)
	at := testkit.Now()
	for _, id := range []string{"1", "2", "3", "4", "5"} {
		trade := print(id, at)
		if id == "3" {
			trade.Qty = pydec.MustParse("1E30")
		}
		w.Add(trade)
	}
	if err := w.Flush(ctx, at); err != nil {
		t.Fatal(err)
	}
	rows, err := ch.Rows(ctx, "SELECT arrayStringConcat(arraySort(groupArray(trade_id)), ',') AS ids FROM "+Table+" FINAL", nil)
	if err != nil || rows[0]["ids"] != "1,2,4,5" || strings.Count(log.String(), "refused and dropped") != 1 {
		t.Fatalf("%v %v, log %q", rows, err, log)
	}
}
