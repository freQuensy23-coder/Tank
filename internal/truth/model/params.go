package model

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type Params struct {
	NormalQuantiles          [2]float64
	FlowSigma                Dec
	MinSpotVenues            int
	LargeTicketUSD           Dec
	SizeBucketsUSD           []Dec
	OISyncTolerance          time.Duration
	BookInterval             time.Duration
	ImpactTiersUSD           [3]Dec
	DepthBandPct             Dec
	RefillWindow             time.Duration
	ResilienceWindow         time.Duration
	AbsorptionMinBursts      int
	HistoryMinDays           float64
	BetaBlumeWeight          float64
	LookbackDays             float64
	ConversionUncertaintyBps Dec
	Thresholds               record.Record
}

type thresholds struct {
	values record.Record
	err    error
}

func NewParams(values record.Record) (Params, error) {
	t := &thresholds{values: values}
	retention := t.float("base_retention_days", 90)
	p := Params{
		FlowSigma:                t.decimal("significant_flow_sigma", "2"),
		MinSpotVenues:            t.whole("min_spot_venues", 2),
		LargeTicketUSD:           t.decimal("large_ticket_usd", "100000"),
		SizeBucketsUSD:           t.decimals("size_buckets_usd", "1000", "10000", "100000", "1000000"),
		OISyncTolerance:          time.Duration(t.whole("oi_sync_tolerance_s", 60)) * time.Second,
		BookInterval:             t.duration("book_interval_s", 10, 1e6),
		DepthBandPct:             t.decimal("depth_band_pct", "1"),
		RefillWindow:             t.duration("refill_window_s", 60, 1e6),
		ResilienceWindow:         t.duration("resilience_window_min", 15, 60e6),
		AbsorptionMinBursts:      t.whole("absorption_min_bursts", 2),
		HistoryMinDays:           t.float("history_min_days", 7),
		BetaBlumeWeight:          t.float("beta_blume_weight", 2.0/3),
		LookbackDays:             t.float("historical_lookback_days", retention),
		ConversionUncertaintyBps: t.decimal("quote_conversion_uncertainty_bps", "2"),
		Thresholds:               record.CloneRecord(values),
	}
	quantiles := t.decimals("normal_range_quantiles", "0.025", "0.975")
	tiers := t.decimals("impact_tiers_usd", "100000", "1000000", "5000000")
	switch {
	case t.err != nil:
		return Params{}, t.err
	case len(quantiles) < 2:
		return Params{}, invalidThreshold("normal_range_quantiles")
	case len(tiers) < 3:
		return Params{}, invalidThreshold("impact_tiers_usd")
	}
	p.NormalQuantiles = [2]float64{num.Float(quantiles[0]), num.Float(quantiles[1])}
	copy(p.ImpactTiersUSD[:], tiers)
	return p, nil
}

func invalidThreshold(name string) error {
	return fault.Value("Invalid threshold for the market calculation: %s", name)
}

func (t *thresholds) fail(name string) {
	if t.err == nil {
		t.err = invalidThreshold(name)
	}
}

func (t *thresholds) decimal(name, fallback string) Dec {
	value, present := t.values[name]
	if !present {
		value = json.Number(fallback)
	}
	return t.number(name, value)
}

func (t *thresholds) number(name string, value any) Dec {
	switch value.(type) {
	case nil, bool, []any, record.Record, record.Object:
		t.fail(name)
		return Zero()
	}
	d, err := num.FromAny(value)
	if err != nil {
		t.fail(name)
	}
	return d
}

func (t *thresholds) decimals(name string, fallback ...string) []Dec {
	var values []any
	if _, present := t.values[name]; !present {
		for _, text := range fallback {
			values = append(values, json.Number(text))
		}
	} else if values = record.List(t.values, name); values == nil {
		t.fail(name)
	}
	found := make([]Dec, len(values))
	for i, value := range values {
		found[i] = t.number(name, value)
	}
	return found
}

func (t *thresholds) float(name string, fallback float64) float64 {
	return num.Float(t.decimal(name, record.FloatRepr(fallback)))
}

func (t *thresholds) whole(name string, fallback float64) int { return int(t.float(name, fallback)) }

func (t *thresholds) duration(name string, fallback, micros float64) time.Duration {
	return time.Duration(math.RoundToEven(t.float(name, fallback)*micros)) * time.Microsecond
}

func (p Params) Lookback() time.Duration { return time.Duration(int(p.LookbackDays)) * Day }

func (p Params) MinHistory() time.Duration {
	return time.Duration(math.Round(p.HistoryMinDays*86400*1e6)) * time.Microsecond
}

func (p Params) MinPairs() int { return int(p.HistoryMinDays) * 24 }

func (p Params) LargeBuckets() []string {
	if !slices.ContainsFunc(p.SizeBucketsUSD, p.LargeTicketUSD.Equal) {
		return nil
	}
	var names []string
	for i, edge := range p.SizeBucketsUSD {
		if edge.Cmp(p.LargeTicketUSD) >= 0 {
			names = append(names, "B"+strconv.Itoa(i+2))
		}
	}
	return names
}
