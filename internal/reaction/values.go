package reaction

import (
	"maps"
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

const incomplete = "INCOMPLETE"

func windowValues(truth record.Record) record.Object {
	price := inside(truth, "relative", "windows", "EVENT")
	spot := inside(truth, "spot", "EVENT")
	derivatives := inside(truth, "derivatives", "windows", "EVENT")
	interest := record.Map(derivatives, "synchronized")
	method := "NONE"
	if record.Truthy(spot["venues"]) {
		method = "TRADES"
	}
	funding, listed := derivatives["per_venue"]
	if !listed {
		funding = []any{}
	}
	return record.Object{
		{Key: "r_raw", Value: price["r_raw"]}, {Key: "r_btc_adj", Value: price["r_btc_adj"]}, {Key: "pctile", Value: price["pctile"]},
		{Key: "spot_cvd", Value: record.Map(spot, "composite_max")["cvd"]}, {Key: "spot_method", Value: method},
		{Key: "spot_coverage", Value: ordered(spot["coverage"])}, {Key: "oi_native_chg_pct", Value: interest["oi_native_chg_pct"]},
		{Key: "oi_native_start", Value: interest["oi_native_start"]}, {Key: "oi_native_end", Value: interest["oi_native_end"]},
		{Key: "oi_venues", Value: ordered(interest["venues"])}, {Key: "oi_class", Value: interest["oi_class"]},
		{Key: "funding", Value: ordered(funding)}, {Key: "liquidations", Value: ordered(derivatives["liquidations"])},
		{Key: "reasons", Value: record.Object{
			{Key: "r_raw", Value: reason(price["r_raw"], price["reason"])},
			{Key: "r_btc_adj", Value: reason(price["r_btc_adj"], price["r_btc_adj_reason"], price["reason"])},
			{Key: "spot_cvd", Value: reason(record.Map(spot, "composite_max")["cvd"], spot["reason"])},
			{Key: "oi", Value: reason(interest["oi_native_chg_pct"], interest["reason"])},
			{Key: "liquidations", Value: liquidationReason(record.Map(derivatives, "liquidations"))},
		}},
	}
}

func benchmarkValues(measured record.Record) record.Object {
	return record.Object{
		{Key: "r_raw", Value: measured["r_raw"]}, {Key: "r_btc_adj", Value: nil}, {Key: "pctile", Value: nil}, {Key: "spot_cvd", Value: nil},
		{Key: "spot_method", Value: "NOT_APPLICABLE"}, {Key: "spot_coverage", Value: nil}, {Key: "oi_native_chg_pct", Value: nil},
		{Key: "oi_native_start", Value: nil}, {Key: "oi_native_end", Value: nil}, {Key: "oi_venues", Value: nil},
		{Key: "oi_class", Value: nil}, {Key: "funding", Value: []any{}}, {Key: "liquidations", Value: nil},
		{Key: "benchmark", Value: ordered(measured)},
	}
}

func inside(document record.Record, path ...string) record.Record {
	for _, key := range path {
		document = record.Map(document, key)
	}
	return document
}

func reason(value any, given ...any) any {
	if value != nil {
		return nil
	}
	for _, text := range given {
		if record.Truthy(text) {
			return text
		}
	}
	return incomplete
}

func liquidationReason(totals record.Record) any {
	complete := record.Map(totals, "complete_venues_total")
	if complete["long"] == nil || complete["short"] == nil {
		return incomplete
	}
	return nil
}

func ordered(value any) any {
	switch found := value.(type) {
	case record.Record:
		document := make(record.Object, 0, len(found))
		for _, key := range slices.Sorted(maps.Keys(found)) {
			document = append(document, record.Field{Key: key, Value: ordered(found[key])})
		}
		return document
	case record.Object:
		document := make(record.Object, len(found))
		for i, field := range found {
			document[i] = record.Field{Key: field.Key, Value: ordered(field.Value)}
		}
		return document
	case []record.Record:
		return each(found)
	case []any:
		return each(found)
	}
	return value
}

func each[T any](values []T) []any {
	list := make([]any, len(values))
	for i, value := range values {
		list[i] = ordered(value)
	}
	return list
}
