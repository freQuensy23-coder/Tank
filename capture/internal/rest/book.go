package rest

import (
	"context"
	"fmt"

	"github.com/freQuensy23-coder/Tank/capture/internal/books"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
)

func (a *Adapter) DepthSnapshot(ctx context.Context) (map[string]any, error) {
	var base, path string
	switch a.key {
	case "binance.spot":
		base, path = Binance, "/api/v3/depth"
	case "binance.usdm":
		base, path = BinanceUSDM, "/fapi/v1/depth"
	default:
		return nil, fmt.Errorf("no listed REST book snapshot for %s", a.key)
	}
	body, err := a.Client.Do(ctx, "GET", base+path, map[string]string{"symbol": a.Inst.Symbol, "limit": "1000"}, nil, a.Priority)
	if err != nil {
		return nil, err
	}
	return object(body, "depth snapshot")
}

var ErrNoSecondPath error = &pyval.SemanticError{Msg: "NO_LISTED_SECOND_PATH"}

const precise = pydec.Precise

var tenThousand = pydec.FromInt(10000)

func (a *Adapter) restBook(ctx context.Context) (map[string]any, error) {
	var body any
	var err error
	switch a.key {
	case "binance.spot":
		body, err = a.Client.Do(ctx, "GET", Binance+"/api/v3/depth", map[string]string{"symbol": a.Inst.Symbol, "limit": "5"}, nil, 2)
	case "coinbase.spot":
		body, err = a.Client.Do(ctx, "GET", Coinbase+"/products/"+a.Inst.Symbol+"/book", map[string]string{"level": "2"}, nil, 2)
	default:
		return nil, ErrNoSecondPath
	}
	if err != nil {
		return nil, err
	}
	return object(body, "REST book")
}

func bestPrice(book map[string]any, side string) (any, error) {
	levels, err := list(book[side], "book "+side)
	if err != nil || len(levels) == 0 {
		return nil, fmt.Errorf("IndexError: list index out of range")
	}
	level, err := list(levels[0], "book level")
	if err != nil || len(level) == 0 {
		return nil, fmt.Errorf("IndexError: list index out of range")
	}
	return level[0], nil
}

func bestPrices(book map[string]any) (bid, ask pydec.Dec, err error) {
	bidRaw, err := bestPrice(book, "bids")
	if err != nil {
		return bid, ask, err
	}
	askRaw, err := bestPrice(book, "asks")
	if err != nil {
		return bid, ask, err
	}
	if bid, err = pyval.Decimal(bidRaw); err != nil {
		return bid, ask, err
	}
	if ask, err = pyval.Decimal(askRaw); err != nil {
		return bid, ask, err
	}
	if bid.Sign() <= 0 || ask.Cmp(bid) <= 0 {
		return bid, ask, pyval.Semantic("independent REST book is empty or crossed")
	}
	return bid, ask, nil
}

func (a *Adapter) IndependentBook(ctx context.Context, stream marketdata.Book) (books.SecondPath, error) {
	raw, err := a.restBook(ctx)
	if err != nil {
		return books.SecondPath{}, err
	}
	at := pytime.ISO(a.now())
	bid, ask, err := bestPrices(raw)
	if err != nil {
		return books.SecondPath{}, err
	}
	mid := pydec.MustDiv(pydec.Add(bid, ask, precise), pydec.FromInt(2), precise)
	spread := pydec.Mul(pydec.MustDiv(pydec.Sub(ask, bid, precise), mid, precise), tenThousand, precise)
	ratio, err := pydec.Div(mid, stream.Mid, precise)
	if err != nil {
		return books.SecondPath{}, fmt.Errorf("decimal.DivisionByZero: stream mid is zero")
	}
	divergence := pydec.Mul(pydec.Sub(ratio, pydec.FromInt(1), precise).Abs(precise), tenThousand, precise)
	ticks := pydec.Zero
	if pyval.Truthy(a.Inst.TickSize) {
		tick, err := pyval.Decimal(a.Inst.TickSize)
		if err != nil {
			return books.SecondPath{}, err
		}
		ticks = pydec.Mul(pydec.MustDiv(tick, mid, precise), tenThousand, precise)
	}
	tolerance := pydec.Max(pydec.Max(spread, stream.SpreadBps), pydec.Mul(pydec.FromInt(2), ticks, precise))
	return books.SecondPath{Confirmed: divergence.Cmp(tolerance) <= 0, REST: books.Independent{
		Source: "PUBLIC_REST", TS: at, ReceivedTS: pytime.ISO(a.now()),
		BestBid: bid.String(), BestAsk: ask.String(), Mid: mid.String(), SpreadBps: spread.String(),
		PriceDivergenceBps: divergence.String(), ToleranceBps: tolerance.String(),
		ToleranceMethod: "MAX_OBSERVED_SPREAD_OR_TWO_TICKS",
	}}, nil
}

func FXRate(ctx context.Context, c *Client, quote string) (string, error) {
	body, err := c.Do(ctx, "GET", Coinbase+"/products/"+quote+"-USD/stats", nil, nil, 0)
	if err != nil {
		return "", err
	}
	m, err := object(body, "stats")
	if err != nil {
		return "", err
	}
	last, err := need(m, "last")
	if err != nil {
		return "", err
	}
	rate, err := pyval.Decimal(last)
	if err != nil {
		return "", err
	}
	return rate.String(), nil
}
