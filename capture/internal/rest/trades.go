package rest

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pyval"
)

func (a *Adapter) Trades(ctx context.Context, start, end *time.Time, cursor any) ([]any, any, error) {
	s := a.Inst.Symbol
	k := a.key
	params := map[string]string{}
	switch {
	case strings.HasPrefix(k, "binance"):
		if start != nil {
			params["startTime"] = itoa(millis(*start))
		}
		if end != nil {
			params["endTime"] = itoa(millis(*end))
		}
		if cursor != nil {
			params = map[string]string{"fromId": pyval.Str(cursor)}
		}
		base, path := Binance, "/api/v3/aggTrades"
		if !strings.HasSuffix(k, "spot") {
			base, path = BinanceUSDM, "/fapi/v1/aggTrades"
		}
		params["symbol"], params["limit"] = s, "1000"
		body, err := a.get(ctx, base, path, params)
		if err != nil {
			return nil, nil, err
		}
		rows, err := list(body, "aggTrades")
		return rows, nil, err
	case strings.HasPrefix(k, "okx"):
		if pyval.Truthy(cursor) {
			params["after"] = pyval.Str(cursor)
		} else if end != nil {

			params["type"], params["after"] = "2", itoa(millis(*end)+1)
		}
		params["instId"], params["limit"] = s, "100"
		body, err := a.get(ctx, OKX, "/api/v5/market/history-trades", params)
		if err != nil {
			return nil, nil, err
		}
		data, err := a.result(body)
		if err != nil {
			return nil, nil, err
		}
		rows, err := list(data, "OKX trades")
		if err != nil || len(rows) == 0 {
			return rows, nil, err
		}
		last, err := object(rows[len(rows)-1], "OKX trade")
		if err != nil {
			return nil, nil, err
		}
		next, err := need(last, "tradeId")
		return rows, next, err
	case strings.HasPrefix(k, "bybit"):
		body, err := a.get(ctx, Bybit, "/v5/market/recent-trade", map[string]string{"category": a.category(), "symbol": s, "limit": "1000"})
		if err != nil {
			return nil, nil, err
		}
		data, err := a.result(body)
		if err != nil {
			return nil, nil, err
		}
		rows, err := list(data, "Bybit trades")
		return rows, nil, err
	case strings.HasPrefix(k, "coinbase"):
		if pyval.Truthy(cursor) {
			params["after"] = pyval.Str(cursor)
		}
		params["limit"] = "1000"
		body, err := a.get(ctx, Coinbase, "/products/"+s+"/trades", params)
		if err != nil {
			return nil, nil, err
		}
		rows, err := list(body, "Coinbase trades")
		if err != nil || len(rows) == 0 {
			return rows, nil, err
		}
		last, err := object(rows[len(rows)-1], "Coinbase trade")
		if err != nil {
			return nil, nil, err
		}
		next, err := need(last, "trade_id")
		return rows, next, err
	case strings.HasPrefix(k, "kraken"):
		if pyval.Truthy(cursor) {
			params["since"] = pyval.Str(cursor)
		} else if start != nil {
			params["since"] = itoa(int64(timestamp(*start) * 1_000_000_000))
		}
		params["pair"] = s
		body, err := a.get(ctx, Kraken, "/0/public/Trades", params)
		if err != nil {
			return nil, nil, err
		}
		result, err := a.result(body)
		if err != nil {
			return nil, nil, err
		}
		pair, err := pairValue(result)
		if err != nil {
			return nil, nil, err
		}
		rows, err := list(pair, "Kraken trades")
		if err != nil {
			return nil, nil, err
		}
		next, err := need(result.(map[string]any), "last")
		return rows, next, err
	}

	return nil, nil, ErrNoTradeHistory
}

func (a *Adapter) RecentTrades(ctx context.Context, limit int) ([]any, error) {
	s := a.Inst.Symbol
	k := a.key
	n := strconv.Itoa(limit)
	switch {
	case strings.HasPrefix(k, "binance"):
		base, path := Binance, "/api/v3/aggTrades"
		if !strings.HasSuffix(k, "spot") {
			base, path = BinanceUSDM, "/fapi/v1/aggTrades"
		}
		body, err := a.get(ctx, base, path, map[string]string{"symbol": s, "limit": n})
		if err != nil {
			return nil, err
		}
		return list(body, "aggTrades")
	case strings.HasPrefix(k, "okx"):
		body, err := a.get(ctx, OKX, "/api/v5/market/trades", map[string]string{"instId": s, "limit": n})
		if err != nil {
			return nil, err
		}
		data, err := a.result(body)
		if err != nil {
			return nil, err
		}
		return list(data, "OKX trades")
	case strings.HasPrefix(k, "bybit"):
		body, err := a.get(ctx, Bybit, "/v5/market/recent-trade", map[string]string{"category": a.category(), "symbol": s, "limit": n})
		if err != nil {
			return nil, err
		}
		data, err := a.result(body)
		if err != nil {
			return nil, err
		}
		return list(data, "Bybit trades")
	case strings.HasPrefix(k, "coinbase"):
		body, err := a.get(ctx, Coinbase, "/products/"+s+"/trades", map[string]string{"limit": n})
		if err != nil {
			return nil, err
		}
		return list(body, "Coinbase trades")
	case strings.HasPrefix(k, "kraken"):

		body, err := a.get(ctx, Kraken, "/0/public/Trades", map[string]string{"pair": s, "count": n})
		if err != nil {
			return nil, err
		}
		result, err := a.result(body)
		if err != nil {
			return nil, err
		}
		pair, err := pairValue(result)
		if err != nil {
			return nil, err
		}
		return list(pair, "Kraken trades")
	}
	return nil, ErrNoTradeHistory
}
