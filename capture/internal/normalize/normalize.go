package normalize

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pyjson"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
)

const P = pydec.Precise

var (
	minute = time.Minute
	pyStr  = pyval.Str
	pyDec  = pyval.Decimal
	errSem = pyval.Semantic
	isTrue = pyval.Truthy
	keyOf  = pyval.Need
	getOr  = pyval.GetOr
	asMap  = pyval.Map
	asList = pyval.List
)

func none(s string) any {
	if s == "" {
		return nil
	}
	return s
}

type Trade struct {
	InstrumentID      string
	TokenID           string
	Venue             string
	VenueSymbol       any
	MarketType        string
	TradeID           string
	TS                time.Time
	TSPrec            string
	Received          pytime.Timestamp
	Side              string
	Qty               pydec.Dec
	Price             pydec.Dec
	QuoteNotional     pydec.Dec
	NotionalUSD       *pydec.Dec
	QuoteAsset        string
	MetricKey         string
	TradeAggregation  string
	RawFirstID        any
	RawLastID         any
	Sequence          any
	SequenceSemantics string
	CaptureSource     string
	SourcePayload     any
}

func (t *Trade) TSISO() string { return pytime.ISO(t.TS) }

func (t *Trade) Record() map[string]any {
	var usd any
	usdReason := any("QUOTE_USD_RATE_UNAVAILABLE")
	if t.NotionalUSD != nil {
		usd, usdReason = t.NotionalUSD.String(), nil
	}
	r := map[string]any{
		"instrument_id":       t.InstrumentID,
		"token_id":            t.TokenID,
		"venue":               t.Venue,
		"venue_symbol":        t.VenueSymbol,
		"market_type":         t.MarketType,
		"trade_id":            t.TradeID,
		"source_payload_json": pyjson.Canonical(t.SourcePayload),
		"side":                t.Side,
		"qty_native":          t.Qty.String(),
		"price":               t.Price.String(),
		"quote_notional":      t.QuoteNotional.String(),
		"notional_usd":        usd,
		"quote_asset":         t.QuoteAsset,
		"usd_reason":          usdReason,
		"metric_key":          t.MetricKey,
		"trade_aggregation":   t.TradeAggregation,
		"raw_first_id":        jsonable(t.RawFirstID),
		"raw_last_id":         jsonable(t.RawLastID),
		"sequence":            jsonable(t.Sequence),
		"sequence_semantics":  t.SequenceSemantics,
		"capture_source":      t.CaptureSource,
	}
	for k, v := range pytime.Fields("ts", pytime.ISO(t.TS), t.TSPrec) {
		r[k] = v
	}
	t.Received.Into(r, "received_ts")
	return r
}

func jsonable(v any) any {
	if n, ok := v.(json.Number); ok {
		if pyval.IsInt(n) {
			i, err := n.Int64()
			if err == nil {
				return i
			}
		}
		return pyStr(n)
	}
	return v
}

var TradeAggregations = map[string]string{
	"binance": "PER_TAKER_ORDER_SAME_PRICE",
	"okx":     "PER_TAKER_ORDER_SAME_PRICE",
}

