package model

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const vectors = "testdata/golden/model.jsonl.gz"

type reader struct {
	args []any
	err  error
}

func revived(v any) any {
	switch x := v.(type) {
	case golden.Decimal:
		return pydec.MustParse(string(x))
	case []any:
		for i := range x {
			x[i] = revived(x[i])
		}
	case map[string]any:
		for key := range x {
			x[key] = revived(x[key])
		}
	}
	return v
}

func arguments(c golden.Case) *reader {
	args, err := golden.Args(c)
	for i := range args {
		args[i] = revived(args[i])
	}
	return &reader{args, err}
}

func (r *reader) at(i int) any {
	if i < len(r.args) {
		return r.args[i]
	}
	return nil
}

func (r *reader) time(i int) time.Time {
	at, _ := r.at(i).(time.Time)
	return at
}

func (r *reader) params(i int) Params {
	values, _ := r.at(i).(map[string]any)
	p, err := NewParams(values)
	if err != nil {
		r.err = err
	}
	return p
}

func (r *reader) decimal(i int) *Dec {
	if d, ok := r.at(i).(Dec); ok {
		return &d
	}
	return nil
}

func number(v any) *float64 {
	switch x := v.(type) {
	case float64:
		return &x
	case json.Number:
		f, _ := x.Float64()
		return &f
	}
	return nil
}

func (r *reader) into(i int, target any) {
	plain := plainJSON(r.at(i))
	text, err := json.Marshal(plain)
	if err == nil {
		err = json.Unmarshal(text, target)
	}
	if err != nil {
		r.err = err
	}
}

func plainJSON(v any) any {
	switch x := v.(type) {
	case []any:
		for i := range x {
			x[i] = plainJSON(x[i])
		}
	case map[string]any:
		for _, name := range []string{"previous", "boundary_ok"} {
			if flag, present := x[name]; present {
				x[name] = flag == json.Number("1")
			}
		}
		for key := range x {
			x[key] = plainJSON(x[key])
		}
	}
	return v
}

func parity(run func(r *reader) (any, error)) func(golden.Case) (any, error) {
	return func(c golden.Case) (any, error) {
		r := arguments(c)
		if r.err != nil {
			return nil, r.err
		}
		out, err := run(r)
		if r.err != nil {
			return nil, r.err
		}
		if err != nil {
			return nil, err
		}
		return Document(out)
	}
}

func texts(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, item := range list {
		out = append(out, item.(string))
	}
	return out
}

func optional(r *Range) any {
	if r == nil {
		return nil
	}
	return r.List()
}

