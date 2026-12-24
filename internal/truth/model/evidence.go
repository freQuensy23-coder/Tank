package model

type RelativeEvidence struct {
	Reference, BTC, ETH string
	References          []ReferencePrice
	Horizons            []RelativeHorizon
	Peers               []SectorReturn
}

type VolumeEvidence struct {
	Instruments []string
	Windows     []WindowVolume
	Normals     []VolumeNormal
	Buckets     []VolumeBucket
}

type OIEvidence struct {
	Instruments []string
	History     []OIHistory
	Endpoints   []OIEndpoint
}

type FundingEvidence struct {
	Instruments   []string
	Venues        []FundingVenue
	Dispersion    []FundingDispersion
	Confirmations []FundingConfirmation
	Liquidations  []LiquidationWindow
}

type FlowEvidence struct {
	Large []string
	Spot  []FlowWindow
	Perp  []FlowWindow
	Flips []FlowFlip
}

type Tiers struct {
	Window string
	USD    [3]*float64
}

type LiquidityEvidence struct {
	Books   []BookLiquidity
	Tiers   []BookTier
	Pairs   []BookPair
	TierUSD []Tiers
}

type SupplyEvidence struct {
	Inventory []SupplyInventory
	Pools     []SupplyPool
	Chains    []SupplyChain
}

type SeriesEvidence struct {
	Tickers []TickerVolume
	LeadLag []LeadLagBars
	Health  []SeriesHealth
}

type Evidence struct {
	Relative  RelativeEvidence
	Volume    VolumeEvidence
	OI        OIEvidence
	Funding   FundingEvidence
	Flow      FlowEvidence
	Liquidity LiquidityEvidence
	Supply    SupplyEvidence
	Series    SeriesEvidence
}

func pick[T any](rows []T, keep func(T) bool) (row T, found bool) {
	for _, r := range rows {
		if keep(r) {
			return r, true
		}
	}
	return row, false
}

func (e RelativeEvidence) Horizon(name string) (RelativeHorizon, bool) {
	return pick(e.Horizons, func(r RelativeHorizon) bool { return r.Name == name })
}

func (e RelativeEvidence) ReferenceOf(instrumentID string) (ReferencePrice, bool) {
	return pick(e.References, func(r ReferencePrice) bool { return r.InstrumentID == instrumentID })
}

func (e VolumeEvidence) Window(window, instrumentID string) (WindowVolume, bool) {
	return pick(e.Windows, func(r WindowVolume) bool { return r.Window == window && r.InstrumentID == instrumentID })
}

func (e VolumeEvidence) Normal(market, window string) (VolumeNormal, bool) {
	return pick(e.Normals, func(r VolumeNormal) bool { return r.Market == market && r.Window == window })
}

func (e OIEvidence) Endpoint(window, instrumentID string) (OIEndpoint, bool) {
	return pick(e.Endpoints, func(r OIEndpoint) bool { return r.Window == window && r.InstrumentID == instrumentID })
}

func (e OIEvidence) HistoryOf(window, instrumentID string) (OIHistory, bool) {
	return pick(e.History, func(r OIHistory) bool { return r.Window == window && r.InstrumentID == instrumentID })
}

func (e FundingEvidence) Venue(window, instrumentID string) (FundingVenue, bool) {
	return pick(e.Venues, func(r FundingVenue) bool { return r.Window == window && r.InstrumentID == instrumentID })
}

func (e FundingEvidence) DispersionOf(window string) (FundingDispersion, bool) {
	return pick(e.Dispersion, func(r FundingDispersion) bool { return r.Window == window })
}

func (e FundingEvidence) LiquidationsOf(window, instrumentID string) (LiquidationWindow, bool) {
	return pick(e.Liquidations, func(r LiquidationWindow) bool { return r.Window == window && r.InstrumentID == instrumentID })
}

func FlowRows(rows []FlowWindow, window string, previous bool) []FlowWindow {
	var found []FlowWindow
	for _, r := range rows {
		if r.Window == window && r.Previous == previous {
			found = append(found, r)
		}
	}
	return found
}

func (e LiquidityEvidence) BooksOf(window string) []BookLiquidity {
	var found []BookLiquidity
	for _, r := range e.Books {
		if r.Window == window {
			found = append(found, r)
		}
	}
	return found
}

func (e LiquidityEvidence) TiersOf(window string) []BookTier {
	var found []BookTier
	for _, r := range e.Tiers {
		if r.Window == window {
			found = append(found, r)
		}
	}
	return found
}

func (e LiquidityEvidence) TierUSDOf(window string) [3]*float64 {
	tiers, _ := pick(e.TierUSD, func(t Tiers) bool { return t.Window == window })
	return tiers.USD
}

func (e SupplyEvidence) InventoryOf(window string) (SupplyInventory, bool) {
	return pick(e.Inventory, func(r SupplyInventory) bool { return r.Window == window })
}

func (e SeriesEvidence) HealthOf(series, instrumentID string) []SeriesHealth {
	var found []SeriesHealth
	for _, r := range e.Health {
		if (series == "" || r.Series == series) && (instrumentID == "" || r.InstrumentID == instrumentID) {
			found = append(found, r)
		}
	}
	return found
}