func NormalizeTrade(inst *venue.Instrument, raw any, received time.Time, source string, fx *FX) (*Trade, error) {
	key := inst.Key()
	venueName := strings.SplitN(key, ".", 2)[0]
	aggregation := "PER_FILL"
	var side string
	var qtyRaw, priceRaw, tsRaw, tid any
	var qty pydec.Dec
	qtyDone := false
	m := asMap(raw)
	need := func(k string) (any, error) {
		if m == nil {
			return nil, fmt.Errorf("trade frame is not an object")
		}
		return keyOf(m, k)
	}
	var err error
	switch venueName {
	case "binance":
		mv, e := need("m")
		if e != nil {
			return nil, e
		}
		maker, isBool := mv.(bool)
		if !isBool {
			return nil, errSem("buyer-is-maker must be boolean")
		}
		side = "BUY"
		if maker {
			side = "SELL"
		}
		if qtyRaw, err = need("q"); err == nil {
			if priceRaw, err = need("p"); err == nil {
				if tsRaw, err = need("T"); err == nil {
					tid, err = need("a")
				}
			}
		}
		aggregation = "PER_TAKER_ORDER_SAME_PRICE"
	case "coinbase":
		s, e := need("side")
		if e != nil {
			return nil, e
		}
		if s != "buy" && s != "sell" {
			return nil, errSem("unknown Coinbase maker side")
		}
		side = "SELL"
		if s == "sell" {
			side = "BUY"
		}
		if qtyRaw, err = need("size"); err == nil {
			if priceRaw, err = need("price"); err == nil {
				if tsRaw, err = need("time"); err == nil {
					tid, err = need("trade_id")
				}
			}
		}
	case "okx":
		s, e := need("side")
		if e != nil {
			return nil, e
		}
		if s != "buy" && s != "sell" {
			return nil, errSem("unknown OKX taker side")
		}
		side = strings.ToUpper(s.(string))
		if qtyRaw, err = need("sz"); err == nil {
			if priceRaw, err = need("px"); err == nil {
				if tsRaw, err = need("ts"); err == nil {
					tid, err = need("tradeId")
				}
			}
		}
		if err == nil && key == "okx.swap" {
			if inst.ContractMultiplier == nil {
				return nil, errSem("OKX ctVal base multiplier unverified")
			}
			q, e1 := pyDec(qtyRaw)
			cm, e2 := pyDec(inst.ContractMultiplier)
			if e1 != nil {
				return nil, e1
			}
			if e2 != nil {
				return nil, e2
			}
			qty, qtyDone = pydec.Mul(q, cm, P), true
		}
		aggregation = "PER_TAKER_ORDER_SAME_PRICE"
	case "bybit":
		if m == nil {
			return nil, fmt.Errorf("trade frame is not an object")
		}
		s := getOr(m, "S", m["side"])
		if s != "Buy" && s != "Sell" {
			return nil, errSem("unknown Bybit taker side")
		}
		side = strings.ToUpper(s.(string))
		qtyRaw = getOr(m, "v", m["size"])
		priceRaw = getOr(m, "p", m["price"])
		tsRaw = getOr(m, "T", m["time"])
		tid = getOr(m, "i", m["execId"])
	case "kraken":
		var s any
		if row := asList(raw); row != nil {
			if len(row) < 7 {
				return nil, errSem("Kraken trade ID absent")
			}
			priceRaw, qtyRaw, tsRaw, s, tid = row[0], row[1], row[2], row[3], row[6]
		} else {
			if priceRaw, err = need("price"); err == nil {
				if qtyRaw, err = need("qty"); err == nil {
					if tsRaw, err = need("timestamp"); err == nil {
						if s, err = need("side"); err == nil {
							tid, err = need("trade_id")
						}
					}
				}
			}
			if err != nil {
				return nil, err
			}
		}
		switch s {
		case "buy", "b":
			side = "BUY"
		case "sell", "s":
			side = "SELL"
		default:
			return nil, errSem("unknown Kraken taker side")
		}
	case "hyperliquid":
		s, e := need("side")
		if e != nil {
			return nil, e
		}
		if s != "B" && s != "A" {
			return nil, errSem("unknown Hyperliquid side")
		}
		side = "SELL"
		if s == "B" {
			side = "BUY"
		}
		if qtyRaw, err = need("sz"); err == nil {
			if priceRaw, err = need("px"); err == nil {
				if tsRaw, err = need("time"); err == nil {
					tid, err = need("tid")
				}
			}
		}
	default:
		return nil, errSem("unsupported venue %s", venueName)
	}
	if err != nil {
		return nil, err
	}
	if tid == nil {
		return nil, errSem("missing trade ID")
	}
	if !qtyDone {
		if qty, err = pyDec(qtyRaw); err != nil {
			return nil, err
		}
	}
	price, err := pyDec(priceRaw)
	if err != nil {
		return nil, err
	}
	if qty.Sign() <= 0 || price.Sign() <= 0 {
		return nil, errSem("nonpositive trade")
	}
	ts, err := pytime.Parse(tsRaw)
	if err != nil {
		return nil, err
	}
	t := &Trade{
		InstrumentID:     inst.ID,
		TokenID:          inst.TokenID,
		Venue:            venueName,
		VenueSymbol:      inst.Symbol,
		MarketType:       inst.MarketType,
		TradeID:          pyStr(tid),
		TS:               ts,
		TSPrec:           pytime.Exact,
		Received:         pytime.CollectionClock(received),
		Side:             side,
		Qty:              qty,
		Price:            price,
		QuoteNotional:    pydec.Mul(qty, price, P),
		QuoteAsset:       inst.Quote(),
		TradeAggregation: aggregation,
		CaptureSource:    source,
		SourcePayload:    raw,
	}
	if rate, _, ok := fx.Rate(inst, ts); ok {
		r, err := pyDec(rate)
		if err != nil {
			return nil, err
		}
		usd := pydec.Mul(pydec.Mul(qty, price, P), r, P)
		t.NotionalUSD = &usd
	}
	switch venueName {
	case "binance":
		t.MetricKey = key + ".aggTrade"
	case "okx", "hyperliquid":
		t.MetricKey = key + ".trades"
	case "coinbase":
		if source == "REST" {
			t.MetricKey = key + ".trades"
		} else {
			t.MetricKey = key + ".matches"
		}
	case "bybit":
		t.MetricKey = key + ".publicTrade"
	default:
		t.MetricKey = key + ".trade"
	}
	if m != nil {
		t.RawFirstID, t.RawLastID = m["f"], m["l"]
		t.Sequence = getOr(m, "seq", getOr(m, "seqId", m["_stream_sequence"]))
	}
	t.SequenceSemantics = "N_A"
	if venueName == "okx" || venueName == "bybit" {
		t.SequenceSemantics = "MONOTONIC"
	}
	return t, nil
}