func TestParity_model(t *testing.T) {
	golden.Run(t, vectors, map[string]func(golden.Case) (any, error){
		"composed_flow": parity(func(r *reader) (any, error) {
			var rows []FlowWindow
			r.into(1, &rows)
			p := r.params(0)
			venues, excluded, err := FlowVenues(p, rows, r.time(2), r.time(3))
			composite, err2 := Document(ComposeFlow(p, venues))
			if err2 != nil {
				return nil, err2
			}
			found := record.Object{{Key: "excluded", Value: append([]ExcludedVenue{}, excluded...)}, {Key: "composite", Value: composite}}
			listed := make([]any, len(venues))
			for i, venue := range venues {
				document, err := Document(venue)
				if err != nil {
					return nil, err
				}
				listed[i] = document.(record.Object)[:11]
			}
			return found.Set("venues", listed), err
		}),
		"partial_minutes": func(c golden.Case) (any, error) {
			r := arguments(c)
			found := []any{}
			for _, part := range PartialMinutes(r.time(0), r.time(1)) {
				side := "right"
				if part.Left {
					side = "left"
				}
				found = append(found, []any{part.Start, part.End, side})
			}
			return found, r.err
		},
		"numbers": parity(func(r *reader) (any, error) {
			var within *Range
			low, high := number(r.at(3)), number(r.at(4))
			if low != nil {
				within = &Range{*low, *high}
			}
			value := number(r.at(2))
			return record.Object{
				{Key: "ratio", Value: Ratio(r.decimal(0), r.decimal(1))}, {Key: "majority", Value: StrictMajority(r.decimal(0), r.decimal(1))},
				{Key: "beyond", Value: Beyond(value, within)}, {Key: "within", Value: Within(value, within)},
				{Key: "range", Value: optional(FloatRange(low, high))},
			}, nil
		}),
		"normal_range": parity(func(r *reader) (any, error) {
			var values []float64
			r.into(1, &values)
			return optional(r.params(0).Normal(values)), nil
		}),
		"decimal_percentile": parity(func(r *reader) (any, error) {
			var values []Dec
			for _, value := range r.at(0).([]any) {
				values = append(values, value.(Dec))
			}
			return PercentileDec(values, *number(r.at(1))), nil
		}),
		"decomposition": parity(func(r *reader) (any, error) {
			d := Decompose(*r.decimal(0), *r.decimal(1), *r.decimal(2), *r.decimal(3))
			return OIDecomposition{Position: &d.Position, Markup: &d.Markup, Interaction: &d.Interaction, PositionShare: d.PositionShare}, nil
		}),
		"relative_registry": parity(func(r *reader) (any, error) {
			row := r.at(0).(map[string]any)
			row["cutoff"] = "2026-12-20T12:00:00Z"
			s, err := ParseSnapshot(row)
			if err != nil {
				return nil, err
			}
			g := NewRegistry(s)
			pairs := func(peers []Peer) []any {
				found := []any{}
				for _, peer := range peers {
					found = append(found, []any{peer.TokenID, peer.InstrumentID})
				}
				return found
			}
			return record.Object{
				{Key: "symbol", Value: g.Symbol}, {Key: "sector", Value: g.Sector}, {Key: "candidates", Value: append([]string{}, g.Candidates...)},
				{Key: "btc", Value: g.BTC}, {Key: "eth", Value: g.ETH}, {Key: "sector_peers", Value: pairs(g.SectorPeers)},
				{Key: "defi_peers", Value: pairs(g.DefiPeers)}, {Key: "benchmark", Value: g.Benchmark}, {Key: "chosen", Value: g.PeerInstruments()},
			}, nil
		}),
		"reference_choice": parity(func(r *reader) (any, error) {
			var rows []ReferencePrice
			r.into(0, &rows)
			evidence := RelativeEvidence{References: rows, Reference: ReferenceChoice(rows, texts(r.at(1)))}
			var chosen *ReferencePrice
			if reference, found := evidence.ReferenceOf(evidence.Reference); found {
				chosen = &reference
			}
			raw, err := EventRawReturn(chosen)
			return record.Object{{Key: "chosen", Value: evidence.Reference}, {Key: "event_raw", Value: raw}}, err
		}),
		"oi_candidates": parity(func(r *reader) (any, error) {
			s, err := ParseSnapshot(record.Record{"cutoff": "2026-12-20T12:00:00Z", "instruments": r.at(0), "semantics": r.at(1)})
			return OICandidates(s.Instruments, s.Semantics), err
		}),
		"tier_notionals": parity(func(r *reader) (any, error) {
			var rows []FlowWindow
			var buckets []VolumeBucket
			r.into(1, &rows)
			r.into(2, &buckets)
			windows := FixedWindows()[:2]
			tiers, err := TierNotionals(r.params(0), VolumeEvidence{Buckets: buckets}, FlowEvidence{Spot: rows}, windows, r.time(4))
			found := []any{}
			for _, tier := range tiers {
				found = append(found, []any{tier.Window, tier.USD[:]})
			}
			return found, err
		}),
		"recent_history_start": func(c golden.Case) (any, error) {
			r := arguments(c)
			var anchor *time.Time
			if r.at(1) != nil {
				anchor = Ptr(r.time(1))
			}
			return r.params(2).RecentHistoryStart(r.time(0), anchor), r.err
		},
		"horizon_range": parity(func(r *reader) (any, error) {
			var horizons []RelativeHorizon
			r.into(1, &horizons)
			return optional(r.params(0).HorizonRange(RelativeEvidence{Horizons: horizons}, r.at(2).(string))), nil
		}),
		"large_buckets": parity(func(r *reader) (any, error) {
			return append([]string{}, r.params(0).LargeBuckets()...), nil
		}),
		"fingerprint": parity(func(r *reader) (any, error) { return Fingerprint(r.at(0)) }),
	}, golden.CompareOptions{})
}

func TestThresholdsOfTheWrongKindAreRefused(t *testing.T) {
	for _, values := range []record.Record{
		{"min_spot_venues": nil},
		{"significant_flow_sigma": "two"},
		{"normal_range_quantiles": []any{0.5}},
		{"impact_tiers_usd": []any{json.Number("1"), json.Number("2")}},
		{"size_buckets_usd": json.Number("5")},
		{"history_min_days": true},
	} {
		if _, err := NewParams(values); err == nil || !strings.HasPrefix(err.Error(), "Invalid threshold for the market calculation: ") {
			t.Errorf("NewParams(%v) = %v", values, err)
		}
	}
}

func TestDefaultThresholdsAreThoseOfPython(t *testing.T) {
	p, err := NewParams(nil)
	if err != nil {
		t.Fatal(err)
	}
	shown := fmt.Sprint(p.NormalQuantiles, p.FlowSigma, p.MinSpotVenues, p.OISyncTolerance, p.BookInterval, p.DepthBandPct,
		p.RefillWindow, p.ResilienceWindow, p.AbsorptionMinBursts, p.HistoryMinDays, p.Lookback(), p.MinPairs(), p.ConversionUncertaintyBps)
	if shown != "[0.025 0.975] 2 2 1m0s 10s 1 1m0s 15m0s 2 7 2160h0m0s 168 2" {
		t.Error(shown)
	}
}
