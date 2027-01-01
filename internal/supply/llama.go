package supply

import (
	"cmp"
	"context"
	"maps"
	"net/url"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	unlocksURL     = "https://defillama-datasets.llama.fi/emissions/"
	stablecoinsURL = "https://stablecoins.llama.fi/stablecoincharts/"
	feesURL        = "https://api.llama.fi/summary/fees/"
)

var (
	llamaChains          = map[string]string{"BNB Chain": "BSC"}
	noStablecoinDatasets = map[string]bool{"Bitcoin": true}
	feeMetrics           = []string{"dailyFees", "dailyRevenue", "dailyHoldersRevenue"}
)

func (r *Reader) readUnlocks(ctx context.Context, token record.Record) error {
	slug := record.Str(token, "unlock_slug")
	if slug == "" {
		return r.record(ctx, token, rows.SupplyUnlocks, "", "NO_PUBLISHED_DATASET", nil)
	}
	raw, err := r.web.get(ctx, unlocksURL+slug, nil, nil)
	if err != nil {
		return err
	}
	schedule, err := unlockSchedule(raw)
	if err != nil {
		return err
	}
	return r.record(ctx, token, rows.SupplyUnlocks, "", "", record.Record{
		"unlocks": schedule, "inference_limits": []any{"POTENTIAL_SUPPLY_IS_NOT_A_SALE"},
	})
}

func unlockSchedule(raw any) ([]any, error) {
	payload, err := object(raw)
	if err != nil {
		return nil, err
	}
	var documented any
	if data, present := payload["documentedData"]; present {
		body, err := object(data)
		if err != nil {
			return nil, err
		}
		documented = body["data"]
	}
	buckets, ok := documented.([]any)
	if !ok {
		return nil, semantic("DefiLlama documented emissions schema absent")
	}
	schedule := []any{}
	for _, item := range buckets {
		bucket, err := object(item)
		if err != nil {
			return nil, err
		}
		if schedule, err = appendUnlocks(schedule, bucket); err != nil {
			return nil, err
		}
	}
	return schedule, nil
}

func appendUnlocks(schedule []any, bucket record.Record) ([]any, error) {
	if _, err := need(bucket, "data"); err != nil {
		return nil, err
	}
	points := records(bucket, "data")
	for _, point := range points {
		if _, err := need(point, "timestamp"); err != nil {
			return nil, err
		}
	}
	slices.SortStableFunc(points, func(a, b record.Record) int { return compareStamps(a["timestamp"], b["timestamp"]) })
	var previous *pydec.Dec
	for _, point := range points {
		unlocked, err := need(point, "unlocked")
		if err != nil {
			return nil, err
		}
		amount, err := number(unlocked)
		if err != nil {
			return nil, err
		}
		stamp, err := timeprec.Propagate(point, "timestamp", timeprec.PropagateOptions{})
		if err != nil {
			return nil, err
		}
		if previous != nil && amount.Cmp(*previous) > 0 {
			label, err := need(bucket, "label")
			if err != nil {
				return nil, err
			}
			row := stamp.Fields("date")
			row["qty"] = pydec.Sub(amount, *previous, pydec.Precise).String()
			row["label"], row["kind"], row["sale_inferred"] = label, "POTENTIAL_SUPPLY", false
			schedule = append(schedule, row)
		}
		previous = &amount
	}
	return schedule, nil
}

func (r *Reader) readChainLiquidity(ctx context.Context, token record.Record) error {
	chains := settlementChains(token)
	if len(chains) == 0 {
		return r.record(ctx, token, rows.SupplyChainLiquidity, "", "SETTLEMENT_CHAIN_UNCONFIGURED", nil)
	}
	for _, chain := range chains {
		if noStablecoinDatasets[chain] {
			if err := r.record(ctx, token, rows.SupplyChainLiquidity, chain, "NO_PUBLISHED_STABLECOIN_DATASET", nil); err != nil {
				return err
			}
			continue
		}
		series, err := r.stablecoins(ctx, chain)
		if stopped := ctx.Err(); stopped != nil {
			return stopped
		}
		if err != nil {
			if err := r.record(ctx, token, rows.SupplyChainLiquidity, chain, cmp.Or(err.Error(), incomplete), nil); err != nil {
				return err
			}
			continue
		}
		recent := sinceOrNewest(series, r.clock.Now(), func(point any) (time.Time, error) { return instant(point.(record.Record), "ts") })
		err = r.record(ctx, token, rows.SupplyChainLiquidity, chain, unlessAvailable(len(series) > 0, incomplete), record.Record{"series": recent})
		if err != nil {
			return err
		}
	}
	return nil
}

