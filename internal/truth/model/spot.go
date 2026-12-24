package model

import (
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
)

const (
	DirectionBuy     = "BUY"
	DirectionSell    = "SELL"
	DirectionNeutral = "NEUTRAL"

	SpotInsufficient = "INSUFFICIENT_DATA"
	SpotConcentrated = "CONCENTRATED"
	SpotBroad        = "BROAD"
	SpotDivergent    = "DIVERGENT"

	NotCohortConsistent = "NOT_COHORT_CONSISTENT"
)

type Breadth struct {
	Positive      int      `json:"n_pos"`
	Negative      int      `json:"n_neg"`
	Neutral       int      `json:"n_neutral"`
	PositiveShare *float64 `json:"pct_pos"`
	NegativeShare *float64 `json:"pct_neg"`
}

type WeightedBreadth struct {
	Buy     *float64 `json:"buy"`
	Sell    *float64 `json:"sell"`
	Neutral *float64 `json:"neutral"`
}

type ExactMajority struct {
	Buy     *bool `json:"buy"`
	Sell    *bool `json:"sell"`
	Neutral *bool `json:"neutral"`
	Covered *bool `json:"covered"`
}

type TopVenues struct {
	N         int      `json:"n"`
	Venues    []string `json:"venues"`
	Agreement *float64 `json:"agreement"`
}

type Concentration struct {
	HHI             *float64 `json:"hhi"`
	TopVolumeVenue  *string  `json:"top_volume_venue"`
	TopVolumeShare  *float64 `json:"top_volume_share"`
	TopContributor  *string  `json:"top_contrib_venue"`
	TopContribution *float64 `json:"top_contrib_share"`
	OthersDirection *float64 `json:"others_cwb_dir"`
}

type SpotCoverage struct {
	CoveredShare  *float64        `json:"covered_share_est"`
	ExactMajority *bool           `json:"exact_majority"`
	Complete      int             `json:"n_complete"`
	Excluded      []ExcludedVenue `json:"excluded"`
}

type CohortFlow struct {
	CVD           *Dec     `json:"cvd"`
	Volume        *Dec     `json:"volume"`
	BuyShare      *float64 `json:"buy_share"`
	BuySellRatio  *float64 `json:"bs_ratio"`
	Venues        []string `json:"venues"`
	Sign          int      `json:"sign"`
	Reason        *string  `json:"reason"`
	Cohort        []string `json:"cohort"`
	ShareOfMax    *float64 `json:"share_of_max"`
	ShareMajority *bool    `json:"share_majority"`
	Velocity      *float64 `json:"velocity"`
}

type CohortComparison struct {
	Cohort        []string       `json:"cohort"`
	Current       *CompositeFlow `json:"current"`
	Other         *CompositeFlow `json:"other"`
	ShareOfMax    *float64       `json:"share_of_max"`
	ShareMajority *bool          `json:"share_majority"`
	Reason        *string        `json:"reason"`
}

type SizeProfile struct {
	LargeBuyShare     *float64 `json:"large_ticket_buy_share"`
	LargeSellShare    *float64 `json:"large_ticket_sell_share"`
	LargeBuyMajority  *bool    `json:"large_ticket_buy_majority"`
	LargeMinority     *bool    `json:"large_tickets_minority"`
	LargeBuyNotional  Dec      `json:"large_ticket_buy_notional"`
	LargeSellNotional Dec      `json:"large_ticket_sell_notional"`
	SellShareRising   *bool    `json:"sell_share_rising"`
	CompatibleVenues  []string `json:"compatible_venues"`
}

type Spot struct {
	Venues            []FlowVenue               `json:"venues"`
	CompositeMax      CompositeFlow             `json:"composite_max"`
	CompositeCohort   *CohortFlow               `json:"composite_cohort"`
	Breadth           Breadth                   `json:"breadth"`
	WeightedBreadth   WeightedBreadth           `json:"cw_breadth"`
	ExactMajority     *ExactMajority            `json:"exact_majority"`
	Top               TopVenues                 `json:"topn"`
	Concentration     Concentration             `json:"concentration"`
	Direction         *string                   `json:"direction"`
	Classification    string                    `json:"classification"`
	Coverage          SpotCoverage              `json:"coverage"`
	CohortConsistent  Ordered[bool]             `json:"cohort_consistent"`
	SizeProfile       *SizeProfile              `json:"size_profile"`
	Window            string                    `json:"window"`
	Start             time.Time                 `json:"start"`
	Cutoff            time.Time                 `json:"cutoff"`
	ObservedAt        *time.Time                `json:"observed_at"`
	Precision         *string                   `json:"precision"`
	CohortComparisons Ordered[CohortComparison] `json:"cohort_comparisons,omitempty"`
	Reason            string                    `json:"reason,omitempty"`
}

func (s Spot) Majority(direction string) *bool {
	if s.ExactMajority != nil {
		switch direction {
		case DirectionBuy:
			return s.ExactMajority.Buy
		case DirectionSell:
			return s.ExactMajority.Sell
		case DirectionNeutral:
			return s.ExactMajority.Neutral
		}
		return nil
	}
	var share *float64
	switch direction {
	case DirectionBuy:
		share = s.WeightedBreadth.Buy
	case DirectionSell:
		share = s.WeightedBreadth.Sell
	case DirectionNeutral:
		share = s.WeightedBreadth.Neutral
	}
	return StrictMajority(DecOf(share), Ptr(pydec.FromInt(1)))
}

func (s Spot) VenueNames() []string {
	names := make([]string, len(s.Venues))
	for i, v := range s.Venues {
		names[i] = v.Venue
	}
	return names
}
