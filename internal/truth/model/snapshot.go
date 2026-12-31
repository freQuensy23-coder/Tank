package model

import (
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	MarketSpot = "SPOT"
	MarketPerp = "PERP_LINEAR"
	KnownAt    = "KNOWN_TO_US_AT"
	PublicAt   = "PUBLIC_AT"
)

type Instrument struct {
	InstrumentID, TokenID, Venue, Market string
	BaseSymbol, QuoteAsset, LiqCoverage  string
}

func (i Instrument) IsSpot() bool { return i.Market == MarketSpot }

type Token struct{ TokenID, Symbol, Sector string }

type SectorBasket struct {
	Sector, Weighting string
	Constituents      []string
}

type Semantic struct {
	MetricFamily, MetricKey, InstrumentID, Venue, MarketType        string
	Sidedness, AggregationClass, TradeAggregation, TimestampMeaning string
	SourceIntervalS, PublishLagS, CadenceS                          *float64
}

type EventAnchor struct {
	Type  string
	Stamp timeprec.Timestamp
}

type Snapshot struct {
	TokenID         string
	BenchmarkSymbol string
	Cutoff          time.Time
	Assembled       time.Time
	Anchor          *EventAnchor
	Direction       any
	Instruments     []Instrument
	Tokens          []Token
	SectorBaskets   []SectorBasket
	Semantics       []Semantic
	SeriesCounts    map[string]int64
	Supply          []record.Record
	CaptureMetadata record.Record
	Raw             record.Record
}

func ParseSnapshot(r record.Record) (Snapshot, error) {
	s := Snapshot{
		TokenID: record.Str(r, "token_id"), BenchmarkSymbol: record.Str(r, "benchmark_symbol"),
		Assembled: AsOfAll(), Direction: r["expected_direction"],
		CaptureMetadata: record.Map(r, "capture_metadata"), Raw: r,
	}
	var err error
	if s.Cutoff, err = timeprec.ParseTime(r["cutoff"]); err != nil {
		return Snapshot{}, fault.Wrap(fault.ValueError, err, "Invalid cutoff of a market snapshot: %s", err)
	}
	if record.Truthy(r["assembled_at"]) {
		if s.Assembled, err = timeprec.ParseTime(r["assembled_at"]); err != nil {
			return Snapshot{}, fault.Wrap(fault.ValueError, err, "Invalid assembled_at of a market snapshot: %s", err)
		}
	}
	if s.Anchor, err = parseAnchor(r["anchor"]); err != nil {
		return Snapshot{}, fault.Wrap(fault.ValueError, err, "Invalid anchor of a market snapshot: %s", err)
	}
	for _, row := range rowsOf(r, "instruments") {
		if record.Str(row, "instrument_id") != "" {
			s.Instruments = append(s.Instruments, parseInstrument(row, s.TokenID))
		}
	}
	for _, row := range rowsOf(r, "tokens") {
		s.Tokens = append(s.Tokens, Token{record.Str(row, "token_id"), record.Str(row, "symbol"), record.Str(row, "sector")})
	}
	for _, row := range rowsOf(r, "sector_baskets") {
		s.SectorBaskets = append(s.SectorBaskets, SectorBasket{
			record.Str(row, "sector"), record.Str(row, "weighting"), record.Strings(row, "constituents"),
		})
	}
	for _, row := range rowsOf(r, "semantics") {
		s.Semantics = append(s.Semantics, parseSemantic(row))
	}
	s.Supply = rowsOf(r, "supply")
	if counts := record.Map(r, "series_coverage_counts"); counts != nil {
		s.SeriesCounts = make(map[string]int64, len(counts))
		for id := range counts {
			s.SeriesCounts[id], _ = record.Int(counts, id)
		}
	}
	return s, nil
}

func rowsOf(r record.Record, key string) []record.Record {
	var rows []record.Record
	for _, item := range record.List(r, key) {
		switch row := item.(type) {
		case record.Record:
			rows = append(rows, row)
		case record.Object:
			rows = append(rows, row.Record())
		}
	}
	return rows
}

