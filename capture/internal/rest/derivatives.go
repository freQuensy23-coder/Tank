package rest

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
)

type Derivatives struct {
	OI       []any
	Current  map[string]any
	Settled  []any
	Interval any
	Mark     any
}

func (a *Adapter) Derivatives(ctx context.Context) (*Derivatives, error) {
	s := a.Inst.Symbol
	switch a.key {
	case "binance.usdm":
		oi, err := a.get(ctx, BinanceUSDM, "/fapi/v1/openInterest", map[string]string{"symbol": s})
		if err != nil {
			return nil, err
		}
		history, err := a.get(ctx, BinanceUSDM, "/futures/data/openInterestHist", map[string]string{"symbol": s, "period": "5m", "limit": "2"})
		if err != nil {
			return nil, err
		}
		current, err := a.get(ctx, BinanceUSDM, "/fapi/v1/premiumIndex", map[string]string{"symbol": s})
		if err != nil {
			return nil, err
		}
		settled, err := a.get(ctx, BinanceUSDM, "/fapi/v1/fundingRate", map[string]string{"symbol": s, "limit": "1000"})
		if err != nil {
			return nil, err
		}
		info, err := a.get(ctx, BinanceUSDM, "/fapi/v1/fundingInfo", map[string]string{})
		if err != nil {
			return nil, err
		}
		points, err := list(history, "openInterestHist")
		if err != nil {
			return nil, err
		}
		cur, err := object(current, "premiumIndex")
		if err != nil {
			return nil, err
		}
		rows, err := list(settled, "fundingRate")
		if err != nil {
			return nil, err
		}
		infos, err := list(info, "fundingInfo")
		if err != nil {
			return nil, err
		}
		interval := any(int64(8))
		for _, r := range infos {
			if m := pyval.Map(r); m != nil && m["symbol"] == s {
				if interval, err = need(m, "fundingIntervalHours"); err != nil {
					return nil, err
				}
				break
			}
		}
		mark, err := need(cur, "markPrice")
		if err != nil {
			return nil, err
		}
		return &Derivatives{append([]any{oi}, points...), cur, rows, str(interval), mark}, nil
	case "okx.swap":
		body, err := a.get(ctx, OKX, "/api/v5/public/open-interest", map[string]string{"instType": "SWAP", "instId": s})
		if err != nil {
			return nil, err
		}
		oi, err := a.result(body)
		if err != nil {
			return nil, err
		}
		if body, err = a.get(ctx, OKX, "/api/v5/public/funding-rate", map[string]string{"instId": s}); err != nil {
			return nil, err
		}
		data, err := a.result(body)
		if err != nil {
			return nil, err
		}
		current, err := first(data, "OKX funding rate")
		if err != nil {
			return nil, err
		}
		if body, err = a.get(ctx, OKX, "/api/v5/public/funding-rate-history", map[string]string{"instId": s, "limit": "100"}); err != nil {
			return nil, err
		}
		settled, err := a.result(body)
		if err != nil {
			return nil, err
		}
		prev, following := current["prevFundingTime"], current["fundingTime"]
		if !pyval.Truthy(prev) || !pyval.Truthy(following) {
			return nil, pyval.Semantic("OKX funding interval timestamps absent")
		}
		p, err := pyval.Decimal(prev)
		if err != nil {
			return nil, err
		}
		f, err := pyval.Decimal(following)
		if err != nil {
			return nil, err
		}
		interval, err := pydec.Div(pydec.Sub(f, p, pydec.DefaultPrec), pydec.FromInt(3600000), pydec.DefaultPrec)
		if err != nil {
			return nil, err
		}
		oiRows, err := list(oi, "OKX open interest")
		if err != nil {
			return nil, err
		}
		settledRows, err := list(settled, "OKX funding history")
		if err != nil {
			return nil, err
		}

		return &Derivatives{oiRows, current, settledRows, interval.String(), nil}, nil
	case "bybit.linear":
		body, err := a.get(ctx, Bybit, "/v5/market/open-interest", map[string]string{
			"category": "linear", "symbol": s, "intervalTime": "5min", "limit": "200",
		})
		if err != nil {
			return nil, err
		}
		oi, err := a.result(body)
		if err != nil {
			return nil, err
		}
		current, err := a.Ticker(ctx)
		if err != nil {
			return nil, err
		}
		if body, err = a.get(ctx, Bybit, "/v5/market/funding/history", map[string]string{"category": "linear", "symbol": s, "limit": "200"}); err != nil {
			return nil, err
		}
		settled, err := a.result(body)
		if err != nil {
			return nil, err
		}
		interval := current["fundingIntervalHour"]
		if !pyval.Truthy(interval) {
			interval = a.Inst.FundingIntervalH
		}
		if interval == nil {
			return nil, pyval.Semantic("Bybit funding interval absent")
		}
		mark, err := need(current, "markPrice")
		if err != nil {
			return nil, err
		}
		oiRows, err := list(oi, "Bybit open interest")
		if err != nil {
			return nil, err
		}
		settledRows, err := list(settled, "Bybit funding history")
		if err != nil {
			return nil, err
		}
		return &Derivatives{oiRows, current, settledRows, str(interval), mark}, nil
	case "hyperliquid.perp":
		current, err := a.Ticker(ctx)
		if err != nil {
			return nil, err
		}
		hour := int64(timestamp(a.now())) / 3600
		settled, err := a.info(ctx, map[string]any{"type": "fundingHistory", "coin": s, "startTime": (hour - 7*24) * 3600000})
		if err != nil {
			return nil, err
		}
		rows, err := list(settled, "fundingHistory")
		if err != nil {
			return nil, err
		}
		mark, err := need(current, "markPx")
		if err != nil {
			return nil, err
		}
		return &Derivatives{[]any{current}, current, rows, "1", mark}, nil
	}
	return &Derivatives{OI: []any{}, Settled: []any{}}, nil
}

func (a *Adapter) OIHistory(ctx context.Context, start, end time.Time, cursor string) ([]any, string, error) {
	if a.key != "bybit.linear" {
		return nil, "", pyval.Semantic("NO_LISTED_OI_HISTORY")
	}
	params := map[string]string{"startTime": itoa(millis(start)), "endTime": itoa(millis(end))}
	if cursor != "" {
		params["cursor"] = cursor
	}
	params["category"], params["symbol"], params["intervalTime"], params["limit"] = "linear", a.Inst.Symbol, "5min", "200"
	body, err := a.get(ctx, Bybit, "/v5/market/open-interest", params)
	if err != nil {
		return nil, "", err
	}
	data, err := a.result(body)
	if err != nil {
		return nil, "", err
	}
	rows, err := list(data, "Bybit open interest")
	if err != nil {
		return nil, "", err
	}
	next := pyval.Map(pyval.Map(body)["result"])["nextPageCursor"]
	if !pyval.Truthy(next) {
		return rows, "", nil
	}
	return rows, pyval.Str(next), nil
}
