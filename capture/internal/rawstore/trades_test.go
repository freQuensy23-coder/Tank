package rawstore

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/pydec"
	"github.com/freQuensy23-coder/Tank/capture/internal/store"
)

func print(id string, ts time.Time) *normalize.Trade {
	return &normalize.Trade{
		InstrumentID: "kraken:spot:BTC/USD", TokenID: "bitcoin:BTC", Venue: "kraken", VenueSymbol: "BTC/USD",
		MarketType: "SPOT", TradeID: id, TS: ts, TSPrec: "EXACT", Side: "BUY",
		Qty: pydec.MustParse("0.5"), Price: pydec.MustParse("84758.80"), QuoteNotional: pydec.MustParse("42379.4"),
		QuoteAsset: "USD", MetricKey: "kraken.spot.trades", CaptureSource: "WS",
	}
}

func TestTradesInsertAndDeduplicate(t *testing.T) {
	raw := os.Getenv("CLICKHOUSE_TEST_URL")
	if raw == "" {
		t.Skip("CLICKHOUSE_TEST_URL not set")
	}
	ch, err := store.NewClickHouse(raw, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := ch.Exec(ctx, "TRUNCATE TABLE "+Table); err != nil {
		t.Fatal(err)
	}
	w := New(ch, "tank-capture/test", "cfg", slog.New(slog.NewTextHandler(io.Discard, nil)))
	at := time.Date(2026, 10, 21, 12, 0, 1, 500000000, time.UTC)
	w.Add(print("1", at))
	w.Add(print("2", at.Add(time.Second)))
	if err := w.Flush(at); err != nil {
		t.Fatal(err)
	}
	w.Add(print("1", at))
	if err := w.Flush(at); err != nil {
		t.Fatal(err)
	}
	rows, err := ch.Rows(ctx, "SELECT count() AS n, toString(min(price)) AS p, toString(min(ts)) AS ts FROM "+Table+" FINAL", nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := rows[0]["n"]; n == nil || n.(interface{ String() string }).String() != "2" || rows[0]["p"] != "84758.8" || rows[0]["ts"] != "2026-10-21 12:00:01.500000" {
		t.Fatalf("rows = %v", rows)
	}
}

type lines struct{ got [][]byte }

func (l *lines) Insert(_ context.Context, _ string, batch [][]byte) error {
	l.got = append(l.got, batch...)
	return nil
}

type refusing struct {
	lines
	refuse bool
}

func (r *refusing) Insert(ctx context.Context, table string, batch [][]byte) error {
	if r.refuse {
		return errors.New("clickhouse 500: Code: 243. DB::Exception: Cannot reserve 1.00 MiB, not enough space. (NOT_ENOUGH_SPACE)")
	}
	return r.lines.Insert(ctx, table, batch)
}

func TestRefusedInsertKeepsThePrintsInOrder(t *testing.T) {
	sink := &refusing{refuse: true}
	w := New(sink, "tank-capture/test", "cfg", slog.New(slog.NewTextHandler(io.Discard, nil)))
	at := time.Date(2026, 12, 23, 19, 19, 48, 0, time.UTC)
	for _, id := range []string{"1", "2"} {
		w.Add(print(id, at))
		if err := w.Flush(at); err == nil {
			t.Fatal("a refused insert is reported")
		}
	}
	sink.refuse = false
	w.Add(print("3", at))
	for range 2 {
		if err := w.Flush(at); err != nil {
			t.Fatal(err)
		}
	}
	var ids []string
	for _, line := range sink.got {
		var row map[string]any
		if err := json.Unmarshal(line, &row); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, row["trade_id"].(string))
	}
	if !slices.Equal(ids, []string{"1", "2", "3"}) {
		t.Fatalf("every print is written once, in order, after the refusal ends: %v", ids)
	}
}

func TestCoinbaseReprintKeepsTheFirstStamp(t *testing.T) {
	sink := &lines{}
	w := New(sink, "tank-capture/test", "cfg", slog.New(slog.NewTextHandler(io.Discard, nil)))
	ws := time.Date(2026, 10, 24, 5, 1, 50, 96235000, time.UTC)
	live := print("11024447", ws)
	live.InstrumentID, live.Venue, live.CaptureSource = "coinbase:spot:HYPE-USD", "coinbase", "WS"
	rest := *live
	rest.TS, rest.CaptureSource = ws.Add(time.Microsecond), "REST"
	other := *live
	other.TradeID, other.TS = "11024448", ws.Add(time.Microsecond)
	w.Add(live)
	w.Add(&rest)
	w.Add(&other)
	if err := w.Flush(ws); err != nil {
		t.Fatal(err)
	}
	var stamps []string
	for _, line := range sink.got {
		var row map[string]any
		if err := json.Unmarshal(line, &row); err != nil {
			t.Fatal(err)
		}
		stamps = append(stamps, row["ts"].(string))
	}
	if stamps[0] != "2026-10-24 05:01:50.096235" || stamps[1] != stamps[0] || stamps[2] != "2026-10-24 05:01:50.096236" {
		t.Fatalf("a REST reprint of a Coinbase trade reuses its first stamp so the row replaces itself: %v", stamps)
	}
	if !rest.TS.Equal(ws.Add(time.Microsecond)) {
		t.Fatal("the caller's trade is not changed")
	}
}

func TestKrakenReprintKeepsTheFirstStampAndOthersPassThrough(t *testing.T) {
	sink := &lines{}
	w := New(sink, "tank-capture/test", "cfg", slog.New(slog.NewTextHandler(io.Discard, nil)))
	ws := time.Date(2026, 10, 24, 14, 34, 2, 347552000, time.UTC)
	kraken := print("112806606", ws)
	rest := *kraken
	rest.TS = ws.Add(time.Microsecond)
	binance := print("9", ws)
	binance.InstrumentID, binance.Venue = "binance:spot:BTCUSDT", "binance"
	again := *binance
	again.TS = ws.Add(time.Microsecond)
	for _, tr := range []*normalize.Trade{kraken, &rest, binance, &again} {
		w.Add(tr)
	}
	if err := w.Flush(ws); err != nil {
		t.Fatal(err)
	}
	var stamps []string
	for _, line := range sink.got {
		var row map[string]any
		if err := json.Unmarshal(line, &row); err != nil {
			t.Fatal(err)
		}
		stamps = append(stamps, row["ts"].(string))
	}
	if stamps[1] != stamps[0] || stamps[3] == stamps[2] {
		t.Fatalf("Kraken reprints reuse the first stamp; venues that stamp consistently are written as given: %v", stamps)
	}
}
