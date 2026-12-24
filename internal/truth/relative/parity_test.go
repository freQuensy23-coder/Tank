package relative

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

type evidenceRows struct {
	Reference  *string                 `json:"ref"`
	BTC        *string                 `json:"btc"`
	ETH        *string                 `json:"eth"`
	References []model.ReferencePrice  `json:"references"`
	Horizons   []model.RelativeHorizon `json:"horizons"`
	Peers      []model.SectorReturn    `json:"peers"`
}

func text(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (r evidenceRows) evidence() model.RelativeEvidence {
	return model.RelativeEvidence{
		Reference: text(r.Reference), BTC: text(r.BTC), ETH: text(r.ETH), References: r.References, Horizons: r.Horizons, Peers: r.Peers,
	}
}

func decodeStrictly(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func paramsOf(raw json.RawMessage) (model.Params, error) {
	values, err := record.DecodeRecord(raw)
	if err != nil {
		return model.Params{}, err
	}
	return model.NewParams(values)
}

func snapshotOf(raw json.RawMessage) (model.Snapshot, error) {
	values, err := record.DecodeRecord(raw)
	if err != nil {
		return model.Snapshot{}, err
	}
	return model.ParseSnapshot(values)
}

func relativeTruth(c golden.Case) (any, error) {
	var args struct {
		Config   json.RawMessage `json:"config"`
		Snapshot json.RawMessage `json:"snapshot"`
		Relative evidenceRows    `json:"relative"`
		Start    time.Time       `json:"start"`
		End      time.Time       `json:"end"`
		Outcome  bool            `json:"outcome"`
	}
	if err := decodeStrictly(c.Args, &args); err != nil {
		return nil, err
	}
	params, err := paramsOf(args.Config)
	if err != nil {
		return nil, err
	}
	snapshot, err := snapshotOf(args.Snapshot)
	if err != nil {
		return nil, err
	}
	out, err := Compute(params, Scope{
		Snapshot: snapshot, Registry: model.NewRegistry(snapshot), Evidence: args.Relative.evidence(),
		Start: args.Start, End: args.End, Outcome: args.Outcome,
	})
	if err != nil {
		return nil, err
	}
	return model.Document(out)
}

func TestParity_relative_truth(t *testing.T) {
	for _, name := range []string{"suite", "fuzz"} {
		t.Run(name, func(t *testing.T) {
			golden.Run(t, "testdata/golden/"+name+".jsonl.gz", map[string]func(golden.Case) (any, error){
				"relative_truth": relativeTruth,
			}, golden.CompareOptions{})
		})
	}
}
