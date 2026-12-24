package model

import "time"

type BookLiquidity struct {
	Window           string      `json:"window"`
	Venue            string      `json:"venue"`
	Books            int64       `json:"books"`
	LatestAt         *time.Time  `json:"latest_at"`
	LatestSpread     *float64    `json:"latest_spread"`
	LatestBid        *float64    `json:"latest_bid"`
	LatestAsk        *float64    `json:"latest_ask"`
	LatestBidNative  *float64    `json:"latest_bid_native"`
	LatestAskNative  *float64    `json:"latest_ask_native"`
	LatestCovered    *string     `json:"latest_covered"`
	PreBooks         int64       `json:"pre_books"`
	PreBid           *float64    `json:"pre_bid"`
	PreAsk           *float64    `json:"pre_ask"`
	PreBidNative     *float64    `json:"pre_bid_native"`
	PreAskNative     *float64    `json:"pre_ask_native"`
	PreNativeMissing int64       `json:"pre_native_missing"`
	PreDepth         *float64    `json:"pre_depth"`
	PreSpread        *float64    `json:"pre_spread"`
	WindowBid        *float64    `json:"window_bid"`
	WindowAsk        *float64    `json:"window_ask"`
	Bars             int64       `json:"bars"`
	Bursts           int64       `json:"bursts"`
	Replenished      int64       `json:"replenished"`
	ResilientBursts  int64       `json:"resilient_bursts"`
	BurstAt          []time.Time `json:"burst_at"`
	BurstReplenished []*bool     `json:"burst_replenished"`
	BurstRecoveryS   []*float64  `json:"burst_recovery_s"`
	BurstResilient   []*bool     `json:"burst_resilient"`
	AskBuilding      *bool       `json:"ask_building"`
	AskTestableBars  int64       `json:"ask_testable_bars"`
	AskRecoveredBars int64       `json:"ask_recovered_bars"`
}

type AskLadder struct {
	Venue      string    `json:"venue"`
	ObservedAt time.Time `json:"observed_at"`
	AskP1      *float64  `json:"ask_p1"`
	AskImpact  *string   `json:"ask_impact"`
}

type BookTier struct {
	Window     string
	Venue      string
	ObservedAt time.Time
	AskP1      *float64
	Slippage   [3]*float64
	Split      [3]*float64
}

type BookPair struct {
	A          string `json:"a_venue"`
	B          string `json:"b_venue"`
	Problem    int64  `json:"problem"`
	Persistent bool   `json:"persistent"`
	Closed     bool   `json:"closed"`
	Confirmed  bool   `json:"confirmed"`
}

type SupplyInventory struct {
	Window             string     `json:"window"`
	CurrentAt          *time.Time `json:"current_at"`
	PreviousAt         *time.Time `json:"previous_at"`
	FirstAt            *time.Time `json:"first_at"`
	ObservedBalances   *int64     `json:"observed_balances"`
	CompleteBalances   int64      `json:"complete_balances"`
	ComparableBalances int64      `json:"comparable_balances"`
	Base               *Dec       `json:"base"`
	Total              *Dec       `json:"total"`
	Change             *Dec       `json:"change"`
	Pct                *float64   `json:"pct"`
	Samples            int64      `json:"samples"`
	NormalLow          *float64   `json:"normal_low"`
	NormalHigh         *float64   `json:"normal_high"`
	Venues             []*string  `json:"venues"`
	ChainIDs           []*int64   `json:"chainids"`
	Contracts          []*string  `json:"contracts"`
	QtyNative          []Dec      `json:"qty_native"`
	ChgNative          []Dec      `json:"chg_native"`
	ChgPct             []*float64 `json:"chg_pct"`
}

type SupplyPool struct {
	PoolID string   `json:"pool_id"`
	Chg24h *float64 `json:"chg_24h"`
}

type SupplyChain struct {
	Chain        string    `json:"chain"`
	ObservedAt   time.Time `json:"observed_at"`
	Reason       *string   `json:"reason"`
	SupplyUSD    *Dec      `json:"supply_usd"`
	SupplyChg24h *Dec      `json:"supply_chg_24h"`
	SupplyChg7d  *Dec      `json:"supply_chg_7d"`
}

func (r SupplyChain) Available() bool { return r.Reason == nil }

type TickerVolume struct {
	InstrumentID string    `json:"instrument_id"`
	ObservedAt   time.Time `json:"observed_at"`
	VolumeNative *Dec      `json:"volume_native"`
}

const (
	SeriesKlines       = "klines"
	SeriesFlowBars     = "flow_bars"
	SeriesBooks        = "books"
	SeriesOI           = "oi"
	SeriesFunding      = "funding"
	SeriesTickers      = "tickers"
	SeriesLiquidations = "liquidations"

	FundingSettled  = "SETTLED"
	FundingEstimate = "CURRENT_ESTIMATE"
)

type SeriesHealth struct {
	Series       string     `json:"series"`
	InstrumentID string     `json:"instrument_id"`
	MetricKey    string     `json:"metric_key"`
	Kind         string     `json:"kind"`
	Rows         int64      `json:"rows"`
	LastAt       *time.Time `json:"last_at"`
	LastExact    bool       `json:"last_exact"`
	LastBucketS  *int64     `json:"last_ts_bucket_s"`
	LastInterval *float64   `json:"last_interval_h"`
	ValidAt      *time.Time `json:"valid_at"`
	USDVolume    *float64   `json:"usd_volume"`
}

func (r SeriesHealth) IsBar() bool {
	return r.Series == SeriesKlines || r.Series == SeriesFlowBars
}
