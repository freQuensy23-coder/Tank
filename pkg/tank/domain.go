package tank

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// Asset describes one tracked asset in any market domain (crypto token, US stock, commodity, FX).
type Asset struct {
	ID            string   // Canonical key, e.g. "nasdaq:NVDA", "ice:BRENT", "ethereum:ETH"
	Name          string   // Human name, e.g. "NVIDIA Corporation", "Brent Crude Oil"
	Symbol        string   // Ticker, e.g. "NVDA", "BRENT"
	Sector        string   // Optional sector basket, e.g. "US_SEMICONDUCTORS", "ENERGY_CRUDE"
	Aliases       []string // Extra search/routing aliases
	OfficialSites []string // Official investor-relations / issuer domains
}

// Instrument describes one market venue instrument for an Asset in ClickHouse.
type Instrument struct {
	ID            string // e.g. "nasdaq:spot:NVDA-USD" or "ice:futures:BRENT-USD"
	AssetID       string // Must match an Asset.ID
	Venue         string // e.g. "nasdaq", "nyse", "ice", "nymex"
	VenueSymbol   string // e.g. "NVDA", "BRN1!"
	MarketType    string // "SPOT", "FUTURES", or "PERP"
	QuoteCurrency string // Default: "USD"
}

// DomainSpec configures Tank for ANY domain (US equities, commodities/oil, crypto, macro)
// without touching Tank's core Go code or on-disk config files.
type DomainSpec struct {
	Name           string
	Assets         []Asset
	Instruments    []Instrument
	Prompt         string // Optional domain-specific SKILL.md analyst instructions
	MinSpotVenues  int    // Default: 1 (stocks/commodities often trade on 1 primary exchange)
	HistoryMinDays int    // Default: 1
}

// BuildDomainOverrides renders in-memory config YAML/Markdown overrides from a DomainSpec.
func BuildDomainOverrides(spec DomainSpec) (map[string][]byte, error) {
	if len(spec.Assets) == 0 {
		return nil, fmt.Errorf("DomainSpec requires at least one Asset")
	}

	tokens := make([]map[string]any, 0, len(spec.Assets))
	entities := make([]map[string]any, 0, len(spec.Assets))
	aliases := make([]map[string]any, 0)
	basketsMap := map[string][]string{}

	for _, a := range spec.Assets {
		tokens = append(tokens, map[string]any{
			"token_id": a.ID,
			"symbol":   a.Symbol,
			"name":     a.Name,
			"project":  a.Name,
			"status":   "ACTIVE",
		})
		entID := "asset:" + a.Symbol
		ent := map[string]any{
			"entity_id": entID,
			"name":      a.Name,
			"kind":      "ISSUER",
			"token_ids": []string{a.ID},
		}
		if len(a.OfficialSites) > 0 {
			ent["domains"] = a.OfficialSites
		}
		entities = append(entities, ent)
		for _, al := range a.Aliases {
			aliases = append(aliases, map[string]any{
				"alias":     al,
				"entity_id": entID,
			})
		}
		if a.Sector != "" {
			basketsMap[a.Sector] = append(basketsMap[a.Sector], a.ID)
		}
	}

	instruments := make([]map[string]any, 0, len(spec.Instruments))
	for _, ins := range spec.Instruments {
		mt := ins.MarketType
		if mt == "" {
			mt = "SPOT"
		}
		qc := ins.QuoteCurrency
		if qc == "" {
			qc = "USD"
		}
		instruments = append(instruments, map[string]any{
			"instrument_id":  ins.ID,
			"token_id":       ins.AssetID,
			"venue":          ins.Venue,
			"venue_symbol":   ins.VenueSymbol,
			"market_type":    mt,
			"quote_currency": qc,
			"status":         "ACTIVE",
		})
	}

	baskets := make([]map[string]any, 0, len(basketsMap))
	for sector, members := range basketsMap {
		baskets = append(baskets, map[string]any{
			"basket_id": sector,
			"sector":    sector,
			"token_ids": members,
		})
	}

	regDoc := map[string]any{
		"version":           "domain-1.0",
		"tokens":            tokens,
		"instruments":       instruments,
		"entities":          entities,
		"entity_aliases":    aliases,
		"qualified_aliases": []any{},
		"sector_baskets":    baskets,
		"x_accounts":        []any{},
	}
	regYAML, err := yaml.Marshal(regDoc)
	if err != nil {
		return nil, err
	}

	minVenues := spec.MinSpotVenues
	if minVenues <= 0 {
		minVenues = 1
	}
	minDays := spec.HistoryMinDays
	if minDays <= 0 {
		minDays = 1
	}
	threshDoc := map[string]any{
		"version":                  "domain-1.0",
		"filter_cutoff":            0.5,
		"routing_cutoff":           0.5,
		"normal_range_quantiles":   []float64{0.025, 0.975},
		"significant_flow_sigma":   2,
		"min_spot_venues":          minVenues,
		"large_ticket_usd":         100000,
		"size_buckets_usd":         []int{1000, 10000, 100000, 1000000},
		"oi_sync_tolerance_s":      60,
		"book_interval_s":          10,
		"impact_tiers_usd":         []int{100000, 1000000, 5000000},
		"depth_band_pct":           1,
		"refill_window_s":          60,
		"resilience_window_min":    15,
		"absorption_min_bursts":    2,
		"history_min_days":         minDays,
		"beta_blume_weight":        0.6666666666666666,
		"event_close_days":         7,
		"session_keep_days":        7,
		"research_limit_min":       30,
		"decision_turn_min":        5,
		"heartbeat_utc":            "08:00",
		"source_failed_read_alarm": 0.1,
		"disk_free_low_gib":        10,
		"agent_stall_alarm_min":    15,
		"agent_queue_alarm_min":    30,
		"escalated_interval_s":     15,
		"hot_token_cap":            15,
		"base_kline_interval_s":    60,
		"base_oi_funding_interval_s": 300,
		"hot_oi_funding_interval_s":  60,
		"base_retention_days":      90,
		"hot_ticker_interval_s":    300,
		"quiet_socket_s":           30,
		"routing_window_days":      3,
		"routing_candidates_max":   40,
		"market_context_rule":      "normal_range",
	}
	threshYAML, err := yaml.Marshal(threshDoc)
	if err != nil {
		return nil, err
	}

	depYAML := []byte("version: domain-1.0\nedges: []\n")
	exchYAML := []byte("version: domain-1.0\nwallet_lists: []\n")

	out := map[string][]byte{
		"registry.yaml":          regYAML,
		"thresholds.yaml":        threshYAML,
		"dependency_map.yaml":    depYAML,
		"exchange_addresses.yaml": exchYAML,
	}
	if spec.Prompt != "" {
		out["skills/tank-event-analyst/SKILL.md"] = []byte(spec.Prompt)
	}
	return out, nil
}
