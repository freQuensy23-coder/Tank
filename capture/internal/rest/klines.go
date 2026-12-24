package rest

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
)

func (a *Adapter) Klines(ctx context.Context, start, end *time.Time) ([]any, error) {
	s := a.Inst.Symbol
	k := a.key
	params := map[string]string{}
	var body any
	var err error
	switch {
	case strings.HasPrefix(k, "binance"):
		base, path := Binance, "/api/v3/klines"
		if !strings.HasSuffix(k, "spot") {
			base, path = BinanceUSDM, "/fapi/v1/klines"
		}
		if start != nil {
			params["startTime"] = itoa(millis(*start))
		}
		if end != nil {
			params["endTime"] = itoa(millis(*end))
		}
		params["symbol"], params["interval"], params["limit"] = s, "1m", "3"
		if start != nil {
			params["limit"] = "1000"
		}
		body, err = a.get(ctx, base, path, params)
	case strings.HasPrefix(k, "okx"):
		if end != nil {
			params["after"] = itoa(millis(*end))
		}
		if start != nil {
			params["before"] = itoa(millis(*start))
		}
		path := "/api/v5/market/candles"
		params["instId"], params["bar"], params["limit"] = s, "1m", "3"
		if start != nil {
			path, params["limit"] = "/api/v5/market/history-candles", "300"
		}
		if body, err = a.get(ctx, OKX, path, params); err == nil {
			body, err = a.result(body)
		}
	case strings.HasPrefix(k, "bybit"):
		if start != nil {
			params["start"] = itoa(millis(*start))
		}
		if end != nil {
			params["end"] = itoa(millis(*end))
		}
		params["category"], params["symbol"], params["interval"], params["limit"] = a.category(), s, "1", "3"
		if start != nil {
			params["limit"] = "1000"
		}
		if body, err = a.get(ctx, Bybit, "/v5/market/kline", params); err == nil {
			body, err = a.result(body)
		}
	case strings.HasPrefix(k, "coinbase"):
		from := a.now().Add(-3 * time.Minute)
		if start != nil {
			from = *start
		}
		params["start"] = pytime.ISO(from)
		if end != nil {
			params["end"] = pytime.ISO(*end)
		}
		params["granularity"] = "60"
		body, err = a.get(ctx, Coinbase, "/products/"+s+"/candles", params)
	case strings.HasPrefix(k, "kraken"):
		from := a.now().Add(-3 * time.Minute)
		if start != nil {
			from = *start
		}
		params["since"] = itoa(int64(timestamp(from)))
		params["pair"], params["interval"] = s, "1"
		if body, err = a.get(ctx, Kraken, "/0/public/OHLC", params); err == nil {
			if body, err = a.result(body); err == nil {
				body, err = pairValue(body)
			}
		}
	default:
		from := a.now().Add(-3 * time.Minute)
		if start != nil {
			from = *start
		}
		to := a.now()
		if end != nil {
			to = *end
		}
		body, err = a.info(ctx, map[string]any{
			"type": "candleSnapshot",
			"req":  map[string]any{"coin": s, "interval": "1m", "startTime": millis(from), "endTime": millis(to)},
		})
	}
	if err != nil {
		return nil, err
	}
	return list(body, "klines response")
}

func (a *Adapter) Ticker(ctx context.Context) (map[string]any, error) {
	s := a.Inst.Symbol
	k := a.key
	switch {
	case strings.HasPrefix(k, "binance"):
		base, path := Binance, "/api/v3/ticker/24hr"
		if !strings.HasSuffix(k, "spot") {
			base, path = BinanceUSDM, "/fapi/v1/ticker/24hr"
		}
		body, err := a.get(ctx, base, path, map[string]string{"symbol": s})
		if err != nil {
			return nil, err
		}
		return object(body, "ticker")
	case strings.HasPrefix(k, "okx"):
		body, err := a.get(ctx, OKX, "/api/v5/market/ticker", map[string]string{"instId": s})
		if err != nil {
			return nil, err
		}
		data, err := a.result(body)
		if err != nil {
			return nil, err
		}
		return first(data, "OKX ticker")
	case strings.HasPrefix(k, "bybit"):
		body, err := a.get(ctx, Bybit, "/v5/market/tickers", map[string]string{"category": a.category(), "symbol": s})
		if err != nil {
			return nil, err
		}
		data, err := a.result(body)
		if err != nil {
			return nil, err
		}
		return first(data, "Bybit ticker")
	case strings.HasPrefix(k, "coinbase"):
		body, err := a.get(ctx, Coinbase, "/products/"+s+"/stats", map[string]string{})
		if err != nil {
			return nil, err
		}
		return object(body, "ticker")
	case strings.HasPrefix(k, "kraken"):
		body, err := a.get(ctx, Kraken, "/0/public/Ticker", map[string]string{"pair": s})
		if err != nil {
			return nil, err
		}
		result, err := a.result(body)
		if err != nil {
			return nil, err
		}
		m, err := object(result, "Kraken ticker")
		if err != nil {
			return nil, err
		}
		keys := sortedKeys(m)
		if len(keys) == 0 {
			return nil, fmt.Errorf("StopIteration")
		}
		return object(m[keys[0]], "Kraken ticker")
	}
	meta, contexts, err := a.metaAndContexts(ctx)
	if err != nil {
		return nil, err
	}
	universe, err := list(meta["universe"], "Hyperliquid universe")
	if err != nil {
		return nil, err
	}
	for i, x := range universe {
		if pyval.Map(x)["name"] == s {
			if i >= len(contexts) {
				return nil, fmt.Errorf("IndexError: list index out of range")
			}
			return object(contexts[i], "Hyperliquid context")
		}
	}
	return nil, fmt.Errorf("coroutine raised StopIteration")
}
