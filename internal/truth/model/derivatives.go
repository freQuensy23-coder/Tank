package model

import (
	"time"

	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	OIRealNative  = "REAL_NATIVE"
	OIPriceMarkup = "PRICE_MARKUP"
	OIMixed       = "MIXED"

	LiquidationsComplete     = "COMPLETE"
	LiquidationsSampled      = "SAMPLED"
	LiquidationsUnknown      = "UNKNOWN"
	LiquidationsNotSupported = "NOT_SUPPORTED"

	Above  = "ABOVE"
	Below  = "BELOW"
	Inside = "WITHIN"

	MoverUnknown = "UNKNOWN"
)

type OIDecomposition struct {
	Position      *Dec     `json:"position"`
	Markup        *Dec     `json:"markup"`
	Interaction   *Dec     `json:"interaction"`
	PositionShare *float64 `json:"pos_share"`
	Reason        string   `json:"reason,omitempty"`
	Detail        string   `json:"detail,omitempty"`
}

type OIChange struct {
	RequestedWindowS    float64            `json:"requested_window_duration_s"`
	ObservedWindowS     float64            `json:"observed_window_duration_s"`
	NativeVersusNormal  *string            `json:"native_oi_vs_normal"`
	Precision           *string            `json:"precision"`
	NativeStart         *float64           `json:"oi_native_start"`
	NativeEnd           *float64           `json:"oi_native_end"`
	NativeChange        *float64           `json:"oi_native_chg_pct"`
	USDStart            *float64           `json:"oi_usd_start"`
	USDEnd              *float64           `json:"oi_usd_end"`
	USDChange           *float64           `json:"oi_usd_chg_pct"`
	USDReason           *string            `json:"oi_usd_reason"`
	USDDetail           *string            `json:"oi_usd_detail"`
	Decomposition       OIDecomposition    `json:"decomposition"`
	Class               *string            `json:"oi_class"`
	ClassificationReady bool               `json:"classification_ready"`
	NativeNormalRange   []float64          `json:"native_normal_range" absent:"null"`
	USDNormalRange      []float64          `json:"usd_normal_range" absent:"null"`
	NativeBeyond        *bool              `json:"native_beyond"`
	USDBeyond           *bool              `json:"usd_beyond"`
	StartObservedAt     timeprec.Timestamp `json:"start_observed_at"`
	EndObservedAt       timeprec.Timestamp `json:"end_observed_at"`
	Venues              []string           `json:"venues,omitempty"`
}

type OIUnavailable struct {
	Class        *string  `json:"oi_class"`
	NativeStart  *float64 `json:"oi_native_start"`
	NativeEnd    *float64 `json:"oi_native_end"`
	NativeChange *float64 `json:"oi_native_chg_pct"`
	USDStart     *float64 `json:"oi_usd_start"`
	USDEnd       *float64 `json:"oi_usd_end"`
	USDChange    *float64 `json:"oi_usd_chg_pct"`
	Reason       string   `json:"reason"`
	Detail       *string  `json:"detail"`
}

type LiquidationCapture struct {
	Start           *string `json:"start"`
	ObservedThrough *string `json:"observed_through"`
	Complete        bool    `json:"complete"`
	Reason          *string `json:"reason"`
}

type VenueRef struct {
	Venue string `json:"venue"`
}

