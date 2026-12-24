package relative

import (
	"time"

	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

type Bounds [2]float64

type Diagnostic struct {
	TargetWindowS    float64    `json:"target_window_duration_s"`
	ObservedBounds   *Bounds    `json:"observed_duration_bounds_s"`
	StalenessBounds  *Bounds    `json:"endpoint_staleness_bounds_s"`
	Exact            bool       `json:"exact"`
	ResolutionS      *int64     `json:"resolution_s"`
	Alignment        string     `json:"alignment"`
	SampleCount      int64      `json:"sample_count"`
	LatestObservedAt *time.Time `json:"latest_observed_at"`
}

type Unmeasured struct {
	Exact         bool   `json:"exact"`
	Reason        string `json:"reason"`
	TargetWindowS any    `json:"target_window_duration_s"`
}

type Measurement struct {
	*Diagnostic
	*Unmeasured
}

type VenueCoverage struct {
	ReferenceVenue *string `json:"reference_venue"`
	Complete24h    bool    `json:"complete_24h"`
}

type Window struct {
	Window           *string            `json:"window"`
	Start            *time.Time         `json:"start"`
	Cutoff           *time.Time         `json:"cutoff"`
	ObservedAt       timeprec.Timestamp `json:"observed_at" stamp:"bare"`
	Precision        *string            `json:"precision"`
	Coverage         *VenueCoverage     `json:"coverage"`
	RawReturn        *float64           `json:"r_raw"`
	BTCAdjusted      *float64           `json:"r_btc_adj"`
	BTCReason        *string            `json:"r_btc_adj_reason"`
	Measure          *string            `json:"relative_measure"`
	Return           *float64           `json:"relative_return"`
	ETHAdjusted      *float64           `json:"r_eth_adj"`
	SectorAdjusted   *float64           `json:"r_sector_adj"`
	SectorReason     *string            `json:"sector_reason"`
	Percentile       *float64           `json:"pctile"`
	NormalRange      *Bounds            `json:"normal_range"`
	NormalReason     *string            `json:"normal_range_reason"`
	BeyondNormal     *bool              `json:"beyond_normal"`
	ResolutionS      *int64             `json:"historical_window_resolution_s"`
	HistoryDurationS any                `json:"historical_window_duration_s"`
	RequestedS       any                `json:"requested_window_duration_s"`
	Alignment        *string            `json:"historical_alignment"`
	Measurement      *Measurement       `json:"historical_measurement"`
	Reason           string             `json:"reason,omitempty"`
}

type SampleCoverage struct {
	SampleCount int64 `json:"sample_count"`
}

type HorizonRange struct {
	Value       *Bounds        `json:"value"`
	Unit        string         `json:"unit"`
	Window      string         `json:"window"`
	Start       time.Time      `json:"start"`
	Cutoff      time.Time      `json:"cutoff"`
	ObservedAt  *time.Time     `json:"observed_at"`
	Precision   *string        `json:"precision"`
	Coverage    SampleCoverage `json:"coverage"`
	Reason      *string        `json:"reason"`
	Measurement Measurement    `json:"historical_measurement"`
}

type Entry struct {
	InstrumentID *string            `json:"instrument_id"`
	Price        *model.Dec         `json:"entry_ref_price"`
	ObservedAt   timeprec.Timestamp `json:"observed_at" stamp:"bare"`
	Source       *string            `json:"price_source"`
	Reason       *string            `json:"reason"`
}

type ExcludedReference struct {
	Venue  string  `json:"venue"`
	Reason string  `json:"reason"`
	Detail *string `json:"detail"`
}

type ReferenceCoverage struct {
	Complete         bool                `json:"complete"`
	ExpectedS        int64               `json:"expected_duration_s"`
	BoundarySegments []any               `json:"boundary_segments"`
	Excluded         []ExcludedReference `json:"excluded"`
	VolumeUnit       string              `json:"volume_unit"`
	VolumeNative     *float64            `json:"covered_volume_native"`
}

type AnchorPrice struct {
	ObservedAt timeprec.Timestamp `json:"price_observed_at" stamp:"bare"`
	Evidence   any                `json:"evidence"`
	Reason     *string            `json:"price_reason"`
	Source     *string            `json:"price_source"`
}

type Anchor struct {
	Type  *string    `json:"type"`
	At    *time.Time `json:"ts"`
	Price *model.Dec `json:"ref_price"`
	*AnchorPrice
	Reason string `json:"reason,omitempty"`
}

type BetaFlags struct {
	BTC *string `json:"btc"`
	ETH *string `json:"eth"`
}

type Runup struct {
	Window     string    `json:"window"`
	Start      time.Time `json:"start"`
	Cutoff     time.Time `json:"cutoff"`
	Return     *float64  `json:"ar"`
	Percentile *float64  `json:"pctile"`
	Flag       *bool     `json:"flag"`
}

type ObservedClose struct {
	At timeprec.Timestamp `json:"rv24_observed_cutoff"`
}

type ExpectedClose struct {
	At time.Time `json:"rv24_observed_cutoff"`
}

type ContextInputs struct {
	BTCReturn24h  *float64 `json:"btc_return_24h"`
	Volatility24h *float64 `json:"rv24"`
	*ObservedClose
	*ExpectedClose
	VolatilityResolutionS int64    `json:"rv24_resolution_s"`
	ReturnRange           *Bounds  `json:"return_normal_range"`
	ReturnLowerQuartile   *float64 `json:"return_lower_quartile"`
	VolatilityRange       *Bounds  `json:"rv_normal_range"`
	Rule                  string   `json:"rule"`
}

type Relative struct {
	ExpectedDirection any                              `json:"expected_direction"`
	Sign              int                              `json:"repricing_sign"`
	BTCReference      Entry                            `json:"outcome_btc_reference"`
	NormalRanges      model.Ordered[HorizonRange]      `json:"normal_ranges"`
	EntryPrice        *model.Dec                       `json:"entry_ref_price"`
	EntrySource       string                           `json:"entry_price_source"`
	EntryObservedAt   timeprec.Timestamp               `json:"entry_price_observed_at" stamp:"bare"`
	HourlyClose       *model.Dec                       `json:"close_1h_price"`
	ReferenceVenue    *string                          `json:"ref_venue"`
	ReferenceCoverage model.Ordered[ReferenceCoverage] `json:"reference_coverage"`
	ReferenceReason   *string                          `json:"reference_reason"`
	Anchor            Anchor                           `json:"anchor"`
	Windows           model.Ordered[Window]            `json:"windows"`
	BetaBTC           float64                          `json:"beta_btc"`
	BetaETH           float64                          `json:"beta_eth"`
	BetaFlags         BetaFlags                        `json:"beta_flags"`
	PreEventRunup     Runup                            `json:"pre_event_runup"`
	RepricingBand     *string                          `json:"repricing_band"`
	MarketContext     *string                          `json:"market_context"`
	ContextInputs     ContextInputs                    `json:"context_inputs"`
}

func (r Relative) WithoutEvent() Relative {
	r.Anchor = Anchor{Reason: model.Incomplete}
	r.RepricingBand = nil
	windows := append(model.Ordered[Window]{}, r.Windows...)
	r.Windows = windows.Set(model.Event, Window{Reason: model.Incomplete})
	return r
}
