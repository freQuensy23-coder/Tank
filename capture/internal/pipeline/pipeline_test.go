package pipeline_test

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/books"
	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/pipeline"
	"github.com/freQuensy23-coder/Tank/capture/internal/points"
	"github.com/freQuensy23-coder/Tank/capture/internal/stream"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type wall struct{ at time.Time }

func (w *wall) Now() time.Time           { return w.at }
func (w *wall) Monotonic() time.Duration { return w.at.Sub(testkit.Now()) }

type bench struct {
	pipe   *pipeline.Pipeline
	member *stream.Member
	clock  *wall
	log    *bytes.Buffer

	mu   sync.Mutex
	rows []marketdata.Row
}

func newBench(venueName, kind string, confirm pipeline.Confirmer) *bench {
	b := &bench{clock: &wall{testkit.Now()}, log: &bytes.Buffer{}}
	inst := &venue.Instrument{
		ID: venueName + ":" + strings.ToLower(kind) + ":ABC", TokenID: "test:ABC", Venue: venueName, MarketType: kind, Symbol: "ABC",
		QuoteAsset: "USD", ContractMultiplier: "1", FundingIntervalH: "8", Active: true,
	}
	fx := normalize.NewFX()
	b.pipe = pipeline.New(points.New(b.clock, func(row marketdata.Row) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.rows = append(b.rows, row)
	}), fx, b.clock, nil, confirm)
	b.pipe.Log = slog.New(slog.NewTextHandler(b.log, nil))
	b.member = &stream.Member{Inst: inst, Book: books.New(inst, b.clock, b.clock.Now)}
	return b
}

func (b *bench) send(t *testing.T, frame string) {
	t.Helper()
	raw, err := pyval.Decode([]byte(frame))
	if err != nil {
		t.Fatal(err)
	}
	if err := b.pipe.Process(b.member, raw); err != nil {
		t.Fatal(err)
	}
}

func (b *bench) stored() map[string]marketdata.Row {
	found := map[string]marketdata.Row{}
	for _, row := range b.rows {
		found[row.Key()] = row
	}
	return found
}

func TestTwoEqualLiquidationsOfOneMessageAreTwoRowsAndARepeatAddsNone(t *testing.T) {
	b := newBench("bybit", "PERP_LINEAR", nil)
	order := `{"S":"Buy","v":"3","p":"2","T":1781654400000}`
	other := `{"S":"Sell","v":"3","p":"2","T":1781654400000}`
	message := `{"topic":"allLiquidation.ABC","data":[` + order + "," + other + "," + order + `]}`
	b.send(t, message)
	if len(b.stored()) != 3 {
		t.Fatalf("%d rows for three liquidations", len(b.stored()))
	}
	b.clock.at = b.clock.at.Add(time.Hour)
	b.send(t, message)
	if len(b.rows) != 6 || len(b.stored()) != 3 {
		t.Fatalf("a repeated message gave %d rows", len(b.stored()))
	}
	b.send(t, `{"topic":"allLiquidation.ABC","data":[`+order+`]}`)
	if len(b.stored()) != 3 {
		t.Fatal("a liquidation sent alone is another row")
	}
}

const (
	snapshot = `{"type":"snapshot","bids":[["99","1"]],"asks":[["101","1"]]}`
	update   = `{"type":"l2update","time":"2026-12-24T00:00:01Z","changes":[["buy","99.5","1"]]}`
)

func TestSecondPathAddsAConfirmedVersionOfTheSameBook(t *testing.T) {
	var asked []marketdata.Book
	b := newBench("coinbase", "SPOT", func(_ *venue.Instrument, row marketdata.Book) (books.SecondPath, error) {
		asked = append(asked, row)
		return books.SecondPath{Confirmed: true, REST: books.Independent{Mid: "100"}}, nil
	})
	b.send(t, snapshot)
	if len(b.rows) != 2 || len(b.stored()) != 1 || len(asked) != 1 || asked[0].SecondPathConfirmed {
		t.Fatalf("%d rows, asked %v", len(b.rows), asked)
	}
	if last := b.rows[1].(marketdata.Book); !last.SecondPathConfirmed || last.IndependentREST == nil {
		t.Fatalf("%+v", last)
	}
	b.send(t, update)
	if len(b.rows) != 2 {
		t.Fatal("a book was stored before the next step of eight seconds")
	}
	b.clock.at = b.clock.at.Add(8 * time.Second)
	b.send(t, update)
	if len(b.rows) != 4 {
		t.Fatalf("%d rows", len(b.rows))
	}
}

func TestFailedSecondPathIsLoggedAndTheBookStays(t *testing.T) {
	b := newBench("coinbase", "SPOT", func(*venue.Instrument, marketdata.Book) (books.SecondPath, error) {
		return books.SecondPath{}, errors.New("https://secret.example/?key=1")
	})
	b.send(t, snapshot)
	if len(b.rows) != 1 || !strings.Contains(b.log.String(), "second path not read") || strings.Contains(b.log.String(), "secret") {
		t.Fatalf("%d rows, log %q", len(b.rows), b.log)
	}
}