type VenueDerivatives struct {
	Venue        string   `json:"venue"`
	InstrumentID string   `json:"instrument_id"`
	Coverage     VenueRef `json:"coverage"`
	*OIChange
	*OIUnavailable
	FundingSettled          *Dec               `json:"funding_settled_last"`
	FundingSettledIntervalH *Dec               `json:"funding_settled_interval_h"`
	FundingSettledAt        timeprec.Timestamp `json:"funding_settled_last_observed_at" stamp:"bare"`
	FundingEstimateAt       timeprec.Timestamp `json:"funding_estimate_observed_at" stamp:"bare"`
	FundingEstimate         *Dec               `json:"funding_estimate"`
	FundingEstimateInterval *Dec               `json:"funding_estimate_interval_h"`
	IntervalH               *Dec               `json:"interval_h"`
	Funding8h               *Dec               `json:"funding_8h_eq"`
	Funding8hKind           string             `json:"funding_8h_kind"`
	FundingSettled8h        *Dec               `json:"funding_settled_8h_eq"`
	FundingEstimate8h       *Dec               `json:"funding_estimate_8h_eq"`
	FundingVersusNormal     *string            `json:"funding_vs_normal"`
	FundingStart            *Dec               `json:"funding_start"`
	FundingStartIntervalH   *Dec               `json:"funding_start_interval_h"`
	FundingStartAt          timeprec.Timestamp `json:"funding_start_observed_at" stamp:"bare"`
	LiqLongUSD              *Dec               `json:"liq_long_usd"`
	LiqLongUSDReason        *string            `json:"liq_long_usd_reason"`
	LiqLongCount            int64              `json:"liq_long_count"`
	LiqLongNative           *Dec               `json:"liq_long_native"`
	LiqShortUSD             *Dec               `json:"liq_short_usd"`
	LiqShortUSDReason       *string            `json:"liq_short_usd_reason"`
	LiqShortCount           int64              `json:"liq_short_count"`
	LiqShortNative          *Dec               `json:"liq_short_native"`
	LiqCoverage             string             `json:"liq_coverage"`
	LiqSourceCoverage       string             `json:"liq_source_coverage"`
	LiqCapture              LiquidationCapture `json:"liq_capture_window"`
	BasisBps                *float64           `json:"basis_bps"`
	*VenueSupport
}

type VenueSupport struct {
	TakerBuyShare     *float64  `json:"perp_taker_buy_share"`
	VolumeUSD         *float64  `json:"perp_volume_usd"`
	VolumeReason      *string   `json:"perp_volume_reason"`
	BasisNormalRange  []float64 `json:"basis_normal_range" absent:"null"`
	BasisVersusNormal *string   `json:"basis_vs_normal"`
	BasisWidening     *bool     `json:"basis_widening"`
	FundingRising     *bool     `json:"funding_rising"`
}

type SideTotals struct {
	Long  *Dec `json:"long"`
	Short *Dec `json:"short"`
}

type SideReasons struct {
	Long  *string `json:"long"`
	Short *string `json:"short"`
}

type LiquidationTotals struct {
	Complete        SideTotals  `json:"complete_venues_total"`
	Sampled         SideTotals  `json:"sampled_venues_min"`
	CompleteReasons SideReasons `json:"complete_venues_total_reasons"`
	SampledReasons  SideReasons `json:"sampled_venues_min_reasons"`
}

type MarketIncrement struct {
	Spot float64 `json:"spot"`
	Perp float64 `json:"perp"`
}

type IncrementalShare struct {
	Spot         *float64        `json:"spot"`
	Perp         *float64        `json:"perp"`
	IncrementUSD MarketIncrement `json:"increment_usd"`
}

type VolumeCoverage struct {
	Instruments []string `json:"instruments"`
	Complete    bool     `json:"complete"`
	Unit        string   `json:"unit"`
	Reason      *string  `json:"reason"`
}

type MarketCoverage struct {
	Spot VolumeCoverage `json:"spot"`
	Perp VolumeCoverage `json:"perp"`
}

type FirstExit struct {
	Venue  string    `json:"venue"`
	Market string    `json:"market"`
	First  time.Time `json:"t_first"`
}

type LeadLag struct {
	Window        string      `json:"window,omitempty"`
	Start         *time.Time  `json:"start,omitempty"`
	Cutoff        *time.Time  `json:"cutoff,omitempty"`
	FirstMover    string      `json:"first_mover"`
	SpotConfirmed *bool       `json:"spot_confirmed"`
	Sequence      []FirstExit `json:"sequence"`
}

type DispersionNormal struct {
	Range  []Dec `json:"funding_dispersion_normal_range_8h" absent:"null"`
	Beyond *bool `json:"funding_dispersion_beyond_normal"`
}

type Derivatives struct {
	PerVenue            []VenueDerivatives `json:"per_venue"`
	Synchronized        *OIChange          `json:"synchronized"`
	FundingDispersion8h *Dec               `json:"funding_dispersion_8h"`
	Liquidations        LiquidationTotals  `json:"liquidations"`
	IncrementalShare    *IncrementalShare  `json:"incremental_share"`
	IncrementalCoverage MarketCoverage     `json:"incremental_volume_coverage"`
	LeadLag             LeadLag            `json:"lead_lag"`
	*DispersionNormal
}
