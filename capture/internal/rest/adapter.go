package rest

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
)

const (
	Binance     = "https://api.binance.com"
	BinanceUSDM = "https://fapi.binance.com"
	OKX         = "https://www.okx.com"
	Bybit       = "https://api.bybit.com"
	Coinbase    = "https://api.exchange.coinbase.com"
	Kraken      = "https://api.kraken.com"
	Hyperliquid = "https://api.hyperliquid.xyz/info"
)

var ErrNoTradeHistory error = &pyval.SemanticError{Msg: "NO_LISTED_TRADE_BACKFILL"}

type Adapter struct {
	Inst     *venue.Instrument
	Client   *Client
	Priority int
	key      string
}

func NewAdapter(inst *venue.Instrument, c *Client, priority int) *Adapter {
	return &Adapter{Inst: inst, Client: c, Priority: priority, key: inst.Key()}
}

func (a *Adapter) now() time.Time { return a.Client.clock.Now().UTC().Truncate(time.Microsecond) }

func (a *Adapter) get(ctx context.Context, base, path string, params map[string]string) (any, error) {
	if strings.HasPrefix(a.key, "kraken") {
		if pair, ok := params["pair"]; ok {
			params["pair"] = strings.ReplaceAll(pair, "/", "")
		}
	}
	return a.Client.Do(ctx, "GET", base+path, params, nil, a.Priority)
}

func (a *Adapter) info(ctx context.Context, payload map[string]any) (any, error) {
	return a.Client.Do(ctx, "POST", Hyperliquid, nil, payload, a.Priority)
}

func (a *Adapter) result(body any) (any, error) {
	switch {
	case strings.HasPrefix(a.key, "okx"):
		m, ok := body.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("OKX response is not an object")
		}
		if pyval.Str(m["code"]) != "0" {
			return nil, pyval.Semantic("OKX response error %s", pyval.Str(m["msg"]))
		}
		return need(m, "data")
	case strings.HasPrefix(a.key, "bybit"):
		m, ok := body.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("Bybit response is not an object")
		}
		if !isZero(m["retCode"]) {
			return nil, pyval.Semantic("Bybit response error %s", pyval.Str(m["retMsg"]))
		}
		result, err := need(m, "result")
		if err != nil {
			return nil, err
		}
		r, ok := result.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("Bybit result is not an object")
		}
		return need(r, "list")
	case strings.HasPrefix(a.key, "kraken"):
		m, ok := body.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("Kraken response is not an object")
		}
		if pyval.Truthy(m["error"]) {
			return nil, pyval.Semantic("Kraken response error %s", repr(m["error"]))
		}
		return need(m, "result")
	}
	return body, nil
}

func isZero(v any) bool {
	switch x := v.(type) {
	case json.Number:
		d, err := pydec.Parse(string(x))
		return err == nil && d.IsZero()
	case bool:
		return !x
	case int:
		return x == 0
	case int64:
		return x == 0
	}
	return false
}

func need(m map[string]any, key string) (any, error) {
	v, ok := m[key]
	if !ok {
		return nil, fmt.Errorf("KeyError: '%s'", key)
	}
	return v, nil
}

func list(v any, what string) ([]any, error) {
	l, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%s is not a list", what)
	}
	return l, nil
}

func object(v any, what string) (map[string]any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s is not an object", what)
	}
	return m, nil
}

func first(v any, what string) (map[string]any, error) {
	l, err := list(v, what)
	if err != nil {
		return nil, err
	}
	if len(l) == 0 {
		return nil, fmt.Errorf("IndexError: list index out of range")
	}
	return object(l[0], what)
}

func pairValue(v any) (any, error) {
	m, err := object(v, "Kraken result")
	if err != nil {
		return nil, err
	}
	for _, key := range sortedKeys(m) {
		if key != "last" {
			return m[key], nil
		}
	}
	return nil, fmt.Errorf("Kraken result holds no pair")
}

