package flow

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

type evidence struct {
	Spot              []model.FlowWindow          `json:"spot"`
	Perp              []model.FlowWindow          `json:"perp"`
	Flips             []model.FlowFlip            `json:"flips"`
	Endpoints         []model.OIEndpoint          `json:"endpoints"`
	History           []model.OIHistory           `json:"history"`
	Funding           []model.FundingVenue        `json:"funding"`
	Dispersion        []model.FundingDispersion   `json:"dispersion"`
	Confirmations     []model.FundingConfirmation `json:"confirmations"`
	Liquidations      []model.LiquidationWindow   `json:"liquidations"`
	VolumeInstruments []string                    `json:"volume_instruments"`
	Volumes           []model.WindowVolume        `json:"volumes"`
	Tickers           []model.TickerVolume        `json:"tickers"`
}

func (e evidence) model() model.Evidence {
	return model.Evidence{
		Flow: model.FlowEvidence{Spot: e.Spot, Perp: e.Perp, Flips: e.Flips},
		OI:   model.OIEvidence{Endpoints: e.Endpoints, History: e.History},
		Funding: model.FundingEvidence{
			Venues: e.Funding, Dispersion: e.Dispersion, Confirmations: e.Confirmations, Liquidations: e.Liquidations,
		},
		Volume: model.VolumeEvidence{Instruments: e.VolumeInstruments, Windows: e.Volumes},
		Series: model.SeriesEvidence{Tickers: e.Tickers},
	}
}

func flagged(v any) any {
	switch x := v.(type) {
	case []any:
		for i := range x {
			x[i] = flagged(x[i])
		}
	case map[string]any:
		for _, name := range []string{"previous", "boundary_ok"} {
			if flag, present := x[name]; present {
				x[name] = flag == json.Number("1")
			}
		}
		for key := range x {
			x[key] = flagged(x[key])
		}
	}
	return v
}

func into(t *testing.T, v, target any) {
	t.Helper()
	text, err := json.Marshal(flagged(v))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(text, target); err != nil {
		t.Fatal(err)
	}
}

func arguments(t *testing.T, c golden.Case) (model.Params, []any) {
	t.Helper()
	args, err := golden.Args(c)
	if err != nil {
		t.Fatal(err)
	}
	p, err := model.NewParams(args[0].(map[string]any))
	if err != nil {
		t.Fatal(err)
	}
	return p, args[1:]
}

func inputOf(t *testing.T, p model.Params, v any, end time.Time) Input {
	t.Helper()
	row := v.(map[string]any)
	row["cutoff"] = end
	s, err := model.ParseSnapshot(row)
	if err != nil {
		t.Fatal(err)
	}
	delete(row, "cutoff")
	var e evidence
	into(t, row, &e)
	return Input{Params: p, Snapshot: s, Evidence: e.model()}
}

func document(t *testing.T, v any) any {
	t.Helper()
	d, err := model.Document(v)
	if err != nil {
		t.Fatal(err)
	}
	return absentRanges(d)
}

func absentRanges(v any) any {
	switch x := v.(type) {
	case []any:
		for i := range x {
			x[i] = absentRanges(x[i])
		}
	case record.Object:
		for i, field := range x {
			switch field.Key {
			case "native_normal_range", "usd_normal_range", "funding_dispersion_normal_range_8h":
				if list, ok := field.Value.([]any); ok && len(list) == 0 {
					x[i].Value = nil
				}
			default:
				x[i].Value = absentRanges(field.Value)
			}
		}
	}
	return v
}

func TestParity_recorded(t *testing.T) { replay(t, "testdata/golden/recorded.jsonl.gz") }

func TestParity_seeded(t *testing.T) { replay(t, "testdata/golden/seeded.jsonl.gz") }

func TestParity_edges(t *testing.T) { replay(t, "testdata/golden/edges.jsonl.gz") }

func replay(t *testing.T, path string) {
	t.Run("exact", func(t *testing.T) { compare(t, path, golden.CompareOptions{Ignore: []string{"hhi"}}) })
	t.Run("hhi", func(t *testing.T) { compare(t, path, golden.CompareOptions{FloatULP: 1}) })
}

func compare(t *testing.T, path string, options golden.CompareOptions) {
	t.Helper()
	golden.Run(t, path, map[string]func(golden.Case) (any, error){
		"spot_truth": func(c golden.Case) (any, error) {
			p, args := arguments(t, c)
			var rows []model.FlowWindow
			into(t, args[0], &rows)
			var tickers map[string]*model.Dec
			into(t, args[1], &tickers)
			spot, err := SpotTruth(p, rows, tickers, args[2].(time.Time), args[3].(time.Time))
			if err != nil {
				return nil, err
			}
			found := document(t, spot).(record.Object)
			kept := record.Object{}
			for _, field := range found {
				switch field.Key {
				case "window", "start", "cutoff", "observed_at", "precision":
				default:
					kept = append(kept, field)
				}
			}
			return kept, nil
		},
		"oi_stats": func(c golden.Case) (any, error) {
			p, args := arguments(t, c)
			var e model.OIEndpoint
			var h model.OIHistory
			into(t, args[0], &e)
			into(t, args[1], &h)
			seconds := pydec.MustParse(string(args[2].(golden.Decimal)))
			micros, _ := num.Mul(seconds, pydec.FromInt(1e6)).Int64()
			change := OIStats(p, e, h, time.Duration(micros)*time.Microsecond)
			if change == nil {
				return nil, nil
			}
			return document(t, change), nil
		},
		"derivatives_truth": func(c golden.Case) (any, error) {
			p, args := arguments(t, c)
			start, end := args[2].(time.Time), args[3].(time.Time)
			window, _ := args[1].(string)
			d, err := inputOf(t, p, args[0], end).DerivativesTruth(window, start, end)
			if err != nil {
				return nil, err
			}
			return document(t, d), nil
		},
		"window_graph": func(c golden.Case) (any, error) {
			p, args := arguments(t, c)
			start, end := args[1].(time.Time), args[2].(time.Time)
			in := inputOf(t, p, args[0], end)
			if args[3].(bool) {
				in.Snapshot.Anchor = &model.EventAnchor{}
				in.Snapshot.Anchor.Stamp.Value = &start
			}
			graph, err := in.SpotWindows(start, end)
			if err != nil {
				return nil, err
			}
			found := map[string]any{}
			for _, w := range graph.Windows {
				d, err := in.DerivativesTruth(w.Name, end.Add(-w.Length), end)
				if err != nil {
					return nil, err
				}
				spot, _ := graph.Spots.Get(w.Name)
				normal, validated := in.FundingPath(w.Name, d)
				shown := document(t, normal).(record.Object)
				found[w.Name] = map[string]any{
					"top_sign_flips": TopSignFlips(p, in.Evidence.Flow.Flips, spot), "funding_path_validated": validated,
					"range": shown[0].Value, "beyond": shown[1].Value,
				}
			}
			return map[string]any{"primary": graph.Primary, "spots": document(t, graph.Spots), "evidence": found}, nil
		},
	}, options)
}
