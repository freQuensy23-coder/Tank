package condition

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/truth/liquidity"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

type givenChange struct {
	Change *float64  `json:"oi_native_chg_pct"`
	Normal []float64 `json:"native_normal_range"`
	Class  *string   `json:"oi_class"`
	USD    *float64  `json:"oi_usd_chg_pct"`
	Beyond *bool     `json:"usd_beyond"`
}

func (g givenChange) change() *model.OIChange {
	return &model.OIChange{NativeChange: g.Change, NativeNormalRange: g.Normal, Class: g.Class, USDChange: g.USD, USDBeyond: g.Beyond}
}

type givenSelection struct {
	Config json.RawMessage `json:"config"`
	Window string          `json:"window"`
	Start  time.Time       `json:"start"`
	Spot   struct {
		Signs          []int                `json:"signs"`
		Direction      *string              `json:"direction"`
		Classification string               `json:"classification"`
		SellMajority   *bool                `json:"sell_majority"`
		Consistent     [][2]json.RawMessage `json:"consistent"`
		Comparisons    [][4]json.RawMessage `json:"comparisons"`
		Profile        *struct {
			Share *float64 `json:"large_ticket_sell_share"`
		} `json:"profile"`
	} `json:"spot"`
	Deriv struct {
		Synchronized *givenChange `json:"synchronized"`
		PerVenue     []struct {
			Funding *string  `json:"funding_vs_normal"`
			Start   *float64 `json:"funding_start"`
			Class   *string  `json:"oi_class"`
			USD     *float64 `json:"oi_usd_chg_pct"`
		} `json:"per_venue"`
		Increments   *model.MarketIncrement `json:"increments"`
		FirstMover   string                 `json:"first_mover"`
		Liquidations struct {
			Long  *int64 `json:"long"`
			Short *int64 `json:"short"`
		} `json:"liquidations"`
		Features []*bool `json:"features"`
	} `json:"deriv"`
	Liquidity struct {
		Elasticity struct {
			Weak   *bool `json:"weak_response"`
			Excess *bool `json:"excess_response"`
		} `json:"elasticity"`
		Drop          *float64 `json:"depth_drop"`
		Lost          *bool    `json:"depth_majority_lost"`
		State         *string  `json:"liquidity_state"`
		SpreadRatio   *float64 `json:"spread_ratio"`
		Replenishment struct {
			Bursts      *int `json:"bursts"`
			Replenished *int `json:"replenished"`
			Resilient   *int `json:"resilient_bursts"`
		} `json:"replenishment"`
		Fragmentation struct {
			Gap       *bool `json:"persistent_gap"`
			Beyond    *bool `json:"funding_beyond_normal"`
			Flips     *bool `json:"top_sign_flips"`
			Validated *bool `json:"validated"`
			Closed    bool  `json:"gap_closed_quickly"`
		} `json:"fragmentation"`
	} `json:"liquidity"`
	Supply   string `json:"supply"`
	Relative struct {
		Return *float64  `json:"relative_return"`
		Normal []float64 `json:"normal_range"`
		RanUp  *bool     `json:"ran_up"`
	} `json:"relative"`
	Confidence string `json:"confidence"`
}

func into(t *testing.T, data []byte, target any) {
	t.Helper()
	if err := json.Unmarshal(data, target); err != nil {
		t.Fatal(err)
	}
}

func total(n *int64) *model.Dec {
	if n == nil {
		return nil
	}
	return model.Ptr(pydec.FromInt(*n))
}

func (g givenSelection) spot(t *testing.T) model.Spot {
	spot := model.Spot{
		Direction: g.Spot.Direction, Classification: g.Spot.Classification, ExactMajority: &model.ExactMajority{Sell: g.Spot.SellMajority},
	}
	for _, sign := range g.Spot.Signs {
		spot.Venues = append(spot.Venues, model.FlowVenue{Sign: sign})
	}
	for _, row := range g.Spot.Consistent {
		var name string
		var valid bool
		into(t, row[0], &name)
		into(t, row[1], &valid)
		spot.CohortConsistent = spot.CohortConsistent.Set(name, valid)
	}
	for _, row := range g.Spot.Comparisons {
		var name string
		c := model.CohortComparison{Current: &model.CompositeFlow{}, Other: &model.CompositeFlow{}}
		into(t, row[0], &name)
		into(t, row[1], &c.Current.Sign)
		into(t, row[2], &c.Other.Sign)
		into(t, row[3], &c.ShareMajority)
		spot.CohortComparisons = spot.CohortComparisons.Set(name, c)
	}
	if g.Spot.Profile != nil {
		spot.SizeProfile = &model.SizeProfile{LargeSellShare: g.Spot.Profile.Share}
	}
	return spot
}