func settlementChains(token record.Record) []string {
	if chains := record.Strings(token, "settlement_chains"); len(chains) > 0 {
		return chains
	}
	if chain := record.Str(token, "defillama_chain_name"); chain != "" {
		return []string{chain}
	}
	if chains := record.Strings(token, "chains"); len(chains) > 0 {
		return chains
	}
	var chains []string
	for _, row := range records(token, "contracts") {
		chains = append(chains, record.Str(row, "chain"))
	}
	slices.Sort(chains)
	return slices.Compact(chains)
}

func (r *Reader) stablecoins(ctx context.Context, chain string) ([]any, error) {
	raw, err := r.web.get(ctx, stablecoinsURL+url.PathEscape(cmp.Or(llamaChains[chain], chain)), nil, nil)
	if err != nil {
		return nil, err
	}
	listed, ok := raw.([]any)
	if !ok {
		return nil, semantic("stablecoin chart schema mismatch")
	}
	series := []any{}
	for _, item := range listed {
		row, err := object(item)
		if err != nil {
			return nil, err
		}
		circulating, ok := row["totalCirculatingUSD"].(record.Record)
		if !ok {
			continue
		}
		total := pydec.Zero
		for _, name := range slices.Sorted(maps.Keys(circulating)) {
			amount, err := number(circulating[name])
			if err != nil {
				return nil, err
			}
			total = add(total, amount)
		}
		stamp, err := timeprec.Propagate(row, "date", timeprec.PropagateOptions{})
		if err != nil {
			return nil, err
		}
		point := stamp.Fields("ts")
		point["supply_usd"] = total.String()
		series = append(series, point)
	}
	return series, nil
}

func (r *Reader) readFundamentals(ctx context.Context, token record.Record) error {
	evidence := token["fundamentals_evidence"]
	if record.Str(token, "fundamentals_status") == "NOT_SUPPORTED" {
		return r.record(ctx, token, rows.SupplyFundamentals, "", "NO_SUPPORTED_PUBLIC_FEES_ADAPTER", record.Record{
			"identity_evidence": evidence, "inference_limits": []any{"UNSUPPORTED_IS_NOT_ZERO_FEES"},
		})
	}
	slugs := record.Strings(token, "defillama_protocol_slugs")
	if slug := record.Str(token, "defillama_protocol_slug"); len(slugs) == 0 && slug != "" {
		slugs = []string{slug}
	}
	if len(slugs) == 0 {
		return r.record(ctx, token, rows.SupplyFundamentals, "", "NO_REGISTERED_DEFILLAMA_PROTOCOL_SLUG", record.Record{"identity_evidence": evidence})
	}
	protocols, failures := record.Record{}, []any{}
	for _, slug := range slugs {
		metrics := record.Record{}
		for _, kind := range feeMetrics {
			if record.Path(token, "fundamentals_evidence", "metrics", kind) == "NOT_SUPPORTED" {
				metrics[kind] = record.Record{"available": false, "reason": "PROVIDER_METRIC_NOT_SUPPORTED", "evidence": evidence}
				continue
			}
			found, err := r.feeMetric(ctx, slug, kind)
			if stopped := ctx.Err(); stopped != nil {
				return stopped
			}
			if err != nil {
				found = record.Record{"available": false, "reason": err.Error()}
				failures = append(failures, record.Record{"slug": slug, "metric": kind, "reason": err.Error()})
			}
			metrics[kind] = found
		}
		protocols[slug] = metrics
	}
	limits, given := token["fundamentals_inference_limits"]
	if !given {
		limits = []any{"PROVIDER_REVENUE_IS_NOT_PROOF_OF_TOKEN_CAPTURE"}
	}
	metrics, available, err := aggregateFees(protocols)
	if err != nil {
		return err
	}
	at := r.clock.Now()
	for _, kind := range feeMetrics {
		cutChart(metrics[kind].(record.Record), at)
		for _, protocol := range protocols {
			cutChart(protocol.(record.Record)[kind].(record.Record), at)
		}
	}
	return r.record(ctx, token, rows.SupplyFundamentals, "", unlessAvailable(available, incomplete), record.Record{
		"metrics": metrics, "protocols": protocols, "identity_evidence": evidence, "inference_limits": limits,
		"fee_scope": token["defillama_fee_scope"], "coverage_errors": failures,
	})
}

