//go:build integration

package marketdb_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

var minute = time.Date(2026, time.December, 20, 10, 0, 0, 123456000, time.UTC)

func dec(text string) pydec.Dec { return pydec.MustParse(text) }

func ptr[T any](v T) *T { return &v }

func rowsOf(full bool) []marketdata.Row {
	instrument := marketdata.Instrument{InstrumentID: `it's \ "mkt" перп`, TokenID: "aave:AAVE", Venue: "okx"}
	kline := marketdata.Kline{Instrument: instrument, OpenTime: minute, O: dec("300.1"), H: dec("302"), L: dec("0.000000000000000001"), C: dec("301.5"), VolumeNative: dec("12.000000000000000001")}
	bar := marketdata.FlowBar{Instrument: instrument, MinuteStart: minute, BuyQty: dec("50000000000000"), SellQty: dec("1E-7"), NBuy: 4294967295, NSell: 1,
		SumSqQty: dec("2500000000000000000000000001.000000000000000000000000000000000001")}
	book := marketdata.Book{Instrument: instrument, ExchangeTS: minute, Mid: dec("300.123456789012345678"), SpreadBps: dec("-1.5")}
	reading := marketdata.Reading{Instrument: instrument, Metric: marketdata.OI, TS: minute, Source: marketdata.RestSource(marketdata.OIHyperliquid, true), Value: dec("1000")}
	liquidation := marketdata.Liquidation{Instrument: instrument, TS: minute, EventHash: "bare", Side: "LONG_LIQ", QtyNative: dec("3")}
	if full {
		kline.VolumeUSD, kline.QuoteUSDRate, kline.Complete = ptr(dec("3618.25")), ptr(dec("0.999")), true
		bar.BuyUSD, bar.SellUSD, bar.H, bar.L, bar.C = ptr(dec("0")), ptr(dec("2")), ptr(dec("3")), ptr(dec("4")), ptr(dec("5"))
		bar.SizeBuckets, bar.BoundarySegments, bar.ReferencePoints = ptr(`{"a<b":"1.50"}`), ptr(`[{"x":null}]`), ptr("[]")
		bar.LastTrade, bar.FirstTradeID, bar.LastTradeID, bar.GapReason, bar.Complete = ptr(`{"id":"т\n1"}`), ptr("00012"), ptr(""), ptr("SEQUENCE_GAP"), true
		book.Depth, book.RangeCoveredPct, book.AskImpact, book.IndependentREST = ptr(`{"ask":{"p1":{"usd":"7"}}}`), ptr(`{"ask":"2.5"}`), ptr(`[{"usd":1000,"impact_bps":null}]`), ptr(`{"ok":true}`)
		book.QuoteUSDRate, book.IntegrityOK, book.SecondPathConfirmed = ptr(dec("1")), true, true
		reading.Metric, reading.Source = marketdata.FundingSettled, marketdata.StreamSource("funding", false)
		reading.ValueUSD, reading.IntervalH, reading.FundingTime, reading.BucketS = ptr(dec("0")), ptr(dec("8")), ptr(minute.Add(time.Hour)), ptr(uint32(300))
		liquidation.EventHash, liquidation.Price, liquidation.NotionalUSD, liquidation.CompleteFeed = "full", ptr(dec("300")), ptr(dec("900")), true
	}
	return []marketdata.Row{kline, bar, book, reading, liquidation}
}

