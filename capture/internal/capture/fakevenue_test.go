package capture

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/books"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
)

type fakeTrade struct {
	id  int64
	ts  time.Time
	buy bool
}

type fakeVenue struct {
	inst       *venue.Instrument
	trades     []fakeTrade
	retention  time.Time
	calls      int
	multiplier string
	tradesErr  error
	onTrades   func()

	derivatives  *Derivatives
	history      map[string]oiPage
	historyAsked [][2]time.Time
	tickers      int
}

type oiPage struct {
	rows []any
	next string
}

func (f *fakeVenue) raw(t fakeTrade) any {
	switch f.inst.VenueName() {
	case "coinbase":
		side := "sell"
		if !t.buy {
			side = "buy"
		}
		return map[string]any{"trade_id": json.Number(strconv.FormatInt(t.id, 10)), "time": pytime.ISO(t.ts), "price": "10.5", "size": "2", "side": side}
	case "okx":
		side := "sell"
		if t.buy {
			side = "buy"
		}
		return map[string]any{"instId": f.inst.Symbol, "tradeId": strconv.FormatInt(t.id, 10), "px": "10.5", "sz": "2", "side": side, "ts": strconv.FormatInt(t.ts.UnixMilli(), 10)}
	case "binance":
		return map[string]any{"a": json.Number(strconv.FormatInt(t.id, 10)), "p": "10.5", "q": "2", "T": json.Number(strconv.FormatInt(t.ts.UnixMilli(), 10)), "m": !t.buy}
	case "kraken":
		side := "s"
		if t.buy {
			side = "b"
		}
		secs := strconv.FormatFloat(float64(t.ts.UnixMicro())/1e6, 'f', 6, 64)
		return []any{"10.5", "2", json.Number(secs), side, "l", "", json.Number(strconv.FormatInt(t.id, 10))}
	}
	return nil
}

func (f *fakeVenue) Trades(_ context.Context, start, end *time.Time, cursor any) ([]any, any, error) {
	f.calls++
	if f.onTrades != nil {
		f.onTrades()
	}
	if f.tradesErr != nil {
		return nil, nil, f.tradesErr
	}
	var rows []any
	available := func(t fakeTrade) bool { return f.retention.IsZero() || !t.ts.Before(f.retention) }
	switch f.inst.VenueName() {
	case "coinbase", "okx":
		limit := 1000
		if f.inst.VenueName() == "okx" {
			limit = 100
		}
		var below int64 = 1 << 62
		var before time.Time
		switch {
		case cursor != nil:
			below, _ = strconv.ParseInt(text(cursor), 10, 64)
		case end != nil && f.inst.VenueName() == "okx":
			before = end.Add(time.Millisecond)
		}
		var picked []fakeTrade
		for i := len(f.trades) - 1; i >= 0 && len(picked) < limit; i-- {
			t := f.trades[i]
			if t.id < below && (before.IsZero() || t.ts.Before(before)) && available(t) {
				picked = append(picked, t)
			}
		}
		for _, t := range picked {
			rows = append(rows, f.raw(t))
		}
		if len(picked) == 0 {
			return rows, nil, nil
		}
		return rows, strconv.FormatInt(picked[len(picked)-1].id, 10), nil
	case "binance":
		for _, t := range f.trades {
			if len(rows) == 1000 {
				break
			}
			if cursor != nil {
				from, _ := strconv.ParseInt(text(cursor), 10, 64)
				if t.id >= from {
					rows = append(rows, f.raw(t))
				}
				continue
			}
			if (start == nil || !t.ts.Before(*start)) && (end == nil || !t.ts.After(*end)) {
				rows = append(rows, f.raw(t))
			}
		}
		return rows, nil, nil
	case "kraken":
		var since int64
		if cursor != nil {
			since, _ = strconv.ParseInt(text(cursor), 10, 64)
		} else if start != nil {
			since = start.UnixNano()
		}
		last := since
		for _, t := range f.trades {
			if len(rows) == 1000 {
				break
			}
			if t.ts.UnixNano() > since {
				rows = append(rows, f.raw(t))
				last = t.ts.UnixNano()
			}
		}
		return rows, strconv.FormatInt(last, 10), nil
	}
	return nil, nil, errors.New("NO_LISTED_TRADE_BACKFILL")
}

func (f *fakeVenue) Discover(context.Context) (map[string]any, error) {
	if f.multiplier != "" {
		return map[string]any{"contract_multiplier": f.multiplier}, nil
	}
	return map[string]any{"contract_multiplier": "1"}, nil
}
func (f *fakeVenue) Klines(context.Context, *time.Time, *time.Time) ([]any, error) { return nil, nil }
func (f *fakeVenue) Ticker(context.Context) (map[string]any, error) {
	f.tickers++
	return nil, errors.New("no ticker")
}
func (f *fakeVenue) Derivatives(context.Context) (*Derivatives, error) {
	if f.derivatives != nil {
		return f.derivatives, nil
	}
	return nil, errors.New("no derivatives")
}
func (f *fakeVenue) OIHistory(_ context.Context, start, end time.Time, cursor string) ([]any, string, error) {
	f.historyAsked = append(f.historyAsked, [2]time.Time{start, end})
	page, found := f.history[cursor]
	if !found {
		return nil, "", errors.New("no such page")
	}
	return page.rows, page.next, nil
}
func (f *fakeVenue) DepthSnapshot(context.Context) (map[string]any, error) {
	return nil, errors.New("no depth")
}
func (f *fakeVenue) IndependentBook(context.Context, marketdata.Book) (books.SecondPath, error) {
	return books.SecondPath{}, errors.New("no book")
}
func (f *fakeVenue) RecentTrades(context.Context, int) ([]any, error) { return nil, nil }

type fakeVenues struct{ v *fakeVenue }

func (f fakeVenues) Venue(*venue.Instrument, int) Venue             { return f.v }
func (f fakeVenues) FXRate(context.Context, string) (string, error) { return "1", nil }
