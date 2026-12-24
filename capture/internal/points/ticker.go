package points

import (
	"strings"

	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
)

func tickerVolumes(key string, raw map[string]any) (native, quote any, err error) {
	switch {
	case key == "okx.swap":
		return raw["volCcy24h"], nil, nil
	case strings.HasPrefix(key, "binance"):
		return raw["volume"], raw["quoteVolume"], nil
	case strings.HasPrefix(key, "okx"):
		return raw["vol24h"], raw["volCcy24h"], nil
	case strings.HasPrefix(key, "bybit"):
		return raw["volume24h"], raw["turnover24h"], nil
	case strings.HasPrefix(key, "coinbase"):
		return raw["volume"], nil, nil
	case strings.HasPrefix(key, "kraken"):
		volumes, closes := pyval.List(raw["v"]), pyval.List(raw["c"])
		if len(volumes) < 2 || len(closes) < 1 {
			return nil, nil, pyval.Semantic("Kraken ticker without v/c")
		}
		return volumes[1], nil, nil
	}
	return raw["dayBaseVlm"], raw["dayNtlVlm"], nil
}

func tickerPath(key string) string {
	switch {
	case key == "hyperliquid.perp":
		return key + ".metaAndAssetCtxs"
	case strings.HasPrefix(key, "bybit"):
		return key + ".tickers"
	}
	return key + ".ticker"
}

func (p *Points) Ticker(inst *venue.Instrument, raw map[string]any) error {
	received := pyval.GetOr(raw, "_capture_observed_at", p.now())
	key := inst.Key()
	native, quote, err := tickerVolumes(key, raw)
	if err != nil {
		return err
	}
	var usd *pydec.Dec
	if quote != nil && inst.QuoteUSDRate != nil {
		amount, err := pyval.Decimal(quote)
		if err != nil {
			return err
		}
		rate, err := pyval.Decimal(inst.QuoteUSDRate)
		if err != nil {
			return err
		}
		value := pydec.Mul(amount, rate, pydec.DefaultPrec)
		usd = &value
	}
	clocked := raw["ts"] != nil || raw["closeTime"] != nil
	at, err := pytime.Parse(pyval.GetOr(raw, "ts", pyval.GetOr(raw, "closeTime", received)))
	if err != nil {
		return err
	}
	var rows []marketdata.Row
	if native != nil {
		volume, err := pyval.Decimal(native)
		if err != nil {
			return err
		}
		rows = append(rows, marketdata.Reading{
			Instrument: normalize.Identity(inst), Metric: marketdata.Volume24h, TS: at,
			Source: normalize.Source(tickerPath(key), false, !clocked), Value: volume, ValueUSD: usd,
		})
	}
	if mark := pyval.GetOr(raw, "markPrice", raw["markPx"]); mark != nil {
		found, err := readPrice(mark, received, true)
		if err != nil {
			return err
		}
		rows = append(rows, marketdata.Reading{
			Instrument: normalize.Identity(inst), Metric: marketdata.Mark, TS: found.at,
			Source: normalize.Source(tickerPath(key), false, true), Value: found.price,
		})
	}
	for _, row := range rows {
		p.Put(row)
	}
	return nil
}
