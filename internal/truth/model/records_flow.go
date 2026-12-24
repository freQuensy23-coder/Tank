package model

import "time"

const (
	MissingBuy         = 1
	MissingSell        = 2
	MissingSumSq       = 4
	MissingBuyUSD      = 8
	MissingSellUSD     = 16
	MissingSizeBuckets = 32

	MissingQuantities = MissingBuy | MissingSell | MissingSumSq
	MissingNotionals  = MissingBuyUSD | MissingSellUSD
)

type WindowVolume struct {
	Window       string   `json:"window"`
	InstrumentID string   `json:"instrument_id"`
	CurrentUSD   *float64 `json:"current_usd"`
	PreviousUSD  *float64 `json:"previous_usd"`
}

type VolumeNormal struct {
	Market     string   `json:"market"`
	Window     string   `json:"window"`
	Value      *float64 `json:"value"`
	Previous   *float64 `json:"previous"`
	Samples    int64    `json:"samples"`
	NormalLow  *float64 `json:"normal_low"`
	NormalHigh *float64 `json:"normal_high"`
}

type VolumeBucket struct {
	BucketStart time.Time `json:"bucket_start"`
	Venue       string    `json:"venue"`
	Minutes     int64     `json:"minutes"`
	Incomplete  int64     `json:"incomplete"`
	Missing     int64     `json:"missing"`
	Notional    float64   `json:"notional"`
}

type FlowCoverage struct {
	Expected   int64
	Minutes    int64
	Incomplete int64
	BoundaryOK bool
}

type FlowWindow struct {
	Window      string   `json:"window"`
	Previous    bool     `json:"previous"`
	Venue       string   `json:"venue"`
	Expected    int64    `json:"expected"`
	Minutes     int64    `json:"minutes"`
	Incomplete  int64    `json:"incomplete"`
	BoundaryOK  bool     `json:"boundary_ok"`
	Buy         float64  `json:"buy"`
	Sell        float64  `json:"sell"`
	SumSq       float64  `json:"sum_sq"`
	BuyUSD      float64  `json:"buy_usd"`
	SellUSD     float64  `json:"sell_usd"`
	LargeBuy    float64  `json:"large_buy"`
	LargeSell   float64  `json:"large_sell"`
	Missing     int64    `json:"missing"`
	Reasons     []string `json:"reasons"`
	LeftPieces  []string `json:"left_pieces"`
	RightPieces []string `json:"right_pieces"`
}

type FlowFlip struct {
	Window     string  `json:"window"`
	K          int64   `json:"k"`
	Venue      string  `json:"venue"`
	Expected   int64   `json:"expected"`
	Minutes    int64   `json:"minutes"`
	Incomplete int64   `json:"incomplete"`
	BoundaryOK bool    `json:"boundary_ok"`
	Buy        float64 `json:"buy"`
	Sell       float64 `json:"sell"`
	SumSq      float64 `json:"sum_sq"`
	Missing    int64   `json:"missing"`
}

func (r FlowWindow) Coverage() FlowCoverage {
	return FlowCoverage{r.Expected, r.Minutes, r.Incomplete, r.BoundaryOK}
}

func (r FlowFlip) Coverage() FlowCoverage {
	return FlowCoverage{r.Expected, r.Minutes, r.Incomplete, r.BoundaryOK}
}

func (c FlowCoverage) Complete() bool {
	return c.Minutes == c.Expected && c.Incomplete == 0 && c.BoundaryOK
}
