package liquidity

import (
	"time"

	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const (
	Vacuum = "VACUUM"
	Thin   = "THIN"
	Normal = "NORMAL"

	Bid = "bid"
	Ask = "ask"

	Compressed = "COMPRESSED"
	Expanded   = "EXPANDED"
)

type Bounds [2]float64

type DecBounds [2]model.Dec

type BookCoverage struct {
	Venue           string `json:"venue"`
	RangeCoveredPct any    `json:"range_covered_pct"`
	IntegrityOK     bool   `json:"integrity_ok"`
}

type TierNotional struct {
	T1 *model.Dec `json:"T1"`
	T2 *model.Dec `json:"T2"`
	T3 *model.Dec `json:"T3"`
}

type Slippage struct {
	T1 *float64 `json:"T1"`
	T2 *float64 `json:"T2"`
	T3 *float64 `json:"T3"`
}

type Venue struct {
	Venue           string       `json:"venue"`
	Coverage        BookCoverage `json:"coverage"`
	ObservedAt      *time.Time   `json:"observed_at"`
	Precision       *string      `json:"precision"`
	SpreadBps       *float64     `json:"spread_bps"`
	DepthUSD        *model.Dec   `json:"depth_p1_usd"`
	BidDepthUSD     *model.Dec   `json:"bid_depth_p1_usd"`
	AskDepthUSD     *model.Dec   `json:"ask_depth_p1_usd"`
	RangeCoveredPct any          `json:"range_covered_pct"`
	Tiers           TierNotional `json:"tier_notional"`
	Slippage        Slippage     `json:"slippage_bps"`
}

type PreEventWindow struct {
	Start      *time.Time `json:"start"`
	Cutoff     *time.Time `json:"cutoff"`
	AnchorType string     `json:"anchor_type,omitempty"`
	Reason     string     `json:"reason,omitempty"`
}

type SideDepth struct {
	Bid *model.Dec `json:"bid"`
	Ask *model.Dec `json:"ask"`
}

type SideDrop struct {
	Bid *float64 `json:"bid"`
	Ask *float64 `json:"ask"`
}

type SideVenues struct {
	Bid []string `json:"bid"`
	Ask []string `json:"ask"`
}

type Burst struct {
	Venue       string    `json:"venue"`
	At          time.Time `json:"ts"`
	Replenished *bool     `json:"replenished"`
	RecoveryS   *float64  `json:"recovery_s"`
	Resilient   *bool     `json:"resilient"`
}

type Replenishment struct {
	Available       bool      `json:"available"`
	Bursts          *int      `json:"bursts"`
	Replenished     *int      `json:"replenished"`
	Resilient       *int      `json:"resilient_bursts"`
	MedianRecoveryS *float64  `json:"median_recovery_s"`
	Observations    []Burst   `json:"observations"`
	Window          string    `json:"window"`
	Start           time.Time `json:"start"`
	Cutoff          time.Time `json:"cutoff"`
}

type Elasticity struct {
	BpsPerDepthUnit  *float64   `json:"bps_per_depth_unit"`
	WeakResponse     *bool      `json:"weak_response"`
	ExcessResponse   *bool      `json:"excess_response"`
	HitSide          *string    `json:"hit_side"`
	DepthUnit        string     `json:"depth_unit"`
	NetFlow          *model.Dec `json:"net_flow"`
	DepthBound       *model.Dec `json:"hit_side_depth_lower_bound"`
	CoveredVenues    []string   `json:"hit_side_covered_venues"`
	CoverageComplete bool       `json:"hit_side_coverage_complete"`
	PreDepthBound    *model.Dec `json:"pre_event_hit_side_depth_lower_bound"`
	PreCoveredVenues []string   `json:"pre_event_hit_side_covered_venues"`
	HitDepthUSD      *model.Dec `json:"hit_side_depth_p1_usd"`
	PreHitDepthUSD   *model.Dec `json:"pre_event_hit_side_depth_p1_usd"`
	MeanHitDepthUSD  *model.Dec `json:"avg_hit_side_depth_p1_usd"`
	Window           string     `json:"window"`
	Start            time.Time  `json:"start"`
	Cutoff           time.Time  `json:"cutoff"`
}

type Compression struct {
	Window      string     `json:"window,omitempty"`
	Cutoff      *time.Time `json:"cutoff,omitempty"`
	RV24        *float64   `json:"rv24"`
	NormalRange *Bounds    `json:"normal_range"`
	State       *string    `json:"state"`
	Reason      *string    `json:"reason"`
}

type Fragmentation struct {
	Window                string     `json:"window"`
	Cutoff                time.Time  `json:"cutoff"`
	PersistentGap         *bool      `json:"persistent_gap"`
	Validated             bool       `json:"validated"`
	PricePathValidated    bool       `json:"price_path_validated"`
	FundingPathValidated  bool       `json:"funding_path_validated"`
	FundingBeyondNormal   *bool      `json:"funding_beyond_normal"`
	FundingNormalRange8h  *DecBounds `json:"funding_normal_range_8h"`
	TopSignFlips          *bool      `json:"top_sign_flips"`
	GapClosedQuickly      bool       `json:"gap_closed_quickly"`
	Venues                [][]string `json:"venues"`
	CrossQuoteUnevaluated [][]string `json:"cross_quote_not_evaluated"`
	ConversionBps         model.Dec  `json:"quote_conversion_uncertainty_bps"`
	CompleteVenues        []string   `json:"complete_venues"`
	Reason                *string    `json:"reason"`
}

type VenueList struct {
	Venues []string `json:"venues"`
}

type Coverage struct {
	Coverage   VenueList  `json:"coverage"`
	ObservedAt *time.Time `json:"observed_at"`
}

type Enrichment struct {
	BestSlippage  Slippage      `json:"best_single_venue_slippage_bps"`
	SplitSlippage Slippage      `json:"split_slippage_bps"`
	Fragmentation Fragmentation `json:"fragmentation"`
}

type Liquidity struct {
	DepthBandPct      any            `json:"depth_measurement_band_pct"`
	PerVenue          []Venue        `json:"per_venue"`
	DepthUSD          *model.Dec     `json:"aggregate_depth_p1_usd"`
	BidDepthUSD       *model.Dec     `json:"aggregate_bid_depth_p1_usd"`
	AskDepthUSD       *model.Dec     `json:"aggregate_ask_depth_p1_usd"`
	PreDepthUSD       *model.Dec     `json:"pre_event_depth_p1_usd"`
	PreWindow         PreEventWindow `json:"pre_event_depth_window"`
	PreSideDepthUSD   SideDepth      `json:"pre_event_side_depth_p1_usd"`
	DepthDropBySide   SideDrop       `json:"depth_drop_by_side"`
	DepthDrop         *float64       `json:"depth_drop"`
	DepthMajorityLost *bool          `json:"depth_majority_lost"`
	DepthDropCohort   SideVenues     `json:"depth_drop_cohort"`
	SpreadRatio       *float64       `json:"spread_ratio"`
	Replenishment     Replenishment  `json:"replenishment"`
	Elasticity        Elasticity     `json:"elasticity"`
	VolCompression    Compression    `json:"vol_compression"`
	State             *string        `json:"liquidity_state"`
	Window            string         `json:"window"`
	Start             time.Time      `json:"start"`
	Cutoff            time.Time      `json:"cutoff"`
	*Coverage
	*Enrichment
}
