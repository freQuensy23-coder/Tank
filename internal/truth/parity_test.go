package truth

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/truth/condition"
	"github.com/freQuensy23-coder/Tank/internal/truth/flow"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
	"github.com/freQuensy23-coder/Tank/internal/truth/render"
)

type tierRow struct {
	Window     string    `json:"window"`
	Venue      string    `json:"venue"`
	ObservedAt time.Time `json:"observed_at"`
	AskP1      *float64  `json:"ask_p1"`
	T1         *float64  `json:"slippage_t1"`
	T2         *float64  `json:"slippage_t2"`
	T3         *float64  `json:"slippage_t3"`
	Split1     *float64  `json:"split_t1"`
	Split2     *float64  `json:"split_t2"`
	Split3     *float64  `json:"split_t3"`
}

type evidenceRows struct {
	Relative struct {
		Ref        *string                 `json:"ref"`
		BTC        *string                 `json:"btc"`
		ETH        *string                 `json:"eth"`
		References []model.ReferencePrice  `json:"references"`
		Horizons   []model.RelativeHorizon `json:"horizons"`
		Peers      []model.SectorReturn    `json:"peers"`
	} `json:"relative"`
	Volume struct {
		Instruments []string             `json:"instruments"`
		Windows     []model.WindowVolume `json:"windows"`
		Normals     []model.VolumeNormal `json:"normals"`
		Buckets     []model.VolumeBucket `json:"buckets"`
	} `json:"volume"`
	OI struct {
		Endpoints []model.OIEndpoint `json:"endpoints"`
		History   []model.OIHistory  `json:"history"`
	} `json:"oi"`
	Funding struct {
		Venues        []model.FundingVenue        `json:"venues"`
		Dispersion    []model.FundingDispersion   `json:"dispersion"`
		Confirmations []model.FundingConfirmation `json:"confirmations"`
		Liquidations  []model.LiquidationWindow   `json:"liquidations"`
	} `json:"funding"`
	Flow struct {
		Large []string           `json:"large"`
		Spot  []model.FlowWindow `json:"spot"`
		Perp  []model.FlowWindow `json:"perp"`
		Flips []model.FlowFlip   `json:"flips"`
	} `json:"flow"`
	Liquidity struct {
		Books   []model.BookLiquidity `json:"books"`
		Tiers   []tierRow             `json:"tiers"`
		Pairs   []model.BookPair      `json:"pairs"`
		TierUSD [][2]json.RawMessage  `json:"tier_usd"`
	} `json:"liquidity"`
	Supply struct {
		Inventory []model.SupplyInventory `json:"inventory"`
		Pools     []model.SupplyPool      `json:"pools"`
		Chains    []model.SupplyChain     `json:"chains"`
	} `json:"supply"`
	Series struct {
		Tickers []model.TickerVolume `json:"tickers"`
		LeadLag []model.LeadLagBars  `json:"lead_lag"`
		Health  []model.SeriesHealth `json:"health"`
	} `json:"series"`
}

func named(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

func (r evidenceRows) evidence(t testing.TB) model.Evidence {
	t.Helper()
	e := model.Evidence{
		Relative: model.RelativeEvidence{
			Reference: named(r.Relative.Ref), BTC: named(r.Relative.BTC), ETH: named(r.Relative.ETH),
			References: r.Relative.References, Horizons: r.Relative.Horizons, Peers: r.Relative.Peers,
		},
		Volume:    model.VolumeEvidence(r.Volume),
		OI:        model.OIEvidence{Endpoints: r.OI.Endpoints, History: r.OI.History},
		Funding:   model.FundingEvidence{Venues: r.Funding.Venues, Dispersion: r.Funding.Dispersion, Confirmations: r.Funding.Confirmations, Liquidations: r.Funding.Liquidations},
		Flow:      model.FlowEvidence(r.Flow),
		Liquidity: model.LiquidityEvidence{Books: r.Liquidity.Books, Pairs: r.Liquidity.Pairs},
		Supply:    model.SupplyEvidence(r.Supply),
		Series:    model.SeriesEvidence(r.Series),
	}
	for _, row := range r.Liquidity.Tiers {
		e.Liquidity.Tiers = append(e.Liquidity.Tiers, model.BookTier{
			Window: row.Window, Venue: row.Venue, ObservedAt: row.ObservedAt, AskP1: row.AskP1,
			Slippage: [3]*float64{row.T1, row.T2, row.T3}, Split: [3]*float64{row.Split1, row.Split2, row.Split3},
		})
	}
	for _, row := range r.Liquidity.TierUSD {
		var tiers model.Tiers
		decode(t, row[0], &tiers.Window)
		decode(t, row[1], &tiers.USD)
		e.Liquidity.TierUSD = append(e.Liquidity.TierUSD, tiers)
	}
	return e
}

func decode(t testing.TB, data []byte, target any) {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		t.Fatal(err)
	}
}

