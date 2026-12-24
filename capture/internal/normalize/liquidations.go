package normalize

import (
	"fmt"

	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
)

func LiquidationRecord(inst *venue.Instrument, raw map[string]any) (marketdata.Liquidation, error) {
	var none marketdata.Liquidation
	key := inst.Key()
	var side string
	var qtyRaw, priceRaw, ts any
	var err error
	complete := false
	switch key {
	case "binance.usdm":
		x := raw
		if o, ok := raw["o"]; ok {
			x = asMap(o)
			if x == nil {
				return none, fmt.Errorf("liquidation order is not an object")
			}
		}
		switch x["S"] {
		case "SELL":
			side = LongLiquidation
		case "BUY":
			side = ShortLiquidation
		default:
			return none, errSem("unknown Binance liquidation order side")
		}
		if isTrue(x["z"]) {
			qtyRaw = x["z"]
		} else if qtyRaw, err = keyOf(x, "q"); err != nil {
			return none, err
		}
		if priceRaw, err = keyOf(x, "ap"); err != nil {
			return none, err
		}
		if ts, err = keyOf(x, "T"); err != nil {
			return none, err
		}
	case "bybit.linear":
		switch raw["S"] {
		case "Buy":
			side = LongLiquidation
		case "Sell":
			side = ShortLiquidation
		default:
			return none, errSem("unknown Bybit liquidated position side")
		}
		if qtyRaw, err = keyOf(raw, "v"); err != nil {
			return none, err
		}
		if priceRaw, err = keyOf(raw, "p"); err != nil {
			return none, err
		}
		if ts, err = keyOf(raw, "T"); err != nil {
			return none, err
		}
		complete = true
	case "okx.swap":
		pos, err := keyOf(raw, "posSide")
		if err != nil {
			return none, err
		}
		switch pos {
		case "long":
			side = LongLiquidation
		case "short":
			side = ShortLiquidation
		default:
			return none, errSem("OKX liquidation position side absent")
		}
		if inst.ContractMultiplier == nil {
			return none, errSem("OKX multiplier absent")
		}
		size, err := keyOf(raw, "sz")
		if err != nil {
			return none, err
		}
		contracts, err := pyDec(size)
		if err != nil {
			return none, err
		}
		multiplier, err := pyDec(inst.ContractMultiplier)
		if err != nil {
			return none, err
		}
		qtyRaw = pydec.Mul(contracts, multiplier, P)
		if priceRaw, err = keyOf(raw, "bkPx"); err != nil {
			return none, err
		}
		if ts, err = keyOf(raw, "ts"); err != nil {
			return none, err
		}
	default:
		return none, errSem("liquidations unsupported")
	}
	qty, err := pyDec(qtyRaw)
	if err != nil {
		return none, err
	}
	price, err := pyDec(priceRaw)
	if err != nil {
		return none, err
	}
	if qty.Sign() < 0 || price.Sign() <= 0 {
		return none, errSem("invalid liquidation quantity/price")
	}
	at, err := pytime.Parse(ts)
	if err != nil {
		return none, err
	}
	rate, err := USDRate(inst)
	if err != nil {
		return none, err
	}
	row := marketdata.Liquidation{
		Instrument: Identity(inst), TS: at, Side: side, QtyNative: qty, Price: &price, CompleteFeed: complete,
	}
	if rate != nil {
		usd := pydec.Mul(pydec.Mul(qty, price, P), *rate, P)
		row.NotionalUSD = &usd
	}
	return Repeated(row, 1), nil
}

func Repeated(row marketdata.Liquidation, nth int) marketdata.Liquidation {
	row.EventHash = marketdata.EventHash(row.InstrumentID, row.TS, row.Side, row.Price, row.QtyNative, nth)
	return row
}