func (g givenSelection) derivatives(t *testing.T) model.Derivatives {
	d := model.Derivatives{LeadLag: model.LeadLag{FirstMover: g.Deriv.FirstMover}}
	d.Liquidations.Complete = model.SideTotals{Long: total(g.Deriv.Liquidations.Long), Short: total(g.Deriv.Liquidations.Short)}
	if g.Deriv.Synchronized != nil {
		d.Synchronized = g.Deriv.Synchronized.change()
	}
	for _, v := range g.Deriv.PerVenue {
		venue := model.VenueDerivatives{FundingVersusNormal: v.Funding, OIChange: givenChange{Class: v.Class, USD: v.USD}.change()}
		if v.Start != nil {
			start, err := num.FromFloat(*v.Start)
			if err != nil {
				t.Fatal(err)
			}
			venue.FundingStart = &start
		}
		d.PerVenue = append(d.PerVenue, venue)
	}
	if g.Deriv.Increments != nil {
		d.IncrementalShare = &model.IncrementalShare{IncrementUSD: *g.Deriv.Increments}
	}
	return d
}

func (g givenSelection) features() Features {
	f := g.Deriv.Features
	return Features{
		SpotVolumeUp: f[0], SpotVolumeWithin: f[1], PerpVolumeUp: f[2], PerpTakerBuy: f[3], BasisWithin: f[4], BasisWidening: f[5],
		FundingRising: f[6], LiquidationsFirstHalf: f[7], LargeTicketBuyMajority: f[8], LargeTicketsMinority: f[9],
		LargeTicketSellShareRising: f[10], ExchangeInflows: f[11], LocalizedInventoryTransfer: f[12], AskDepthBuilding: f[13], AskReplenishment: f[14],
	}
}

func (g givenSelection) books() liquidity.Liquidity {
	l, given := liquidity.Liquidity{}, g.Liquidity
	l.Elasticity.WeakResponse, l.Elasticity.ExcessResponse = given.Elasticity.Weak, given.Elasticity.Excess
	l.DepthDrop, l.DepthMajorityLost, l.State, l.SpreadRatio = given.Drop, given.Lost, given.State, given.SpreadRatio
	l.Replenishment.Bursts, l.Replenishment.Replenished, l.Replenishment.Resilient = given.Replenishment.Bursts, given.Replenishment.Replenished, given.Replenishment.Resilient
	if torn := given.Fragmentation; torn.Validated != nil {
		l.Enrichment = &liquidity.Enrichment{Fragmentation: liquidity.Fragmentation{
			PersistentGap: torn.Gap, FundingBeyondNormal: torn.Beyond, TopSignFlips: torn.Flips, Validated: *torn.Validated, GapClosedQuickly: torn.Closed,
		}}
	}
	return l
}

func TestParity_select_move(t *testing.T) {
	golden.Run(t, "testdata/golden/moves.jsonl.gz", map[string]func(golden.Case) (any, error){
		"select_move": func(c golden.Case) (any, error) {
			var g givenSelection
			into(t, c.Args, &g)
			config, err := record.DecodeRecord(g.Config)
			if err != nil {
				return nil, err
			}
			params, err := model.NewParams(config)
			if err != nil {
				return nil, err
			}
			m := Market{
				Window: model.Window{Name: g.Window, Length: cutoff.Sub(g.Start)}, Spot: g.spot(t), Derivatives: g.derivatives(t), Features: g.features(),
				Liquidity: g.books(), SupplyInEvidence: g.Supply == "TRUE", Return: g.Relative.Return, RanUp: model.IsTrue(g.Relative.RanUp),
				Confidence: g.Confidence,
			}
			if len(g.Relative.Normal) == 2 {
				m.NormalRange = &model.Range{Low: g.Relative.Normal[0], High: g.Relative.Normal[1]}
			}
			return documentOf(SelectMove(params, m))
		},
	}, golden.CompareOptions{})
}

var cutoff = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func seconds(windows []model.Window) map[string]any {
	out := map[string]any{}
	for _, w := range windows {
		out[w.Name] = model.Seconds(w.Length)
	}
	return out
}

func TestParity_condition_windows(t *testing.T) {
	golden.Run(t, "testdata/golden/needs.jsonl.gz", map[string]func(golden.Case) (any, error){
		"condition_needs": func(c golden.Case) (any, error) {
			var args struct {
				Cutoff       time.Time `json:"cutoff"`
				Anchor       *string   `json:"anchor"`
				Requirements []struct {
					Metric string `json:"metric"`
					Window string `json:"window"`
				} `json:"requirements"`
			}
			into(t, c.Args, &args)
			raw := record.Record{"cutoff": args.Cutoff.Format(time.RFC3339Nano)}
			if args.Anchor != nil {
				raw["anchor"] = record.Record{"ts": *args.Anchor}
			}
			snapshot, err := model.ParseSnapshot(raw)
			if err != nil {
				return nil, err
			}
			var asked []condexpr.Requirement
			for _, r := range args.Requirements {
				asked = append(asked, condexpr.Requirement(r))
			}
			n := NeedsOf(snapshot, asked)
			return map[string]any{
				"oi": []any{seconds(n.OI), n.OIHistory}, "funding": []any{seconds(n.Funding), n.FundingState},
				"flow": []any{seconds(n.Flow), seconds(n.Flips)}, "liquidity": []any{seconds(n.Liquidity), n.LiquidityState},
				"supply": seconds(n.Supply),
				"series": map[string]any{"tickers": n.Tickers, "health": n.Health, "lead_lag": n.LeadLag},
			}, nil
		},
	}, golden.CompareOptions{IntEqFloat: true})
}