type recordedArgs struct {
	Config       json.RawMessage `json:"config"`
	Snapshot     json.RawMessage `json:"snapshot"`
	Evidence     evidenceRows    `json:"evidence"`
	Requirements []struct {
		Metric string `json:"metric"`
		Window string `json:"window"`
	} `json:"requirements"`
}

func inputOf(t testing.TB, c golden.Case) (flow.Input, []condexpr.Requirement) {
	t.Helper()
	var args recordedArgs
	decode(t, c.Args, &args)
	values, err := record.DecodeRecord(args.Config)
	if err != nil {
		t.Fatal(err)
	}
	params, err := model.NewParams(values)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := record.DecodeRecord(args.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := model.ParseSnapshot(raw)
	if err != nil {
		t.Fatal(err)
	}
	var requirements []condexpr.Requirement
	for _, r := range args.Requirements {
		requirements = append(requirements, condexpr.Requirement(r))
	}
	return flow.Input{Params: params, Snapshot: snapshot, Evidence: args.Evidence.evidence(t)}, requirements
}

func factsOf(in flow.Input) (map[string][]string, error) {
	m, err := condition.Measure(in, true)
	if err != nil {
		return nil, err
	}
	primary, err := m.Window(m.Primary)
	if err != nil {
		return nil, err
	}
	if !m.Anchored {
		m.Relative = m.Relative.WithoutEvent()
	}
	spot, _ := m.Spots.Get(m.Primary)
	texts := map[string][]string{}
	for _, move := range append(model.RiskOrder(), condition.SpotAbsorption, condition.Unknown) {
		facts, err := render.Facts(render.Scope{
			WindowState: primary, End: m.End, TokenID: in.Snapshot.TokenID, Spot: spot, Relative: m.Relative, MoveClass: move,
		})
		if err != nil {
			return nil, err
		}
		texts[move] = []string{}
		for _, fact := range facts {
			texts[move] = append(texts[move], fact.Text)
		}
	}
	return texts, nil
}

func replay(t *testing.T, path string) {
	t.Helper()
	golden.Run(t, path, map[string]func(golden.Case) (any, error){
		"market_truth": func(c golden.Case) (any, error) {
			in, _ := inputOf(t, c)
			truth, err := document(in)
			if err != nil {
				return nil, err
			}
			facts, err := factsOf(in)
			return map[string]any{"truth": truth, "facts": facts}, err
		},
		"condition_values": func(c golden.Case) (any, error) {
			in, requirements := inputOf(t, c)
			return condition.Values(in, requirements)
		},
	}, golden.CompareOptions{})
}

func TestParity_suite(t *testing.T) { replay(t, "testdata/golden/suite.jsonl.gz") }

func TestParity_compute_market_truth(t *testing.T) { replay(t, "testdata/golden/worlds.jsonl.gz") }

func TestParity_benchmark_token_and_distribution(t *testing.T) {
	replay(t, "testdata/golden/edges.jsonl.gz")
}

func TestParity_compute_condition_values(t *testing.T) {
	replay(t, "condition/testdata/golden/values.jsonl.gz")
}

func TestParity_benchmark_reaction(t *testing.T) {
	golden.Run(t, "testdata/golden/benchmark.jsonl.gz", map[string]func(golden.Case) (any, error){
		"benchmark": func(c golden.Case) (any, error) {
			var args struct {
				Row model.BenchmarkReaction `json:"row"`
			}
			decode(t, c.Args, &args)
			return benchmarkDocument(args.Row)
		},
	}, golden.CompareOptions{})
}
