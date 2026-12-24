package model

import "time"

type BenchmarkReaction struct {
	Venue                *string    `json:"venue"`
	QuoteVolume24h       float64    `json:"quote_volume_24h"`
	PriceStart           *Dec       `json:"price_start"`
	PriceStartObservedAt *time.Time `json:"price_start_observed_at"`
	PriceEnd             *Dec       `json:"price_end"`
	PriceEndObservedAt   *time.Time `json:"price_end_observed_at"`
	RawReturn            *float64   `json:"r_raw"`
	Venues               int64      `json:"venues"`
}

type ReferencePrice struct {
	InstrumentID     string     `json:"instrument_id"`
	LastClose        *Dec       `json:"last_close"`
	LastCloseTime    *time.Time `json:"last_close_time"`
	HourlyClose      *Dec       `json:"hourly_close"`
	HourlyCloseTime  *time.Time `json:"hourly_close_time"`
	FlowVolumeNative *float64   `json:"flow_volume_native"`
	FlowDetail       *string    `json:"flow_detail"`
	AnchorTrade      *string    `json:"anchor_trade"`
	EntryTrade       *string    `json:"entry_trade"`
}

type SectorReturn struct {
	InstrumentID string   `json:"instrument_id"`
	Name         string   `json:"name"`
	PeerReturn   *float64 `json:"peer_return"`
}

type RelativeHorizon struct {
	Name                  string     `json:"name"`
	LengthS               float64    `json:"length_s"`
	BetaBTCPairs          int64      `json:"beta_btc_pairs"`
	BetaBTCOLS            *float64   `json:"beta_btc_ols"`
	BetaBTC               float64    `json:"beta_btc"`
	BetaETHPairs          int64      `json:"beta_eth_pairs"`
	BetaETHOLS            *float64   `json:"beta_eth_ols"`
	BetaETH               float64    `json:"beta_eth"`
	RawReturn             *float64   `json:"raw_return"`
	BTCReturn             *float64   `json:"btc_return"`
	ETHReturn             *float64   `json:"eth_return"`
	BTCAdjustedReturn     *float64   `json:"btc_adjusted_return"`
	ETHAdjustedReturn     *float64   `json:"eth_adjusted_return"`
	Measure               *float64   `json:"measure"`
	SampleCount           int64      `json:"sample_count"`
	HistoryQ025           *float64   `json:"history_q025"`
	HistoryQ25            *float64   `json:"history_q25"`
	HistoryQ75            *float64   `json:"history_q75"`
	HistoryQ975           *float64   `json:"history_q975"`
	Percentile            *float64   `json:"percentile"`
	HistoryFirstEnd       *time.Time `json:"history_first_end"`
	HistoryLastEnd        *time.Time `json:"history_last_end"`
	PriceFirstClose       *time.Time `json:"price_first_close"`
	PriceLastClose        *time.Time `json:"price_last_close"`
	HistoryResolutionS    *float64   `json:"history_resolution_s"`
	BTCFirstClose         *time.Time `json:"btc_first_close"`
	BTCLastClose          *time.Time `json:"btc_last_close"`
	BTCVolatility24h      *float64   `json:"btc_realized_vol_24h"`
	BTCReturn24hQ025      *float64   `json:"btc_return_24h_q025"`
	BTCReturn24hQ25       *float64   `json:"btc_return_24h_q25"`
	BTCReturn24hQ975      *float64   `json:"btc_return_24h_q975"`
	BTCVolatility24hQ025  *float64   `json:"btc_realized_vol_24h_q025"`
	BTCVolatility24hQ975  *float64   `json:"btc_realized_vol_24h_q975"`
	BTCReturn24hSamples   int64      `json:"btc_return_24h_samples"`
	BTCVolatility24hCount int64      `json:"btc_realized_vol_24h_samples"`
	Volatility24h         *float64   `json:"ref_realized_vol_24h"`
	Volatility24hQ025     *float64   `json:"ref_realized_vol_24h_q025"`
	Volatility24hQ975     *float64   `json:"ref_realized_vol_24h_q975"`
	Volatility24hSamples  int64      `json:"ref_realized_vol_24h_samples"`
	ReferenceHourlyFirst  *time.Time `json:"ref_hourly_first"`
	ReferenceHourlyLast   *time.Time `json:"ref_hourly_last"`
}

type LeadLagBars struct {
	InstrumentID string     `json:"instrument_id"`
	Bars         int64      `json:"bars"`
	Usable       bool       `json:"usable"`
	FirstExitAt  *time.Time `json:"first_exit_at"`
}
