package condition

import (
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const notEstimable = "NOT_ESTIMABLE"

type VolumeMeasure struct {
	Value       *float64  `json:"value"`
	Previous    *float64  `json:"previous"`
	NormalRange []float64 `json:"normal_range" absent:"null"`
	Unit        string    `json:"unit"`
	Window      string    `json:"window"`
	Reason      *string   `json:"reason"`
}

type Features struct {
	SpotVolumeUp               *bool         `json:"spot_volume_up_beyond_normal"`
	SpotVolumeWithin           *bool         `json:"spot_volume_within_normal"`
	SpotVolume                 VolumeMeasure `json:"spot_volume"`
	PerpVolumeUp               *bool         `json:"perp_volume_up_beyond_normal"`
	PerpVolumeWithin           *bool         `json:"perp_volume_within_normal"`
	PerpVolume                 VolumeMeasure `json:"perp_volume"`
	PerpTakerBuy               *bool         `json:"perp_taker_flow_buy"`
	BasisWithin                *bool         `json:"basis_within_normal"`
	BasisWidening              *bool         `json:"basis_widening"`
	FundingRising              *bool         `json:"funding_rising"`
	LiquidationsFirstHalf      *bool         `json:"liquidations_first_half_majority"`
	LargeTicketBuyMajority     *bool         `json:"large_ticket_buy_majority"`
	LargeTicketsMinority       *bool         `json:"large_tickets_minority"`
	LargeTicketSellShareRising *bool         `json:"large_ticket_sell_share_rising"`
	ExchangeInflows            *bool         `json:"exchange_inflows"`
	LocalizedInventoryTransfer *bool         `json:"localized_inventory_transfer"`
	AskDepthBuilding           *bool         `json:"ask_depth_building"`
	AskReplenishment           *bool         `json:"ask_replenishment"`
}

func (m Measured) support(s *WindowState, spot model.Spot) (Features, error) {
	var f Features
	f.SpotVolumeUp, f.SpotVolumeWithin, f.SpotVolume = m.volume(model.MarketSpot, s.Name)
	f.PerpVolumeUp, f.PerpVolumeWithin, f.PerpVolume = m.volume("PERP", s.Name)
	venues := s.Derivatives.PerVenue
	f.PerpTakerBuy = m.perpSupport(s.Name, venues)
	widening, rising, usual := make([]*bool, len(venues)), make([]*bool, len(venues)), make([]*bool, len(venues))
	for i := range venues {
		v := &venues[i]
		m.basis(s.Name, v)
		var err error
		if v.FundingRising, err = fundingRising(*v); err != nil {
			return f, err
		}
		widening[i], rising[i] = v.BasisWidening, v.FundingRising
		if v.BasisVersusNormal != nil {
			usual[i] = model.Ptr(*v.BasisVersusNormal == model.Inside)
		}
	}
	f.BasisWidening, f.FundingRising = anyKnown(widening), anyKnown(rising)
	if !slices.Contains(usual, nil) {
		f.BasisWithin = model.Ptr(len(venues) > 0 && !slices.ContainsFunc(usual, model.IsFalse))
	}
	f.LiquidationsFirstHalf = m.firstHalfMajority(s.Name, venues)
	if p := spot.SizeProfile; p != nil {
		f.LargeTicketBuyMajority, f.LargeTicketsMinority, f.LargeTicketSellShareRising = p.LargeBuyMajority, p.LargeMinority, p.SellShareRising
	}
	flows := s.Supply.Flows
	if inventory := s.Supply.ExchangeInventory.Inventory; inventory != nil && inventory.Change24h != nil {
		f.ExchangeInflows = model.Ptr(inventory.Change24h.Sign() > 0)
	} else if len(flows) > 0 {
		f.ExchangeInflows = model.Ptr(slices.ContainsFunc(flows, reachesExchange))
	}
	if len(flows) > 0 {
		f.LocalizedInventoryTransfer = model.Ptr(slices.ContainsFunc(flows, func(r record.Record) bool {
			return r["class"] == "CEX_CUSTODY_MIGRATION"
		}))
	}
	f.AskDepthBuilding, f.AskReplenishment = askSupport(m.Evidence.Liquidity.BooksOf(s.Name))
	return f, nil
}

func (m Measured) volume(market, window string) (up, within *bool, measure VolumeMeasure) {
	measure = VolumeMeasure{Unit: "NATIVE_TOKEN", Window: window, Reason: model.Ptr(notEstimable)}
	r, _ := m.Evidence.Volume.Normal(market, window)
	measure.Value, measure.Previous = r.Value, r.Previous
	if r.NormalLow == nil || r.NormalHigh == nil {
		return nil, nil, measure
	}
	normal := model.Range{Low: *r.NormalLow, High: *r.NormalHigh}
	measure.NormalRange = normal.List()
	if r.Value == nil {
		return nil, nil, measure
	}
	measure.Reason = nil
	if r.Previous != nil {
		up = model.Ptr(*r.Value > *r.Previous && *r.Value > normal.High)
	}
	return up, model.Within(r.Value, &normal), measure
}

func (m Measured) perpSupport(window string, venues []model.VenueDerivatives) *bool {
	flows := model.FlowRows(m.Evidence.Flow.Perp, window, false)
	cvd, squares, complete := model.Zero(), model.Zero(), len(venues) > 0
	for i := range venues {
		v := &venues[i]
		v.VenueSupport = &model.VenueSupport{VolumeReason: model.Ptr(model.Incomplete)}
		if volume, _ := m.Evidence.Volume.Window(window, v.InstrumentID); volume.CurrentUSD != nil {
			v.VolumeUSD, v.VolumeReason = volume.CurrentUSD, nil
		}
		at := slices.IndexFunc(flows, func(r model.FlowWindow) bool { return r.Venue == v.InstrumentID })
		if at < 0 || !m.aggressorKnown(*v) || !flows[at].Coverage().Complete() || flows[at].Missing&model.MissingQuantities != 0 {
			complete = false
			continue
		}
		buy, sell := model.FromFloat(flows[at].Buy), model.FromFloat(flows[at].Sell)
		v.TakerBuyShare = model.Ratio(&buy, model.Ptr(num.Add(buy, sell)))
		cvd, squares = num.Add(cvd, num.Sub(buy, sell)), num.Add(squares, model.FromFloat(flows[at].SumSq))
	}
	if !complete {
		return nil
	}
	return model.Ptr(m.Params.FlowSign(cvd, squares) == model.Buy)
}

func (m Measured) aggressorKnown(v model.VenueDerivatives) bool {
	return slices.ContainsFunc(m.Snapshot.Semantics, func(s model.Semantic) bool {
		return s.MetricFamily == "aggressor" && s.Venue == v.Venue && s.MarketType != model.MarketSpot &&
			(s.InstrumentID == "" || s.InstrumentID == v.InstrumentID)
	})
}

func (m Measured) basis(window string, v *model.VenueDerivatives) {
	history, _ := m.Evidence.OI.HistoryOf(window, v.InstrumentID)
	if history.BasisLow != nil && history.BasisHigh != nil && m.Params.HistoryUsable(history.BasisFirst, history.BasisLast) {
		normal := model.Range{Low: *history.BasisLow, High: *history.BasisHigh}
		v.BasisNormalRange = normal.List()
		switch {
		case v.BasisBps == nil:
		case *v.BasisBps > normal.High:
			v.BasisVersusNormal = model.Ptr(model.Above)
		case *v.BasisBps < normal.Low:
			v.BasisVersusNormal = model.Ptr(model.Below)
		default:
			v.BasisVersusNormal = model.Ptr(model.Inside)
		}
	}
	if endpoint, _ := m.Evidence.OI.Endpoint(window, v.InstrumentID); v.BasisBps != nil && endpoint.BasisStartBps != nil {
		v.BasisWidening = model.Ptr(*v.BasisBps > *endpoint.BasisStartBps)
	}
}

func fundingRising(v model.VenueDerivatives) (*bool, error) {
	if v.FundingStart == nil || v.FundingStartIntervalH == nil || v.FundingStartIntervalH.IsZero() || v.Funding8h == nil {
		return nil, nil
	}
	before, err := num.Div(num.Mul(*v.FundingStart, pydec.FromInt(8)), *v.FundingStartIntervalH)
	if err != nil {
		return nil, err
	}
	return model.Ptr(v.Funding8h.Cmp(before) > 0), nil
}

func anyKnown(flags []*bool) *bool {
	if !slices.ContainsFunc(flags, func(b *bool) bool { return b != nil }) {
		return nil
	}
	return model.Ptr(slices.ContainsFunc(flags, model.IsTrue))
}

func (m Measured) firstHalfMajority(window string, venues []model.VenueDerivatives) *bool {
	first, total, known := model.Zero(), model.Zero(), false
	for i, v := range venues {
		if slices.ContainsFunc(venues[:i], func(o model.VenueDerivatives) bool { return o.InstrumentID == v.InstrumentID }) {
			continue
		}
		r, found := m.Evidence.Funding.LiquidationsOf(window, v.InstrumentID)
		if v.LiqCoverage != model.LiquidationsComplete || !found {
			continue
		}
		if r.TotalUSDMissing != 0 {
			return nil
		}
		known = true
		if r.FirstHalfUSD != nil {
			first = num.Add(first, model.FromFloat(*r.FirstHalfUSD))
		}
		if r.TotalUSD != nil {
			total = num.Add(total, model.FromFloat(*r.TotalUSD))
		}
	}
	if !known {
		return nil
	}
	return model.StrictMajority(&first, &total)
}

func reachesExchange(flow record.Record) bool {
	switch flow["class"] {
	case "TREASURY_INTERNAL", "MM_INVENTORY", "UNLOCK_DISTRIBUTION":
		return flow["reaches_exchange"] == true || flow["to_exchange"] == true
	}
	return false
}

func askSupport(books []model.BookLiquidity) (building, replenished *bool) {
	flags, testable, recovered := make([]*bool, len(books)), false, false
	for i, r := range books {
		flags[i] = r.AskBuilding
		testable, recovered = testable || r.AskTestableBars != 0, recovered || r.AskRecoveredBars != 0
	}
	if testable {
		replenished = &recovered
	}
	return anyKnown(flags), replenished
}
