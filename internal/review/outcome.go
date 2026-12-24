package review

import (
	"context"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const adjustedDigits = 80

type horizon struct {
	length time.Duration
	window string
}

var horizons = map[string]horizon{
	"H1":  {time.Hour, "W1H"},
	"H4":  {4 * time.Hour, "W4H"},
	"H12": {12 * time.Hour, "W12H"},
	"H24": {24 * time.Hour, "W24H"},
	"D3":  {72 * time.Hour, "W3D"},
	"D7":  {168 * time.Hour, "W7D"},
}

type Decision struct {
	AnalysisID, TokenID string
	Start               time.Time
	Outlook             record.Record
	Truth               record.Record
}

type Fired struct {
	WatchID string
	TokenID *string
	FiredAt time.Time
}

func Outcome(ctx context.Context, d Decision, fired []Fired, series SeriesReader, now time.Time) (record.Object, error) {
	chosen := d.Outlook["best_horizon"]
	result := record.Object{
		{Key: "analysis_id", Value: d.AnalysisID}, {Key: "token_id", Value: d.TokenID}, {Key: "horizon", Value: chosen},
		{Key: "start", Value: timeprec.ISO(d.Start)}, {Key: "realized_return", Value: nil}, {Key: "mfe", Value: nil},
		{Key: "mae", Value: nil}, {Key: "excursion_basis", Value: "RAW_PRICE_RETURN_HIGH_LOW"},
		{Key: "btc_adjusted_return", Value: nil}, {Key: "direction_correct", Value: nil},
		{Key: "computed_at", Value: timeprec.ISO(now)},
	}
	name, _ := chosen.(string)
	h, known := horizons[name]
	if !known {
		return result.Set("status", "UNAVAILABLE").Set("reason", "FROZEN_HORIZON_MISSING"), nil
	}
	end := d.Start.Add(h.length)
	result = result.Set("end", timeprec.ISO(end))
	if now.Before(end) {
		result = result.Set("conditions_fired", firedBetween(fired, d.TokenID, d.Start, now))
		return result.Set("status", "PENDING").Set("reason", "HORIZON_NOT_REACHED"), nil
	}
	relative := record.Map(d.Truth, "relative")
	read := func(instrument string, extremes bool) (*move, error) {
		bars, err := series.Bars(ctx, instrument, timeprec.MinuteFloor(d.Start), timeprec.MinuteFloor(end).Add(time.Minute), now)
		if err != nil {
			return nil, err
		}
		return measure(bars, d.Start, end, now, extremes)
	}
	coverage := record.Object{{Key: "exact", Value: false}, {Key: "reason", Value: "FROZEN_REFERENCE_MISSING"}}
	var token *move
	if venue := record.Str(relative, "ref_venue"); venue != "" {
		var err error
		if token, err = read(venue, true); err != nil {
			return nil, err
		}
		coverage = token.coverage()
	}
	result = result.Set("coverage", coverage)
	var raw *pydec.Dec
	if entry := relative["entry_ref_price"]; token == nil || !token.exact || !record.Truthy(entry) || token.high == nil || token.low == nil {
		result = result.Set("status", "UNAVAILABLE").Set("reason", "PARTIAL_BOUNDARY_OR_INCOMPLETE_MARKET_DATA")
	} else {
		result = result.Set("status", "COMPLETED").Set("reason", nil)
		for key, value := range map[string]*pydec.Dec{"realized_return": token.endpoint, "mfe": token.high, "mae": token.low} {
			change, err := priceReturn(*value, entry)
			if err != nil {
				return nil, err
			}
			result = result.Set(key, num.Float(change))
			if key == "realized_return" {
				raw = &change
			}
		}
	}
	result = result.Set("conditions_fired", firedBetween(fired, d.TokenID, d.Start, end))
	result = result.Set("direction_reason", "FROZEN_BTC_ENDPOINTS_OR_HORIZON_NORMAL_RANGE_UNAVAILABLE")
	normal, beta := normalRange(relative, h.window), relative["beta_btc"]
	benchmark := record.Map(relative, "outcome_btc_reference")
	if raw == nil || normal == nil || beta == nil || !record.Truthy(benchmark["instrument_id"]) || !record.Truthy(benchmark["entry_ref_price"]) {
		return result, nil
	}
	btc, err := read(record.PyStr(benchmark["instrument_id"]), false)
	if err != nil {
		return nil, err
	}
	result = result.Set("btc_coverage", btc.coverage())
	if !btc.exact {
		return result, nil
	}
	adjusted, err := adjust(*raw, beta, *btc.endpoint, benchmark["entry_ref_price"])
	if err != nil {
		return nil, err
	}
	realized, err := direction(adjusted, normal)
	if err != nil {
		return nil, err
	}
	result = result.Set("btc_adjusted_return", num.Float(adjusted)).Set("direction_reason", nil)
	if bias := record.Str(d.Outlook, "direction"); slices.Contains([]string{"BULLISH", "BEARISH", "NEUTRAL"}, bias) {
		result = result.Set("direction_correct", bias == realized)
	}
	return result.Set("frozen_beta", beta).Set("frozen_normal_range", normal), nil
}

func firedBetween(fired []Fired, tokenID string, from, to time.Time) []any {
	found := []any{}
	for _, f := range fired {
		if f.TokenID != nil && *f.TokenID == tokenID && !f.FiredAt.Before(from) && f.FiredAt.Before(to) {
			found = append(found, record.Object{{Key: "watch_id", Value: f.WatchID}, {Key: "fired_at", Value: timeprec.ISO(f.FiredAt)}})
		}
	}
	return found
}

func normalRange(relative record.Record, window string) []any {
	own := record.Map(record.Map(relative, "normal_ranges"), window)
	if _, named := own["value"]; named {
		return record.List(own, "value")
	}
	return record.List(record.Map(record.Map(relative, "windows"), window), "normal_range")
}

func priceReturn(endpoint pydec.Dec, entry any) (pydec.Dec, error) {
	base, err := num.FromAny(entry)
	if err != nil {
		return pydec.Zero, err
	}
	if base.IsZero() {
		_, err := num.Div(pydec.FromInt(1), base)
		return pydec.Zero, err
	}
	precision := max(digits(endpoint), digits(base), 40) + 40
	return pydec.Div(pydec.Sub(endpoint, base, precision), base, precision)
}

func digits(d pydec.Dec) int {
	count, significant := 0, false
	for _, c := range d.String() {
		if c == 'E' {
			break
		}
		if c >= '0' && c <= '9' && (significant || c != '0') {
			significant = true
			count++
		}
	}
	return max(count, 1)
}

func adjust(raw pydec.Dec, beta any, endpoint pydec.Dec, entry any) (pydec.Dec, error) {
	change, err := priceReturn(endpoint, entry)
	if err != nil {
		return pydec.Zero, err
	}
	factor, err := num.FromAny(beta)
	if err != nil {
		return pydec.Zero, err
	}
	return pydec.Sub(raw, pydec.Mul(factor, change, adjustedDigits), adjustedDigits), nil
}

func direction(adjusted pydec.Dec, normal []any) (string, error) {
	if len(normal) < 2 {
		return "", fault.Value("A normal range has two bounds")
	}
	high, err := num.FromAny(normal[1])
	if err != nil {
		return "", err
	}
	if adjusted.Cmp(high) > 0 {
		return "BULLISH", nil
	}
	low, err := num.FromAny(normal[0])
	if err != nil {
		return "", err
	}
	if adjusted.Cmp(low) < 0 {
		return "BEARISH", nil
	}
	return "NEUTRAL", nil
}
