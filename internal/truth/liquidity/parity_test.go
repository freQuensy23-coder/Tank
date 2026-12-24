package liquidity

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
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

type liquidityRows struct {
	Books   []model.BookLiquidity `json:"books"`
	Tiers   []tierRow             `json:"tiers"`
	Pairs   []model.BookPair      `json:"pairs"`
	TierUSD [][2]json.RawMessage  `json:"tier_usd"`
}

func (r *liquidityRows) evidence() (out model.LiquidityEvidence, err error) {
	if r == nil {
		return out, nil
	}
	out.Books, out.Pairs = r.Books, r.Pairs
	for _, t := range r.Tiers {
		out.Tiers = append(out.Tiers, model.BookTier{
			Window: t.Window, Venue: t.Venue, ObservedAt: t.ObservedAt, AskP1: t.AskP1,
			Slippage: [3]*float64{t.T1, t.T2, t.T3}, Split: [3]*float64{t.Split1, t.Split2, t.Split3},
		})
	}
	for _, row := range r.TierUSD {
		var tiers model.Tiers
		if err = json.Unmarshal(row[0], &tiers.Window); err != nil {
			return out, err
		}
		if err = json.Unmarshal(row[1], &tiers.USD); err != nil {
			return out, err
		}
		out.TierUSD = append(out.TierUSD, tiers)
	}
	return out, nil
}

type evidenceRows struct {
	Liquidity *liquidityRows `json:"liquidity"`
	Flow      struct {
		Large []string           `json:"large"`
		Spot  []model.FlowWindow `json:"spot"`
		Perp  []model.FlowWindow `json:"perp"`
		Flips []model.FlowFlip   `json:"flips"`
	} `json:"flow"`
	Funding struct {
		Dispersion    []model.FundingDispersion   `json:"dispersion"`
		Confirmations []model.FundingConfirmation `json:"confirmations"`
	} `json:"funding"`
	Relative struct {
		Horizons []model.RelativeHorizon `json:"horizons"`
	} `json:"relative"`
	Series seriesRows `json:"series"`
}

type seriesRows struct {
	LeadLag []model.LeadLagBars `json:"lead_lag"`
}

func (r evidenceRows) evidence() (model.Evidence, error) {
	liquidity, err := r.Liquidity.evidence()
	return model.Evidence{
		Liquidity: liquidity,
		Flow:      model.FlowEvidence{Large: r.Flow.Large, Spot: r.Flow.Spot, Perp: r.Flow.Perp, Flips: r.Flow.Flips},
		Funding:   model.FundingEvidence{Dispersion: r.Funding.Dispersion, Confirmations: r.Funding.Confirmations},
		Relative:  model.RelativeEvidence{Horizons: r.Relative.Horizons},
		Series:    model.SeriesEvidence{LeadLag: r.Series.LeadLag},
	}, err
}

