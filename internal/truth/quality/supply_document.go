package quality

import (
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const (
	InEvidence     = "TRUE"
	NotInEvidence  = "FALSE"
	EvidenceAbsent = "UNKNOWN"
)

type Bounds [2]float64

type Unavailable struct {
	Value      any    `json:"value"`
	Unit       any    `json:"unit"`
	Window     any    `json:"window"`
	ObservedAt any    `json:"observed_at"`
	Precision  any    `json:"precision"`
	Coverage   any    `json:"coverage"`
	Reason     string `json:"reason"`
}

type InventoryVenue struct {
	Venue     *string    `json:"venue"`
	ChainID   *int64     `json:"chainid"`
	Contract  *string    `json:"contract"`
	QtyNative *model.Dec `json:"qty_native"`
	Change24h *model.Dec `json:"chg_native_24h"`
	ChangePct *float64   `json:"chg_pct"`
}

type BalanceCounts struct {
	Complete   int64  `json:"complete_balances"`
	Observed   *int64 `json:"observed_balances"`
	Comparable int64  `json:"comparable_balances"`
}

type InventoryCoverage struct {
	*BalanceCounts
	Errors            any `json:"coverage_errors"`
	UnsupportedVenues any `json:"unsupported_venues"`
}

type Inventory struct {
	Change24h   *model.Dec        `json:"chg_native_24h"`
	ChangePct   *float64          `json:"chg_pct"`
	NormalRange *Bounds           `json:"normal_range"`
	PerVenue    []InventoryVenue  `json:"per_venue"`
	Coverage    InventoryCoverage `json:"coverage"`
	Reason      *string           `json:"reason"`
	ObservedAt  time.Time         `json:"observed_at"`
	Window      string            `json:"window"`
}

type ExchangeInventory struct {
	*Inventory
	*Unavailable
}

type Chain struct {
	Chain     string     `json:"chain"`
	SupplyUSD *model.Dec `json:"supply_usd"`
	Change24h *model.Dec `json:"supply_chg_24h"`
	Change7d  *model.Dec `json:"supply_chg_7d"`
	Reason    *string    `json:"reason"`
}

type StablecoinChain struct {
	*Chain
	*Unavailable
}

type RevenuePeriod struct {
	Period string  `json:"provider_period"`
	Value  *string `json:"value"`
	Status string  `json:"status"`
}

type ChartPoint struct {
	Timestamp string `json:"provider_timestamp"`
	Value     string `json:"value"`
	Period    string `json:"provider_period"`
}

type ProtocolRevenue struct {
	Protocol       string          `json:"protocol"`
	Provider       string          `json:"provider"`
	Unit           string          `json:"unit"`
	SourceURL      any             `json:"source_url"`
	Periods        []RevenuePeriod `json:"periods"`
	ChartAvailable bool            `json:"chart_available"`
	LatestPoint    *ChartPoint     `json:"latest_chart_point"`
	Reason         any             `json:"reason"`
}

type PeriodCoverage struct {
	Observed int  `json:"observed"`
	Expected int  `json:"expected"`
	Complete bool `json:"complete"`
}

type RevenueCoverage struct {
	Day   PeriodCoverage `json:"24h"`
	Month PeriodCoverage `json:"30d"`
}

type RevenueObservation struct {
	Availability        string          `json:"availability"`
	Coverage            RevenueCoverage `json:"coverage"`
	AsOf                time.Time       `json:"as_of"`
	ReceivedAt          any             `json:"capture_received_at"`
	CaptureAvailability string          `json:"capture_availability"`
	AgeS                float64         `json:"age_s"`
	CadenceS            *float64        `json:"cadence_s"`
	CadenceBasis        string          `json:"cadence_basis"`
	IdentityEvidence    any             `json:"identity_evidence"`
	SourceSHA256        string          `json:"source_observation_sha256"`
	InferenceLimits     []string        `json:"inference_limits"`
}

type HoldersRevenue struct {
	Status    string            `json:"status"`
	Protocols []ProtocolRevenue `json:"protocols"`
	Reason    any               `json:"reason"`
	*RevenueObservation
}

type Supply struct {
	HoldersRevenue    HoldersRevenue     `json:"holders_revenue"`
	ExchangeInventory ExchangeInventory  `json:"exchange_inventory"`
	Flows             []record.Record    `json:"flows"`
	Unlocks           []record.Record    `json:"unlocks_next_14d"`
	Lending           any                `json:"lending"`
	StablecoinChain   StablecoinChain    `json:"stablecoin_chain"`
	ChainContexts     []Chain            `json:"chain_contexts"`
	Unavailable       model.Ordered[any] `json:"unavailable"`
	InEvidence        string             `json:"supply_in_evidence"`
	Window            string             `json:"window"`
	Start             time.Time          `json:"start"`
	Cutoff            time.Time          `json:"cutoff"`
}
