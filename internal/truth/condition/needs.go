package condition

import (
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const defaultWindow = model.W1H

type domain int

const (
	noDomain domain = iota
	spotDomain
	interestDomain
	fundingDomain
	closeDomain
	confidenceDomain
	depthDomain
	stateDomain
	relativeDomain
)

func domainOf(metric string) domain {
	switch metric {
	case "spot.cohort.direction", "spot.cohort.cwb_buy", "spot.cohort.cwb_sell", "spot.classification":
		return spotDomain
	case "deriv.native_oi_chg_pct", "deriv.native_oi_vs_normal", "deriv.oi_class":
		return interestDomain
	case "deriv.funding_vs_normal":
		return fundingDomain
	case "price.close_vs_level":
		return closeDomain
	case "dc.class":
		return confidenceDomain
	case "liq.depth_p1_vs_pre", "liq.spread_ratio":
		return depthDomain
	case "mt.move_class", "mt.divergence_state":
		return stateDomain
	case "price.repricing_band", "price.vs_anchor_pct":
		return relativeDomain
	}
	return noDomain
}

func NeedsDirection(requirements []condexpr.Requirement) bool {
	return slices.ContainsFunc(requirements, func(r condexpr.Requirement) bool {
		d := domainOf(r.Metric)
		return d == stateDomain || d == relativeDomain
	})
}

type Needs struct {
	Relative, Baselines         bool
	Volume, OI, Funding, Supply []model.Window
	Flow, Flips, Liquidity      []model.Window
	OIHistory                   bool
	FundingState                bool
	LiquidityState              bool
	Tickers, Health, LeadLag    bool
}

func add(windows []model.Window, w model.Window) []model.Window {
	if _, listed := model.WindowOf(windows, w.Name); listed || w.Length <= 0 {
		return windows
	}
	return append(windows, w)
}

func lengthOf(s model.Snapshot, name string) time.Duration {
	if anchor := s.AnchorTime(); name == model.Event && anchor != nil {
		return s.Cutoff.Sub(*anchor)
	}
	w, _ := model.WindowOf(model.FixedWindows(), name)
	return w.Length
}

func primaryOf(s model.Snapshot) model.Window {
	if length := lengthOf(s, model.Event); length >= 15*time.Minute && length <= model.Day {
		return model.Window{Name: model.Event, Length: length}
	}
	return model.Window{Name: model.W4H, Length: model.DefaultLookback}
}

func windowName(r condexpr.Requirement) string {
	if r.Window == "" {
		return defaultWindow
	}
	return r.Window
}

func NeedsOf(s model.Snapshot, requirements []condexpr.Requirement) Needs {
	var n Needs
	primary := primaryOf(s)
	for _, r := range requirements {
		window := model.Window{Name: windowName(r), Length: lengthOf(s, windowName(r))}
		switch domainOf(r.Metric) {
		case spotDomain:
			n.Flow, n.Tickers = add(n.Flow, window), true
		case interestDomain:
			n.OI, n.OIHistory, n.Health = add(n.OI, window), n.OIHistory || window.Length > 0, true
		case fundingDomain:
			n.Funding, n.Health = add(n.Funding, window), true
		case closeDomain:
			n.Relative = true
		case relativeDomain:
			n.Relative, n.Baselines = true, true
		case confidenceDomain:
			n.Flow, n.OI, n.Tickers, n.Health = add(n.Flow, primary), add(n.OI, primary), true, true
		case depthDomain:
			n.Liquidity = add(n.Liquidity, model.FixedWindows()[0])
		case stateDomain:
			n.state(s, primary)
		}
	}
	return n
}

func (n *Needs) state(s model.Snapshot, primary model.Window) {
	n.Relative, n.Baselines, n.OIHistory, n.FundingState, n.LiquidityState = true, true, true, true, true
	n.Tickers, n.Health, n.LeadLag = true, true, true
	n.Volume, n.OI, n.Funding = add(n.Volume, primary), add(n.OI, primary), add(n.Funding, primary)
	n.Flips, n.Supply, n.Liquidity = add(n.Flips, primary), add(n.Supply, primary), add(n.Liquidity, primary)
	event := model.Window{Name: model.Event, Length: model.DefaultLookback}
	if s.AnchorTime() != nil {
		event.Length = lengthOf(s, model.Event)
	}
	for _, w := range append(model.FixedWindows(), event) {
		n.Flow = add(n.Flow, w)
	}
}
