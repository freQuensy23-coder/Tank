package quality

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

type arguments struct {
	Config       json.RawMessage `json:"config"`
	Snapshot     json.RawMessage `json:"snapshot"`
	Supply       supplyRows      `json:"supply"`
	Series       seriesRows      `json:"series"`
	Window       string          `json:"window"`
	Start        time.Time       `json:"start"`
	End          time.Time       `json:"end"`
	Spot         spotRow         `json:"spot"`
	Synchronized *struct {
		Venues []string `json:"venues"`
		Ready  bool     `json:"classification_ready"`
	} `json:"synchronized"`
	Collection string          `json:"collection"`
	Row        json.RawMessage `json:"row"`

	params   model.Params
	snapshot model.Snapshot
}

type supplyRows struct {
	Inventory []model.SupplyInventory `json:"inventory"`
	Pools     []model.SupplyPool      `json:"pools"`
	Chains    []model.SupplyChain     `json:"chains"`
}

type seriesRows struct {
	Tickers []model.TickerVolume `json:"tickers"`
	LeadLag []model.LeadLagBars  `json:"lead_lag"`
	Health  []model.SeriesHealth `json:"health"`
}

func (r seriesRows) evidence() model.SeriesEvidence {
	return model.SeriesEvidence{Tickers: r.Tickers, LeadLag: r.LeadLag, Health: r.Health}
}

type spotRow struct {
	Venues   []string `json:"venues"`
	Coverage struct {
		ExactMajority *bool `json:"exact_majority"`
		Complete      int   `json:"n_complete"`
	} `json:"coverage"`
}

func decoded(c golden.Case) (a arguments, err error) {
	decoder := json.NewDecoder(bytes.NewReader(c.Args))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&a); err != nil {
		return a, err
	}
	values := record.Record{}
	if a.Config != nil {
		if values, err = record.DecodeRecord(a.Config); err != nil {
			return a, err
		}
	}
	if a.params, err = model.NewParams(values); err != nil {
		return a, err
	}
	if values, err = record.DecodeRecord(a.Snapshot); err != nil {
		return a, err
	}
	a.snapshot, err = model.ParseSnapshot(values)
	return a, err
}

func parity(run func(arguments) (any, error)) func(golden.Case) (any, error) {
	return func(c golden.Case) (any, error) {
		a, err := decoded(c)
		if err != nil {
			return nil, err
		}
		out, err := run(a)
		if err != nil {
			return nil, err
		}
		return model.Document(out)
	}
}

func TestParity_quality(t *testing.T) {
	functions := map[string]func(golden.Case) (any, error){
		"supply_truth": parity(func(a arguments) (any, error) {
			return InterpretSupply(a.params, SupplyScope{
				Window: a.Window, Start: a.Start, End: a.End, Snapshot: a.snapshot,
				Evidence: model.SupplyEvidence{Inventory: a.Supply.Inventory, Pools: a.Supply.Pools, Chains: a.Supply.Chains},
			})
		}),
		"available_field_freshness": parity(func(a arguments) (any, error) {
			return Freshness(a.snapshot, a.Series.evidence(), a.End)
		}),
		"data_confidence": parity(func(a arguments) (any, error) {
			spot := model.Spot{Coverage: model.SpotCoverage{ExactMajority: a.Spot.Coverage.ExactMajority, Complete: a.Spot.Coverage.Complete}}
			for _, venue := range a.Spot.Venues {
				spot.Venues = append(spot.Venues, model.FlowVenue{Venue: venue})
			}
			var synchronized *model.OIChange
			if a.Synchronized != nil {
				synchronized = &model.OIChange{Venues: a.Synchronized.Venues, ClassificationReady: a.Synchronized.Ready}
			}
			return Assess(a.params, a.snapshot, a.Series.evidence(), spot, synchronized, a.End)
		}),
		"capture_cadence": parity(func(a arguments) (any, error) {
			row, err := record.DecodeRecord(a.Row)
			if err != nil {
				return nil, err
			}
			found := CaptureCadence(a.snapshot, a.Collection, Series{
				record.Str(row, "instrument_id"), record.Str(row, "metric_key"), record.Str(row, "kind"),
			})
			return []any{found.Seconds, found.Source}, nil
		}),
	}
	for _, name := range []string{"suite", "fuzz", "edges"} {
		t.Run(name, func(t *testing.T) {
			golden.Run(t, "testdata/golden/"+name+".jsonl.gz", functions, golden.CompareOptions{})
		})
	}
}
