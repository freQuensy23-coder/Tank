package store

import (
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/marketdata"
)

func TestSupersede(t *testing.T) {
	valued := kline(0, "2")
	valued.VolumeUSD, valued.QuoteUSDRate = ptr(dec("6")), ptr(dec("1"))
	open := kline(0, "2")
	open.Complete = false
	oi := mark("5")
	oi.Metric, oi.ValueUSD, oi.FundingTime = marketdata.OI, ptr(dec("9")), ptr(minuteAt(3))
	bareOI := oi
	bareOI.ValueUSD, bareOI.FundingTime = nil, nil
	otherOI := bareOI
	otherOI.Value = dec("6")
	book := marketdata.Book{Instrument: instrument, ExchangeTS: minuteAt(0), Mid: dec("2"), SpreadBps: dec("1"), IntegrityOK: true}
	confirmed := book
	confirmed.SecondPathConfirmed, confirmed.IndependentREST = true, ptr(`{"mid":"2"}`)
	moved := book
	moved.Mid = dec("3")
	liquidation := marketdata.Liquidation{Instrument: instrument, TS: minuteAt(0), EventHash: "x", Side: "LONG_LIQ", QtyNative: dec("1")}
	paid := liquidation
	paid.NotionalUSD = ptr(dec("4"))
	repriced := paid
	repriced.NotionalUSD = ptr(dec("4.001"))
	tail := mark("1.0000000000000000004")
	for _, c := range []struct {
		name         string
		stored, next marketdata.Row
		want         marketdata.Row
		changed      bool
	}{
		{"same candle", kline(0, "2"), kline(0, "2.0"), nil, false},
		{"new close", kline(0, "2"), kline(0, "3"), kline(0, "3"), true},
		{"open candle after the closed one", kline(0, "2"), open, kline(0, "2"), false},
		{"closed candle after the open one", open, kline(0, "2"), kline(0, "2"), true},
		{"candle without a rate", valued, kline(0, "2"), valued, false},
		{"candle gets a rate", kline(0, "2"), valued, valued, true},
		{"other candle without a rate", valued, kline(0, "3"), kline(0, "3"), true},
		{"complete bar stays", flowBar(0, true), flowBar(0, false), flowBar(0, true), false},
		{"bar is proven", flowBar(0, false), flowBar(0, true), flowBar(0, true), true},
		{"dollars of open interest stay", oi, bareOI, oi, false},
		{"dollars of open interest arrive", bareOI, oi, oi, true},
		{"other open interest", oi, otherOI, otherOI, true},
		{"digits the table cannot hold", mark("1"), tail, nil, false},
		{"confirmation stays", confirmed, book, confirmed, false},
		{"confirmation arrives", book, confirmed, confirmed, true},
		{"other book at the same time", confirmed, moved, moved, true},
		{"dollars of a liquidation stay", paid, liquidation, paid, false},
		{"the first dollars of a liquidation stay", paid, repriced, paid, false},
		{"dollars of a liquidation arrive", liquidation, paid, paid, true},
	} {
		got, changed := supersede(c.stored, c.next)
		if changed != c.changed || c.want != nil && !got.SameFacts(c.want) {
			t.Errorf("%s: changed %v, got %s", c.name, changed, got.JSON(minuteAt(0), 1))
		}
	}
}
