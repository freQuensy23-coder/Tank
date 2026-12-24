package budget

import (
	"os"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/configtree"
)

type providerLimit struct {
	documented, ours, window float64
}

func yamlNumber(t *testing.T, row map[string]any, name string) float64 {
	t.Helper()
	switch value := row[name].(type) {
	case nil:
		return 0
	case int:
		return float64(value)
	case float64:
		return value
	default:
		t.Fatalf("%s is %T", name, value)
		return 0
	}
}

func documentedLimits(t *testing.T) map[string]providerLimit {
	t.Helper()
	data, err := os.ReadFile("../../config/api_limits.yaml")
	if err != nil {
		t.Fatal(err)
	}
	document, err := configtree.SafeLoad(data)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]providerLimit{}
	for _, entry := range document.(map[string]any)["limits"].([]any) {
		row := entry.(map[string]any)
		name := row["provider"].(string)
		for documented, scale := range map[string]struct {
			ours   string
			window float64
		}{
			"documented_requests_per_s":   {"tank_max_requests_per_s", 1},
			"documented_weight_per_min":   {"tank_max_weight_per_min", 60},
			"documented_requests_per_day": {"tank_max_requests_per_day", 86400},
			"documented_requests":         {"tank_request_budget", yamlNumber(t, row, "period_s")},
		} {
			if limit := yamlNumber(t, row, documented); limit > 0 {
				key := name
				if scale.window == 86400 {
					key += ":day"
				}
				out[key] = providerLimit{limit, yamlNumber(t, row, scale.ours), scale.window}
			}
		}
		endpoints, _ := row["endpoint_limits"].([]any)
		for _, endpoint := range endpoints {
			e := endpoint.(map[string]any)
			out[name+":"+e["path"].(string)] = providerLimit{
				yamlNumber(t, e, "documented_requests"), yamlNumber(t, e, "tank_request_budget"), yamlNumber(t, e, "period_s"),
			}
		}
	}
	return out
}

func TestConfiguredBudgetsStayWithinHalfOfTheDocumentedLimits(t *testing.T) {
	limits := documentedLimits(t)
	for _, name := range []string{"sec.gov", "binance.spot", "binance.usdm", "bybit", "hyperliquid", "etherscan", "etherscan:day"} {
		if _, ok := limits[name]; !ok {
			t.Errorf("%s has no documented limit", name)
		}
	}
	for name, limit := range limits {
		if limit.ours <= 0 || limit.ours > limit.documented/2 {
			t.Errorf("%s: %v of %v requests per %v s", name, limit.ours, limit.documented, limit.window)
		}
	}
}

func TestBucketsUseTheConfiguredBudgets(t *testing.T) {
	limits := documentedLimits(t)
	same := func(name string, bucket Bucket) {
		t.Helper()
		limit, ok := limits[name]
		if !ok || limit.ours != bucket.Capacity || limit.window != bucket.WindowS {
			t.Errorf("%s: bucket %+v, configured %+v", name, bucket, limit)
		}
	}
	first := func(host, path string, payload map[string]any) Bucket {
		t.Helper()
		buckets, err := Constraints(host, path, map[string]string{"instId": "X", "instType": "SPOT"}, payload)
		if err != nil || len(buckets) != 1 {
			t.Fatalf("%s%s: %v %v", host, path, buckets, err)
		}
		return buckets[0]
	}
	same("binance.spot", first("api.binance.com", "/api/v3/klines", nil))
	same("binance.usdm", first("fapi.binance.com", "/fapi/v1/klines", nil))
	same("bybit", first("api.bybit.com", "/v5/market/kline", nil))
	same("hyperliquid", first("api.hyperliquid.xyz", "/info", map[string]any{"type": "meta"}))
	for path := range okxCaps {
		same("okx:"+path, first("www.okx.com", path, nil))
	}
}