func parseAnchor(v any) (*EventAnchor, error) {
	row, ok := v.(record.Record)
	if object, ordered := v.(record.Object); ordered {
		row, ok = object.Record(), true
	}
	if !ok {
		if v == nil {
			return nil, nil
		}
		row = record.Record{"type": KnownAt, "ts": v}
	}
	stamp, err := timeprec.Propagate(row, "ts", timeprec.PropagateOptions{PrecisionAliases: []string{"precision"}})
	if err != nil {
		return nil, err
	}
	anchor := &EventAnchor{Type: KnownAt, Stamp: stamp}
	if kind, present := row["type"]; present {
		anchor.Type, _ = kind.(string)
	}
	return anchor, nil
}

func parseInstrument(row record.Record, target string) Instrument {
	i := Instrument{
		InstrumentID: record.Str(row, "instrument_id"), TokenID: target, Venue: VenueOf(row), Market: MarketOf(row),
		QuoteAsset: pytext.Upper(record.Str(row, "quote_asset")), LiqCoverage: record.Str(row, "liq_coverage"),
	}
	if token, present := row["token_id"]; present {
		i.TokenID, _ = token.(string)
	}
	if record.Truthy(row["base_asset"]) || record.Truthy(row["base_symbol"]) {
		base, present := row["base_asset"]
		if !present {
			base = row["base_symbol"]
		}
		i.BaseSymbol = pytext.Upper(record.PyStr(base))
	}
	return i
}

func parseSemantic(row record.Record) Semantic {
	return Semantic{
		MetricFamily: record.Str(row, "metric_family"), MetricKey: record.Str(row, "metric_key"),
		InstrumentID: record.Str(row, "instrument_id"), Venue: record.Str(row, "venue"),
		MarketType: record.Str(row, "market_type"), Sidedness: record.Str(row, "sidedness"),
		AggregationClass: record.Str(row, "aggregation_class"), TradeAggregation: record.Str(row, "trade_aggregation"),
		TimestampMeaning: record.Str(row, "timestamp_semantics"),
		SourceIntervalS:  numberOf(row, "source_interval_s"), PublishLagS: numberOf(row, "publish_lag_s"),
		CadenceS: numberOf(row, "cadence_s"),
	}
}

func numberOf(r record.Record, key string) *float64 {
	if value, ok := record.Float(r, key); ok {
		return &value
	}
	return nil
}

func VenueOf(row record.Record) string {
	if venue := record.Str(row, "venue"); venue != "" {
		return venue
	}
	venue, _, _ := strings.Cut(record.Str(row, "instrument_id"), ":")
	return venue
}

func MarketOf(row record.Record) string {
	if market := record.Str(row, "market_type"); market != "" {
		return market
	}
	if strings.Contains(record.Str(row, "instrument_id"), ":spot:") {
		return MarketSpot
	}
	return MarketPerp
}

func RowTime(row record.Record) (*time.Time, string, error) {
	for _, name := range [...]string{
		"minute_start", "open_time", "exchange_ts", "ts", "as_of", "settlement_time", "funding_time", "observed_at",
	} {
		if row[name] == nil {
			continue
		}
		at, err := timeprec.ParseTime(row[name])
		if err != nil {
			return nil, "", err
		}
		return &at, name, nil
	}
	return nil, "", nil
}

func (s Snapshot) AnchorTime() *time.Time {
	if s.Anchor == nil {
		return nil
	}
	return s.Anchor.Stamp.Value
}

func (s Snapshot) Start() (start time.Time, usable bool) {
	start = s.Cutoff.Add(-DefaultLookback)
	if anchor := s.AnchorTime(); anchor != nil {
		start = *anchor
	}
	return start, start.Before(s.Cutoff)
}

func (s Snapshot) Own(keep func(Instrument) bool) []Instrument {
	var own []Instrument
	for _, i := range s.Instruments {
		if i.TokenID == s.TokenID && (keep == nil || keep(i)) {
			own = append(own, i)
		}
	}
	return own
}

func (s Snapshot) Spot() []Instrument { return s.Own(Instrument.IsSpot) }

func (s Snapshot) Perps() []Instrument {
	return s.Own(func(i Instrument) bool { return !i.IsSpot() })
}
