package model

import "time"

const Composite = "composite"

type OIHistory struct {
	Window           string     `json:"window"`
	Series           int64      `json:"series"`
	InstrumentID     string     `json:"instrument_id"`
	Cohort           string     `json:"cohort"`
	Observations     int64      `json:"observations"`
	FirstObservation *time.Time `json:"first_observation"`
	LastObservation  *time.Time `json:"last_observation"`
	NativeSamples    int64      `json:"native_samples"`
	NativeLow        *float64   `json:"native_low"`
	NativeHigh       *float64   `json:"native_high"`
	NativeFirstEnd   *time.Time `json:"native_first_end"`
	NativeLastEnd    *time.Time `json:"native_last_end"`
	USDSamples       int64      `json:"usd_samples"`
	USDLow           *float64   `json:"usd_low"`
	USDHigh          *float64   `json:"usd_high"`
	USDFirstEnd      *time.Time `json:"usd_first_end"`
	USDLastEnd       *time.Time `json:"usd_last_end"`
	PairToleranceS   float64    `json:"pair_tolerance_s"`
	BasisSamples     int64      `json:"basis_samples"`
	BasisLow         *float64   `json:"basis_low"`
	BasisHigh        *float64   `json:"basis_high"`
	BasisFirst       *time.Time `json:"basis_first"`
	BasisLast        *time.Time `json:"basis_last"`
}

type OIEndpoint struct {
	Window          string     `json:"window"`
	Series          int64      `json:"series"`
	InstrumentID    string     `json:"instrument_id"`
	Cohort          string     `json:"cohort"`
	StartObservedAt *time.Time `json:"start_observed_at"`
	NativeStart     *float64   `json:"oi_native_start"`
	USDStart        *float64   `json:"oi_usd_start"`
	EndObservedAt   *time.Time `json:"end_observed_at"`
	NativeEnd       *float64   `json:"oi_native_end"`
	USDEnd          *float64   `json:"oi_usd_end"`
	EndMark         *float64   `json:"end_mark"`
	EndExact        *bool      `json:"end_exact"`
	EndBucketS      *int64     `json:"end_ts_bucket_s"`
	BasisBps        *float64   `json:"basis_bps"`
	BasisStartBps   *float64   `json:"basis_start_bps"`
	StartExact      *bool      `json:"start_exact"`
	StartBucketS    *int64     `json:"start_ts_bucket_s"`
}

type FundingVenue struct {
	Window            string     `json:"window"`
	InstrumentID      string     `json:"instrument_id"`
	SettledRate       *Dec       `json:"settled_rate"`
	SettledIntervalH  *Dec       `json:"settled_interval_h"`
	SettledAt         *time.Time `json:"settled_at"`
	SettledEq         *float64   `json:"settled_eq"`
	SettledExact      *bool      `json:"settled_exact"`
	EstimateRate      *Dec       `json:"estimate_rate"`
	EstimateIntervalH *Dec       `json:"estimate_interval_h"`
	EstimateAt        *time.Time `json:"estimate_at"`
	EstimateEq        *float64   `json:"estimate_eq"`
	EstimateExact     *bool      `json:"estimate_exact"`
	StartRate         *Dec       `json:"start_rate"`
	StartIntervalH    *Dec       `json:"start_interval_h"`
	StartAt           *time.Time `json:"start_at"`
	StartExact        *bool      `json:"start_exact"`
	Samples           int64      `json:"samples"`
	HistoryFirst      *time.Time `json:"history_first"`
	HistoryLast       *time.Time `json:"history_last"`
	NormalLow         *float64   `json:"normal_low"`
	NormalHigh        *float64   `json:"normal_high"`
}

func (r FundingVenue) Rate8h() *float64 {
	if r.EstimateEq == nil {
		return r.SettledEq
	}
	return r.EstimateEq
}

type FundingDispersion struct {
	Window       string     `json:"window"`
	Samples      int64      `json:"samples"`
	HistoryFirst *time.Time `json:"history_first"`
	HistoryLast  *time.Time `json:"history_last"`
	NormalLow    *float64   `json:"normal_low"`
	NormalHigh   *float64   `json:"normal_high"`
}

type FundingConfirmation struct {
	InstrumentID string     `json:"instrument_id"`
	Rate8h       *float64   `json:"rate_8h_eq"`
	AsOf         *time.Time `json:"as_of"`
	Confirmed    int64      `json:"confirmed"`
}

type LiquidationWindow struct {
	Window              string   `json:"window"`
	InstrumentID        string   `json:"instrument_id"`
	Observations        int64    `json:"observations"`
	LongCount           int64    `json:"long_count"`
	LongUSD             *float64 `json:"long_usd"`
	LongUSDMissing      int64    `json:"long_usd_missing"`
	LongNative          *float64 `json:"long_native"`
	LongNativeMissing   int64    `json:"long_native_missing"`
	ShortCount          int64    `json:"short_count"`
	ShortUSD            *float64 `json:"short_usd"`
	ShortUSDMissing     int64    `json:"short_usd_missing"`
	ShortNative         *float64 `json:"short_native"`
	ShortNativeMissing  int64    `json:"short_native_missing"`
	TotalUSD            *float64 `json:"total_usd"`
	TotalUSDMissing     int64    `json:"total_usd_missing"`
	FirstHalfCount      int64    `json:"first_half_count"`
	FirstHalfUSD        *float64 `json:"first_half_usd"`
	FirstHalfUSDMissing int64    `json:"first_half_usd_missing"`
}
