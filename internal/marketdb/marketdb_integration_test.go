//go:build integration

package marketdb_test

import (
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestCreateRunsOnceAndRefusesHalfASchema(t *testing.T) {
	client, ctx := testkit.ClickHouse(t), testkit.Context(t)
	if err := marketdb.Create(ctx, client, client.Database()); err != nil {
		t.Fatal(err)
	}
	if err := client.Exec(ctx, "DROP TABLE mkt.readings", nil); err != nil {
		t.Fatal(err)
	}
	err := marketdb.Create(ctx, client, client.Database())
	if fault.KindOf(err) != "RuntimeError" || !strings.Contains(err.Error(), "but not [readings]") {
		t.Fatal(err)
	}
}

func TestAnInsertedRowIsReadBackAndNullsAreRefused(t *testing.T) {
	client, ctx := testkit.ClickHouse(t), testkit.Context(t)
	bar := `{"instrument_id":"i","token_id":"t","venue":"okx","minute_start":"2026-12-24 00:00:00.000000","buy_qty":"1.5","sell_qty":"2",` +
		`"buy_usd":null,"sell_usd":null,"n_buy":1,"n_sell":1,"sum_sq_qty":"6.25","h":"110.000000000000000001","l":null,"c":null,` +
		`"complete":true,"gap_reason":null,"recorded_at":"2026-12-24 00:01:01.000000","_version":1}`
	if err := client.Insert(ctx, "mkt.flow_bars_1m", [][]byte{[]byte(bar)}); err != nil {
		t.Fatal(err)
	}
	found, err := client.Rows(ctx, "SELECT toString(buy_qty) AS buy, toString(h) AS h, l, complete FROM mkt.flow_bars_1m FINAL", nil)
	if err != nil || len(found) != 1 {
		t.Fatalf("%v %v", found, err)
	}
	if row := found[0]; row["buy"] != "1.5" || row["h"] != "110.000000000000000001" || row["l"] != nil || row["complete"] != true {
		t.Fatalf("%v", row)
	}
	broken := strings.Replace(bar, `"buy_qty":"1.5"`, `"buy_qty":null`, 1)
	if err := client.Insert(ctx, "mkt.flow_bars_1m", [][]byte{[]byte(broken)}); err == nil {
		t.Fatal("a null became zero")
	}
}