func insert(t *testing.T, client *clickhouse.Client, version uint64, rows ...marketdata.Row) {
	t.Helper()
	for _, row := range rows {
		if err := marketdb.Insert(testkit.Context(t), client, client.Database(), row.Table(), []marketdata.Row{row}, minute.Add(time.Minute), version); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEveryColumnSurvivesTheRoundTrip(t *testing.T) {
	client, ctx := testkit.ClickHouse(t), testkit.Context(t)
	for version, full := range []bool{true, false} {
		rows := rowsOf(full)
		insert(t, client, uint64(version+1), rows...)
		stored, err := marketdb.Stored(ctx, client, client.Database(), rows)
		if err != nil || len(stored) != len(rows) {
			t.Fatalf("%d rows, %v", len(stored), err)
		}
		for _, row := range rows {
			back := stored[row.Key()]
			if !row.SameFacts(back) || string(back.JSON(minute, 1)) != string(row.JSON(minute, 1)) {
				t.Errorf("wrote %s\nread  %s", row.JSON(minute, 1), back.JSON(minute, 1))
			}
		}
	}
}

func TestLinesNameEveryColumnOfTheirTable(t *testing.T) {
	client, ctx := testkit.ClickHouse(t), testkit.Context(t)
	for _, row := range rowsOf(true) {
		var line map[string]any
		if err := json.Unmarshal(row.JSON(minute, 1), &line); err != nil {
			t.Fatal(err)
		}
		found, err := client.Rows(ctx, "SELECT name FROM system.columns WHERE database = {d:String} AND table = {t:String} ORDER BY name",
			clickhouse.Params{"d": client.Database(), "t": row.Table()})
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, column := range found {
			names = append(names, record.Str(column, "name"))
		}
		if written := slices.Sorted(maps.Keys(line)); !slices.Equal(written, names) {
			t.Errorf("%s: %q\nthe table has %q", row.Table(), written, names)
		}
	}
}

func TestStoredFindsOnlyTheAskedKeysInTheirNewestVersion(t *testing.T) {
	client, ctx := testkit.ClickHouse(t), testkit.Context(t)
	var written, asked []marketdata.Row
	for i := range 2500 {
		row := marketdata.Reading{Instrument: marketdata.Instrument{InstrumentID: fmt.Sprint("i", i%3)}, Metric: marketdata.OI,
			TS: minute.Add(time.Duration(i) * time.Hour / 2), Source: "rest:a", Value: dec(fmt.Sprint(i))}
		written = append(written, row)
		if i%2 == 0 {
			asked = append(asked, row)
		}
		other := row
		other.Source = "ws:a"
		written = append(written, other)
	}
	if err := marketdb.Insert(ctx, client, client.Database(), marketdata.ReadingsTable, written, minute, 5); err != nil {
		t.Fatal(err)
	}
	newer, older := asked[0].(marketdata.Reading), asked[1].(marketdata.Reading)
	newer.Value, older.Value = dec("-1"), dec("-2")
	insert(t, client, 6, newer)
	insert(t, client, 4, older)
	missing := newer
	missing.InstrumentID = "none"
	stored, err := marketdb.Stored(ctx, client, client.Database(), append(slices.Clone(asked), missing))
	if err != nil || len(stored) != len(asked) {
		t.Fatalf("%d rows of %d, %v", len(stored), len(asked), err)
	}
	asked[0] = newer
	for _, row := range asked {
		if !row.SameFacts(stored[row.Key()]) {
			t.Fatalf("%s: %+v", row.Key(), stored[row.Key()])
		}
	}
	if nothing, err := marketdb.Stored(ctx, client, client.Database(), nil); err != nil || len(nothing) != 0 {
		t.Fatalf("%v %v", nothing, err)
	}
}

func TestRoundedValuesAreStoredAndFoundUnchanged(t *testing.T) {
	client, ctx := testkit.ClickHouse(t), testkit.Context(t)
	kline := marketdata.Kline{Instrument: marketdata.Instrument{InstrumentID: "i"}, OpenTime: minute.Add(300 * time.Nanosecond),
		O: dec("0.0000000000000000019"), VolumeUSD: ptr(dec("1.23456789012345678951"))}
	insert(t, client, 1, kline)
	found, err := client.Rows(ctx, "SELECT toString(o) AS o, toString(volume_usd) AS usd FROM mkt.klines_1m FINAL", nil)
	if err != nil || found[0]["o"] != "0.000000000000000002" || found[0]["usd"] != "1.23456789012345679" {
		t.Fatalf("%v %v", found, err)
	}
	stored, err := marketdb.Stored(ctx, client, client.Database(), []marketdata.Row{kline})
	if err != nil || !kline.SameFacts(stored[kline.Key()]) {
		t.Fatalf("%v %v", stored, err)
	}
}

func TestClickHouseCalculatesTheSameLiquidationHash(t *testing.T) {
	client, ctx := testkit.ClickHouse(t), testkit.Context(t)
	bare := marketdata.Liquidation{Instrument: marketdata.Instrument{InstrumentID: "bybit:AAVE"}, TS: minute, Side: "LONG_LIQ", QtyNative: dec("1E-7")}
	priced := bare
	priced.TS, priced.Price, priced.QtyNative = minute.Add(-456*time.Microsecond), ptr(dec("300.10")), dec("12000")
	for _, row := range []marketdata.Liquidation{bare, priced} {
		row.EventHash = marketdata.EventHash(row.InstrumentID, row.TS, row.Side, row.Price, row.QtyNative, 1)
		insert(t, client, 1, row)
	}
	found, err := client.Rows(ctx, `SELECT count() AS n FROM mkt.liq_obs FINAL WHERE event_hash =
lower(hex(SHA256(concat(instrument_id, '|', toString(ts), '|', side, '|', ifNull(toString(price), ''), '|', toString(qty_native), '|1'))))`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := record.Int(found[0], "n"); n != 2 {
		t.Fatal(found)
	}
}

func TestInsertRefusesWhatClickHouseWouldChangeSilently(t *testing.T) {
	client, ctx := testkit.ClickHouse(t), testkit.Context(t)
	rows := rowsOf(true)
	try := func(table string, recordedAt time.Time, row marketdata.Row) string {
		return string(fault.KindOf(marketdb.Insert(ctx, client, client.Database(), table, []marketdata.Row{row}, recordedAt, 1)))
	}
	timeless := rows[0].(marketdata.Kline)
	timeless.OpenTime = time.Time{}
	unfunded := rows[3].(marketdata.Reading)
	unfunded.FundingTime = &time.Time{}
	for name, kind := range map[string]string{
		"no time": try(marketdata.KlinesTable, minute, timeless), "no funding time": try(marketdata.ReadingsTable, minute, unfunded),
		"no record time": try(marketdata.KlinesTable, time.Time{}, rows[0]), "other table": try(marketdata.BooksTable, minute, rows[0]),
		"unknown table": try("trades", minute, rows[0]),
	} {
		if kind != "ValueError" {
			t.Errorf("%s: %s", name, kind)
		}
	}
	if kind := try(marketdata.KlinesTable, minute, nil); kind != "TypeError" {
		t.Error(kind)
	}
	huge, unknown, nowhere := timeless, unfunded, unfunded
	huge.OpenTime, huge.C = minute, dec("1e70")
	unknown.FundingTime, unknown.Metric = nil, "LAST"
	nowhere.FundingTime, nowhere.Source = nil, "PUBLIC_REST"
	for _, row := range []marketdata.Row{huge, unknown, nowhere} {
		if kind := try(row.Table(), minute, row); kind != "RuntimeError" {
			t.Errorf("%s: %s", row.Key(), kind)
		}
	}
	if err := marketdb.Insert(ctx, client, client.Database(), marketdata.BooksTable, nil, minute, 1); err != nil {
		t.Error(err)
	}
	stored, err := marketdb.Stored(ctx, client, client.Database(), []marketdata.Row{huge, unknown, nowhere})
	if err != nil || len(stored) != 0 {
		t.Errorf("%v %v", stored, err)
	}
	if err := marketdb.Insert(ctx, client, "mkt; DROP", marketdata.BooksTable, nil, minute, 1); fault.KindOf(err) != "ValueError" {
		t.Error(err)
	}
	if _, err := marketdb.Stored(ctx, client, "mkt; DROP", rows); fault.KindOf(err) != "ValueError" {
		t.Error(err)
	}
}

func TestDifferencesFromTheTargetSchema(t *testing.T) {
	client, ctx := testkit.ClickHouse(t), testkit.Context(t)
	if err := marketdb.RunFile(ctx, client, "testdata/differences.sql"); err != nil {
		t.Fatal(err)
	}
}