type movement struct {
	Raw    *float64 `json:"r_raw"`
	Beyond *bool    `json:"beyond_normal"`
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

func liquidityTruth(c golden.Case) (any, error) {
	var args struct {
		Config   json.RawMessage `json:"config"`
		Window   string          `json:"window"`
		Start    time.Time       `json:"start"`
		End      time.Time       `json:"end"`
		Anchor   *time.Time      `json:"anchor"`
		Venues   []string        `json:"venues"`
		Moved    movement        `json:"moved"`
		Evidence evidenceRows    `json:"evidence"`
	}
	if err := decodeStrictly(c.Args, &args); err != nil {
		return nil, err
	}
	params, err := paramsOf(args.Config)
	if err != nil {
		return nil, err
	}
	evidence, err := args.Evidence.evidence()
	if err != nil {
		return nil, err
	}
	out, err := Compute(params, Scope{
		Window: args.Window, Start: args.Start, End: args.End, EventAnchor: args.Anchor, SpotVenues: args.Venues,
		Evidence: evidence.Liquidity, Flow: evidence.Flow, RawReturn: args.Moved.Raw, BeyondNormal: args.Moved.Beyond,
	})
	if err != nil {
		return nil, err
	}
	return model.Document(at128Digits(out))
}

const pythonDigits = 128

func at128Digits(l Liquidity) Liquidity {
	if l.Elasticity.NetFlow != nil {
		l.Elasticity.NetFlow = model.Ptr(pydec.Add(*l.Elasticity.NetFlow, model.Zero(), pythonDigits))
	}
	return l
}

type spotRow struct {
	Venues    []model.FlowVenue `json:"venues"`
	Composite struct {
		Volume *model.Dec `json:"volume"`
	} `json:"composite_max"`
	Cohort bool `json:"composite_cohort"`
	Top    struct {
		Venues []string `json:"venues"`
	} `json:"topn"`
	Direction *string `json:"direction"`
}

func spotsOf(rows [][2]json.RawMessage) (spots model.Ordered[model.Spot], cohorts map[string]bool, err error) {
	cohorts = map[string]bool{}
	for _, pair := range rows {
		var name string
		var row spotRow
		if err = json.Unmarshal(pair[0], &name); err != nil {
			return nil, nil, err
		}
		if err = decodeStrictly(pair[1], &row); err != nil {
			return nil, nil, err
		}
		cohorts[name] = row.Cohort
		spots = spots.Set(name, model.Spot{
			Venues: row.Venues, CompositeMax: model.CompositeFlow{Volume: row.Composite.Volume},
			Top: model.TopVenues{Venues: row.Top.Venues}, Direction: row.Direction,
		})
	}
	return spots, cohorts, nil
}

type enrichmentArgs struct {
	Config    json.RawMessage      `json:"config"`
	Snapshot  json.RawMessage      `json:"snapshot"`
	Window    string               `json:"window"`
	Start     time.Time            `json:"start"`
	End       time.Time            `json:"end"`
	LeadStart time.Time            `json:"lead_start"`
	Event     bool                 `json:"event"`
	Spots     [][2]json.RawMessage `json:"spots"`
	Moved     map[string]movement  `json:"moved"`
	Funding   struct {
		Perps      [][2]any   `json:"perps"`
		Dispersion *model.Dec `json:"dispersion"`
	} `json:"funding"`
	Evidence evidenceRows `json:"evidence"`
}

func enrichEvidence(c golden.Case) (any, error) {
	var args enrichmentArgs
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
	evidence, err := args.Evidence.evidence()
	if err != nil {
		return nil, err
	}
	spots, cohorts, err := spotsOf(args.Spots)
	if err != nil {
		return nil, err
	}
	var anchor *time.Time
	lead := args.Window
	if args.Event {
		anchor, lead = &args.LeadStart, model.Event
	}
	spot, _ := spots.Get(args.Window)
	short, _ := spots.Get(model.W15M)
	leading, _ := spots.Get(lead)
	out, err := Compute(params, Scope{
		Window: args.Window, Start: args.Start, End: args.End, EventAnchor: anchor, SpotVenues: spot.VenueNames(),
		Evidence: evidence.Liquidity, Flow: evidence.Flow, RawReturn: args.Moved[args.Window].Raw, BeyondNormal: args.Moved[args.Window].Beyond,
	})
	if err != nil {
		return nil, err
	}
	var funded []string
	for _, perp := range args.Funding.Perps {
		if perp[1] == true {
			funded = append(funded, perp[0].(string))
		}
	}
	out, normal, err := out.Enriched(params, Context{
		Window: args.Window, End: args.End, Evidence: evidence, CompleteVenues: short.VenueNames(), TopVenues: spot.Top.Venues,
		Dispersion8h: args.Funding.Dispersion, FundedPerps: funded,
	})
	if err != nil {
		return nil, err
	}
	compared := model.Ordered[cohortFields]{}
	for _, entry := range CompareCohorts(params, spots) {
		compared = compared.Set(entry.Key, cohortFields{entry.Value.CohortConsistent, entry.Value.CohortComparisons})
	}
	return model.Document(enrichment{
		Liquidity: at128Digits(out), Normal: shownNormal(normal),
		LeadLag: LeadLag(LeadScope{
			Window: lead, Start: args.LeadStart, End: args.End, Instruments: snapshot.Instruments, Bars: evidence.Series.LeadLag,
			RawReturn: args.Moved[lead].Raw, Direction: leading.Direction, HasCohort: cohorts[lead],
		}),
		Size:    SizeProfile(params, snapshot.Semantics, spot.VenueNames(), evidence.Flow, args.Window),
		Cohorts: compared,
	})
}

type normalFields struct {
	Range  any   `json:"funding_dispersion_normal_range_8h"`
	Beyond *bool `json:"funding_dispersion_beyond_normal"`
}

func shownNormal(n model.DispersionNormal) normalFields {
	if n.Range == nil {
		return normalFields{Beyond: n.Beyond}
	}
	return normalFields{n.Range, n.Beyond}
}

type cohortFields struct {
	Consistent  model.Ordered[bool]                   `json:"cohort_consistent"`
	Comparisons model.Ordered[model.CohortComparison] `json:"cohort_comparisons"`
}

type enrichment struct {
	Liquidity Liquidity                   `json:"liquidity"`
	LeadLag   model.LeadLag               `json:"lead_lag"`
	Normal    normalFields                `json:"normal"`
	Size      *model.SizeProfile          `json:"size_profile"`
	Cohorts   model.Ordered[cohortFields] `json:"cohorts"`
}

func leadLagSequence(c golden.Case) (any, error) {
	var args struct {
		Snapshot json.RawMessage `json:"snapshot"`
		Series   seriesRows      `json:"series"`
	}
	if err := decodeStrictly(c.Args, &args); err != nil {
		return nil, err
	}
	snapshot, err := snapshotOf(args.Snapshot)
	if err != nil {
		return nil, err
	}
	mover, exits := Sequence(snapshot.Instruments, args.Series.LeadLag)
	return model.Document(struct {
		Mover    string            `json:"first_mover"`
		Sequence []model.FirstExit `json:"sequence"`
	}{mover, exits})
}

func TestParity_liquidity(t *testing.T) {
	for _, name := range []string{"suite", "fuzz"} {
		t.Run(name, func(t *testing.T) {
			golden.Run(t, "testdata/golden/"+name+".jsonl.gz", map[string]func(golden.Case) (any, error){
				"liquidity_truth": liquidityTruth, "enrich_evidence": enrichEvidence, "lead_lag_sequence": leadLagSequence,
			}, golden.CompareOptions{})
		})
	}
}