func (r *Reader) feeMetric(ctx context.Context, slug, kind string) (record.Record, error) {
	answer, err := r.web.get(ctx, feesURL+slug, url.Values{"dataType": {kind}}, nil)
	if err != nil {
		return nil, err
	}
	raw, err := object(answer)
	if err != nil {
		return nil, err
	}
	return record.Record{
		"total24h": raw["total24h"], "total30d": raw["total30d"], "totalDataChart": raw["totalDataChart"],
		"available":  raw["total24h"] != nil || raw["total30d"] != nil || record.Truthy(raw["totalDataChart"]),
		"source_url": feesURL + slug + "?dataType=" + kind,
	}, nil
}

func aggregateFees(protocols record.Record) (metrics record.Record, anyAvailable bool, err error) {
	metrics = record.Record{}
	for _, kind := range feeMetrics {
		var available []record.Record
		for _, slug := range slices.Sorted(maps.Keys(protocols)) {
			if found := protocols[slug].(record.Record)[kind].(record.Record); found["available"] == true {
				available = append(available, found)
			}
		}
		total := record.Record{"available": len(available) > 0, "complete": len(available) == len(protocols)}
		for _, field := range []string{"total24h", "total30d"} {
			if total[field], err = sumOf(available, field); err != nil {
				return nil, false, err
			}
		}
		if total["totalDataChart"], err = mergedChart(available); err != nil {
			return nil, false, err
		}
		metrics[kind] = total
		anyAvailable = anyAvailable || len(available) > 0
	}
	return metrics, anyAvailable, nil
}

func sumOf(available []record.Record, field string) (any, error) {
	sum, counted := pydec.Zero, false
	for _, found := range available {
		if found[field] == nil {
			continue
		}
		value, err := number(found[field])
		if err != nil {
			return nil, err
		}
		sum, counted = add(sum, value), true
	}
	if !counted {
		return nil, nil
	}
	return sum.String(), nil
}

func mergedChart(available []record.Record) ([]any, error) {
	type point struct {
		stamp any
		value pydec.Dec
	}
	var points []*point
	places := map[string]*point{}
	for _, found := range available {
		for _, item := range record.List(found, "totalDataChart") {
			pair, ok := item.([]any)
			if !ok || len(pair) != 2 {
				return nil, semantic("fees chart schema mismatch")
			}
			if pair[1] == nil {
				continue
			}
			value, err := number(pair[1])
			if err != nil {
				return nil, err
			}
			name := record.PyStr(pair[0])
			if places[name] == nil {
				places[name] = &point{stamp: pair[0]}
				points = append(points, places[name])
			}
			places[name].value = add(places[name].value, value)
		}
	}
	slices.SortStableFunc(points, func(a, b *point) int { return compareStamps(a.stamp, b.stamp) })
	chart := make([]any, len(points))
	for i, p := range points {
		chart[i] = []any{p.stamp, p.value.String()}
	}
	return chart, nil
}

func cutChart(metric record.Record, at time.Time) {
	chart, ok := metric["totalDataChart"].([]any)
	if !ok {
		return
	}
	metric["totalDataChart"] = sinceOrNewest(chart, at, func(point any) (time.Time, error) {
		pair, ok := point.([]any)
		if !ok || len(pair) == 0 {
			return time.Time{}, semantic("fees chart schema mismatch")
		}
		return timeprec.ParseTime(pair[0])
	})
}