func timestamp(t time.Time) float64 { return float64(t.UTC().UnixMicro()) / 1e6 }

func millis(t time.Time) int64 { return int64(timestamp(t) * 1000) }

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

func (a *Adapter) category() string { return strings.SplitN(a.key, ".", 2)[1] }

func (a *Adapter) Discover(ctx context.Context) (map[string]any, error) {
	s := a.Inst.Symbol
	switch a.key {
	case "okx.swap":
		body, err := a.get(ctx, OKX, "/api/v5/public/instruments", map[string]string{"instType": "SWAP", "instId": s})
		if err != nil {
			return nil, err
		}
		data, err := a.result(body)
		if err != nil {
			return nil, err
		}
		r, err := first(data, "OKX instruments")
		if err != nil {
			return nil, err
		}
		fields := map[string]any{}
		for _, name := range []string{"ctValCcy", "ctVal", "tickSz", "lotSz", "state"} {
			if fields[name], err = need(r, name); err != nil {
				return nil, err
			}
		}
		if !pyval.Equal(fields["ctValCcy"], strings.Split(s, "-")[0]) {
			return nil, pyval.Semantic("OKX contract value currency not base")
		}
		value, err := pyval.Decimal(fields["ctVal"])
		if err != nil {
			return nil, err
		}
		mult := r["ctMult"]
		if !pyval.Truthy(mult) {
			mult = "1"
		}
		multiplier, err := pyval.Decimal(mult)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"tick_size":           fields["tickSz"],
			"lot_size":            fields["lotSz"],
			"active":              pyval.Equal(fields["state"], "live"),
			"metadata_status":     "LIVE_VERIFIED",
			"contract_multiplier": pydec.Mul(value, multiplier, pydec.DefaultPrec).String(),
		}, nil
	case "hyperliquid.perp":
		meta, _, err := a.metaAndContexts(ctx)
		if err != nil {
			return nil, err
		}
		universe, err := list(meta["universe"], "Hyperliquid universe")
		if err != nil {
			return nil, err
		}
		for _, x := range universe {
			r, err := object(x, "Hyperliquid asset")
			if err != nil {
				return nil, err
			}
			if r["name"] != s {
				continue
			}
			decimals, err := pyval.Int(r["szDecimals"])
			if err != nil {
				return nil, err
			}
			delisted := pyval.Truthy(pyval.GetOr(r, "isDelisted", false))
			return map[string]any{
				"lot_size":            lotSize(decimals),
				"contract_multiplier": "1",
				"funding_interval_h":  "1",
				"active":              !delisted,
				"metadata_status":     "LIVE_VERIFIED",
				"tick_size":           nil,
				"tick_size_reason":    "SIGNIFICANT_FIGURES_AND_SIZE_DEPENDENT",
			}, nil
		}
		return nil, fmt.Errorf("coroutine raised StopIteration")
	}

	return map[string]any{"contract_multiplier": "1", "metadata_status": "SEMANTICS_REGISTRY"}, nil
}

func lotSize(decimals int64) string {
	if decimals <= 0 {
		return itoa(int64(math.Pow(10, float64(-decimals))))
	}
	f, _ := strconv.ParseFloat("1e-"+itoa(decimals), 64)
	return floatRepr(f)
}

func (a *Adapter) metaAndContexts(ctx context.Context) (map[string]any, []any, error) {
	body, err := a.info(ctx, map[string]any{"type": "metaAndAssetCtxs"})
	if err != nil {
		return nil, nil, err
	}
	pair, err := list(body, "metaAndAssetCtxs")
	if err != nil || len(pair) != 2 {
		return nil, nil, fmt.Errorf("metaAndAssetCtxs is not [meta, contexts]")
	}
	meta, err := object(pair[0], "Hyperliquid meta")
	if err != nil {
		return nil, nil, err
	}
	contexts, err := list(pair[1], "Hyperliquid contexts")
	if err != nil {
		return nil, nil, err
	}
	return meta, contexts, nil
}