func TestOnlyOneConfirmationRunsPerInstrument(t *testing.T) {
	release := make(chan struct{})
	var running sync.WaitGroup
	b := newBench("coinbase", "SPOT", func(*venue.Instrument, marketdata.Book) (books.SecondPath, error) {
		<-release
		return books.SecondPath{Confirmed: true}, nil
	})
	started := 0
	b.pipe.Async = func(f func()) {
		started++
		running.Go(f)
	}
	b.send(t, snapshot)
	b.clock.at = b.clock.at.Add(8 * time.Second)
	b.send(t, update)
	close(release)
	running.Wait()
	if started != 1 {
		t.Fatalf("%d confirmations at once", started)
	}
	b.clock.at = b.clock.at.Add(8 * time.Second)
	b.send(t, update)
	running.Wait()
	if started != 2 {
		t.Fatal("no confirmation after the first one ended")
	}
}

func TestCrossedBookIsStoredAsBrokenAndNotConfirmed(t *testing.T) {
	asked := false
	b := newBench("coinbase", "SPOT", func(*venue.Instrument, marketdata.Book) (books.SecondPath, error) {
		asked = true
		return books.SecondPath{}, nil
	})
	b.send(t, `{"type":"snapshot","bids":[["102","1"]],"asks":[["101","1"]]}`)
	if row := b.rows[0].(marketdata.Book); row.IntegrityOK || asked {
		t.Fatalf("%+v", row)
	}
	if b.member.Book.IntegrityOK || b.member.Book.GapReason != "CROSSED_BOOK" {
		t.Fatal("the live book does not know that it is crossed")
	}
}

func TestVenuesWithoutASecondPathAreNotAsked(t *testing.T) {
	b := newBench("bybit", "SPOT", func(*venue.Instrument, marketdata.Book) (books.SecondPath, error) {
		t.Error("asked")
		return books.SecondPath{}, nil
	})
	b.send(t, `{"topic":"orderbook.200.ABC","type":"snapshot","ts":1781654400000,"data":{"b":[["99","1"]],"a":[["101","1"]],"u":1}}`)
	if len(b.rows) != 1 {
		t.Fatalf("%d rows", len(b.rows))
	}
}

func TestContextIsStoredEveryTenSeconds(t *testing.T) {
	b := newBench("bybit", "PERP_LINEAR", nil)
	frame := `{"topic":"tickers.ABC","type":"snapshot","ts":1781654400000,"data":{"markPrice":"2","indexPrice":"3","fundingRate":"0.1","nextFundingTime":"1781658000000"}}`
	b.send(t, frame)
	b.send(t, frame)
	if len(b.rows) != 3 {
		t.Fatalf("%d rows", len(b.rows))
	}
	if funding := b.rows[2].(marketdata.Reading); funding.FundingTime == nil || funding.FundingTime.UnixMilli() != 1781658000000 {
		t.Fatalf("%+v", funding)
	}
	b.clock.at = b.clock.at.Add(10 * time.Second)
	b.send(t, frame)
	if len(b.rows) != 6 {
		t.Fatalf("%d rows", len(b.rows))
	}
}

func TestTradesReachTheirReader(t *testing.T) {
	b := newBench("bybit", "SPOT", nil)
	var got []*normalize.Trade
	b.pipe.OnTrade = func(_ *venue.Instrument, trade *normalize.Trade) { got = append(got, trade) }
	b.send(t, `{"topic":"publicTrade.ABC","data":[{"i":"1","p":"2","v":"3","T":1781654400000,"S":"Buy"}]}`)
	if len(got) != 1 || got[0].TradeID != "1" || got[0].CaptureSource != "WS" || len(b.rows) != 0 {
		t.Fatalf("%v", got)
	}
}

func TestRowsOfATetherMarketCarryTheRateKnownNow(t *testing.T) {
	b := newBench("bybit", "PERP_LINEAR", nil)
	b.member.Inst.QuoteAsset = "USDT"
	book := `{"topic":"orderbook.200.ABC","type":"snapshot","ts":1781654400000,"data":{"b":[["99","10"]],"a":[["101","1000"]],"u":1}}`
	liquidation := `{"topic":"allLiquidation.ABC","data":[{"S":"Buy","v":"3","p":"2","T":1781654400000}]}`
	last := func() (marketdata.Book, marketdata.Liquidation) {
		b.rows = nil
		b.send(t, book)
		b.send(t, liquidation)
		b.clock.at = b.clock.at.Add(8 * time.Second)
		return b.rows[0].(marketdata.Book), b.rows[1].(marketdata.Liquidation)
	}
	if row, liq := last(); row.QuoteUSDRate != nil || liq.NotionalUSD != nil {
		t.Fatalf("a rate before the first one is known: %v %v", row.QuoteUSDRate, liq.NotionalUSD)
	}
	for _, rate := range []string{"0.5", "0.25"} {
		b.pipe.FX.Remember("USDT", map[time.Time]string{b.clock.at: rate})
		row, liq := last()
		if row.QuoteUSDRate == nil || row.QuoteUSDRate.String() != rate || !strings.Contains(*row.AskImpact, `{"usd":10000,"impact_bps":"100"}`) {
			t.Fatalf("rate %s: %v %s", rate, row.QuoteUSDRate, *row.AskImpact)
		}
		if want := map[string]string{"0.5": "3.0", "0.25": "1.50"}[rate]; liq.NotionalUSD == nil || liq.NotionalUSD.String() != want {
			t.Fatalf("rate %s: a liquidation of %v", rate, liq.NotionalUSD)
		}
	}
	b.clock.at = b.clock.at.Add(normalize.QuoteUSDMaxAge)
	if row, liq := last(); row.QuoteUSDRate != nil || liq.NotionalUSD != nil {
		t.Fatalf("a rate of six hours ago is still used: %v %v", row.QuoteUSDRate, liq.NotionalUSD)
	}
}
