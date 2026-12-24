package condition

import (
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/truth/flow"
	"github.com/freQuensy23-coder/Tank/internal/truth/liquidity"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
	"github.com/freQuensy23-coder/Tank/internal/truth/quality"
	"github.com/freQuensy23-coder/Tank/internal/truth/relative"
)

type Measured struct {
	flow.Input
	flow.SpotWindows
	Start, End time.Time
	Anchored   bool
	Relative   relative.Relative
}

type WindowState struct {
	model.Window
	Start       time.Time
	Derivatives model.Derivatives
	Liquidity   liquidity.Liquidity
	Supply      quality.Supply
	Features    Features
}

func Measure(in flow.Input, outcome bool) (Measured, error) {
	start, usable := in.Snapshot.Start()
	if !usable {
		return Measured{}, fault.Value("anchor must precede cutoff")
	}
	m := Measured{Input: in, Start: start, End: in.Snapshot.Cutoff, Anchored: in.Snapshot.AnchorTime() != nil}
	var err error
	if m.SpotWindows, err = in.SpotWindows(start, m.End); err != nil {
		return Measured{}, err
	}
	m.Relative, err = relative.Compute(in.Params, relative.Scope{
		Snapshot: in.Snapshot, Registry: model.NewRegistry(in.Snapshot), Evidence: in.Evidence.Relative,
		Start: start, End: m.End, Outcome: outcome,
	})
	return m, err
}

func (m Measured) Window(name string) (WindowState, error) {
	window, _ := model.WindowOf(m.Windows, name)
	s := WindowState{Window: window, Start: m.End.Add(-window.Length)}
	spot, _ := m.Spots.Get(name)
	short, _ := m.Spots.Get(model.W15M)
	moved, _ := m.Relative.Windows.Get(name)
	var err error
	if s.Derivatives, err = m.DerivativesTruth(name, s.Start, m.End); err != nil {
		return s, err
	}
	var anchor *time.Time
	if m.Anchored {
		anchor = &m.Start
	}
	if s.Liquidity, err = liquidity.Compute(m.Params, liquidity.Scope{
		Window: name, Start: s.Start, End: m.End, EventAnchor: anchor, SpotVenues: spot.VenueNames(),
		Evidence: m.Evidence.Liquidity, Flow: m.Evidence.Flow, RawReturn: moved.RawReturn, BeyondNormal: moved.BeyondNormal,
	}); err != nil {
		return s, err
	}
	if s.Supply, err = quality.InterpretSupply(m.Params, quality.SupplyScope{
		Window: name, Start: s.Start, End: m.End, Snapshot: m.Snapshot, Evidence: m.Evidence.Supply,
	}); err != nil {
		return s, err
	}
	s.Derivatives.LeadLag = m.leadLag(name)
	var normal model.DispersionNormal
	if s.Liquidity, normal, err = s.Liquidity.Enriched(m.Params, liquidity.Context{
		Window: name, End: m.End, Evidence: m.Evidence, CompleteVenues: short.VenueNames(), TopVenues: spot.Top.Venues,
		Dispersion8h: s.Derivatives.FundingDispersion8h, FundedPerps: funded(s.Derivatives.PerVenue),
	}); err != nil {
		return s, err
	}
	s.Derivatives.DispersionNormal = &normal
	s.Features, err = m.support(&s, spot)
	return s, err
}

func (m Measured) leadLag(name string) model.LeadLag {
	if m.Anchored {
		name = model.Event
	}
	spot, _ := m.Spots.Get(name)
	moved, _ := m.Relative.Windows.Get(name)
	return liquidity.LeadLag(liquidity.LeadScope{
		Window: name, Start: m.Start, End: m.End, Instruments: m.Snapshot.Instruments, Bars: m.Evidence.Series.LeadLag,
		RawReturn: moved.RawReturn, Direction: spot.Direction, HasCohort: spot.CompositeCohort != nil,
	})
}

func funded(venues []model.VenueDerivatives) []string {
	var ids []string
	for _, v := range venues {
		if v.Funding8h != nil {
			ids = append(ids, v.InstrumentID)
		}
	}
	return ids
}

func (m Measured) Select(s WindowState, confidence string) Selection {
	spot, _ := m.Spots.Get(s.Name)
	moved, _ := m.Relative.Windows.Get(s.Name)
	return SelectMove(m.Params, Market{
		Window: s.Window, Spot: spot, Derivatives: s.Derivatives, Features: s.Features, Liquidity: s.Liquidity,
		SupplyInEvidence: s.Supply.InEvidence == quality.InEvidence, Return: moved.Return, NormalRange: rangeOf(moved.NormalRange),
		RanUp: model.IsTrue(m.Relative.PreEventRunup.Flag), Confidence: confidence,
	})
}

func rangeOf(b *relative.Bounds) *model.Range {
	if b == nil {
		return nil
	}
	return &model.Range{Low: b[0], High: b[1]}
}
