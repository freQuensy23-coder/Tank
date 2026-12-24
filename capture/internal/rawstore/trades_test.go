package rawstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func print(id string, ts time.Time) *normalize.Trade {
	return &normalize.Trade{
		InstrumentID: "kraken:spot:BTC/USD", TokenID: "bitcoin:BTC", Venue: "kraken", VenueSymbol: "BTC/USD",
		MarketType: "SPOT", TradeID: id, TS: ts, TSPrec: "EXACT", Side: "BUY",
		Qty: pydec.MustParse("0.5"), Price: pydec.MustParse("84758.80"), QuoteNotional: pydec.MustParse("42379.4"),
		QuoteAsset: "USD", MetricKey: "kraken.spot.trades", CaptureSource: "WS",
	}
}

func writer(ch Inserter, log *bytes.Buffer) *Trades {
	return New(ch, testkit.Clock(), "tank-capture/test", "cfg", slog.New(slog.NewTextHandler(log, nil)))
}

type lines struct{ got [][]byte }

func (l *lines) Insert(_ context.Context, _ string, batch [][]byte) error {
	l.got = append(l.got, batch...)
	return nil
}

type full struct {
	lines
	refuse bool
}

func (f *full) Insert(ctx context.Context, table string, batch [][]byte) error {
	if f.refuse {
		return &clickhouse.StatusError{Status: 500, Body: "Code: 243. DB::Exception: Cannot reserve 1.00 MiB, not enough space. (NOT_ENOUGH_SPACE)"}
	}
	return f.lines.Insert(ctx, table, batch)
}

func TestAFullDiskKeepsThePrintsInOrder(t *testing.T) {
	sink := &full{refuse: true}
	w := writer(sink, &bytes.Buffer{})
	at := time.Date(2026, 12, 23, 19, 19, 48, 0, time.UTC)
	for _, id := range []string{"1", "2"} {
		w.Add(print(id, at))
		if err := w.Flush(testkit.Context(t), at); err == nil {
			t.Fatal("a refused insert is not reported")
		}
	}
	sink.refuse = false
	w.Add(print("3", at))
	for range 2 {
		if err := w.Flush(testkit.Context(t), at); err != nil {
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
		t.Fatalf("every print is written once, in order, when there is space again: %v", ids)
	}
}

func TestCoinbaseReprintKeepsTheFirstStamp(t *testing.T) {
	sink := &lines{}
	w := writer(sink, &bytes.Buffer{})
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
	if err := w.Flush(testkit.Context(t), ws); err != nil {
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
	w := writer(sink, &bytes.Buffer{})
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
	if err := w.Flush(testkit.Context(t), ws); err != nil {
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

type picky struct {
	lines
	calls   int
	refused string
	down    int
}

func (p *picky) Insert(ctx context.Context, table string, batch [][]byte) error {
	p.calls++
	if p.down == p.calls {
		return errors.New("connection reset")
	}
	if p.refused != "" && strings.Contains(string(bytes.Join(batch, nil)), p.refused) {
		return &clickhouse.StatusError{Status: 400, Body: "Code: 407. DB::Exception: Decimal value is too big. (DECIMAL_OVERFLOW)"}
	}
	return p.lines.Insert(ctx, table, batch)
}

func add(w *Trades, count int) time.Time {
	at := testkit.Now()
	for i := range count {
		w.Add(print("t"+string(rune('a'+i)), at))
	}
	return at
}

func TestOnlyTheRefusedTradeIsLostAndLogged(t *testing.T) {
	sink, log := &picky{refused: `"trade_id":"tc"`}, &bytes.Buffer{}
	w := writer(sink, log)
	if err := w.Flush(testkit.Context(t), add(w, 7)); err != nil {
		t.Fatal(err)
	}
	if len(sink.got) != 6 || strings.Contains(string(bytes.Join(sink.got, nil)), sink.refused) {
		t.Fatalf("%d trades stored", len(sink.got))
	}
	if strings.Count(log.String(), "raw trade refused and dropped") != 1 || !strings.Contains(log.String(), "class=DECIMAL_OVERFLOW row=kraken:spot:BTC/USD|tc") {
		t.Fatalf("log %q", log)
	}
}

func TestTradesWaitWhileClickHouseIsDown(t *testing.T) {
	sink := &picky{down: 1}
	w := writer(sink, &bytes.Buffer{})
	at := add(w, 3)
	if err := w.Flush(testkit.Context(t), at); err == nil {
		t.Fatal("the failure is hidden")
	}
	w.Add(print("later", at))
	if err := w.Flush(testkit.Context(t), at); err != nil || len(sink.got) != 4 || !strings.Contains(string(sink.got[3]), "later") {
		t.Fatalf("%d trades, %v", len(sink.got), err)
	}
	if err := w.Flush(testkit.Context(t), at); err != nil || len(sink.got) != 4 {
		t.Fatal("stored trades are sent again")
	}
}

func TestAFailureWhileSplittingKeepsWhatIsNotStored(t *testing.T) {
	sink := &picky{refused: `"trade_id":"tb"`, down: 5}
	w := writer(sink, &bytes.Buffer{})
	at := add(w, 4)
	if err := w.Flush(testkit.Context(t), at); err == nil || len(sink.got) != 1 {
		t.Fatalf("%d trades, %v", len(sink.got), err)
	}
	if err := w.Flush(testkit.Context(t), at); err != nil || len(sink.got) != 3 {
		t.Fatalf("%d trades, %v", len(sink.got), err)
	}
}
