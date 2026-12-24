package quality

import (
	"encoding/json"
	"math"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const (
	seriesSupply = "supply"

	kindInventory    = "EXCHANGE_INVENTORY"
	kindOldInventory = "INVENTORY"
	kindWalletFlows  = "WALLET_FLOWS"
	kindFlow         = "FLOW"
	kindWalletFlow   = "WALLET_FLOW"
	kindUnlocks      = "UNLOCKS"
	kindUnlock       = "UNLOCK"
	kindLending      = "LENDING"
	kindFundamentals = "FUNDAMENTALS"

	fromMetadata  = "CAPTURE_METADATA"
	notConfigured = "CADENCE_NOT_CONFIGURED"
	hotTier       = "HOT"
	unknownTier   = "UNKNOWN"
)

type Series struct {
	InstrumentID, MetricKey, Kind string
}

type Cadence struct {
	Seconds *float64
	Source  string
}

func numberIn(v any) *float64 {
	switch v.(type) {
	case json.Number, float64, int, int64, pydec.Dec, string:
	default:
		return nil
	}
	if text, isText := v.(string); isText {
		v = json.Number(text)
	}
	value, ok := record.Float(record.Record{"value": v}, "value")
	if !ok {
		return nil
	}
	return &value
}

func collectionEntry(s model.Snapshot, collection string) any {
	return record.Map(s.CaptureMetadata, "collections")[collection]
}

func entryMap(s model.Snapshot, collection string) record.Record {
	return record.Map(record.Map(s.CaptureMetadata, "collections"), collection)
}

func CaptureCadence(s model.Snapshot, collection string, row Series) Cadence {
	entry := collectionEntry(s, collection)
	if _, isText := entry.(string); !isText {
		if seconds := numberIn(entry); seconds != nil {
			return Cadence{seconds, fromMetadata}
		}
	}
	if statedTier(s) == unknownTier && tiered(collection, row.Kind) {
		return Cadence{nil, "CAPTURE_TIER_HISTORY_UNAVAILABLE"}
	}
	scheduled := entryMap(s, collection)
	if row.MetricKey != "" {
		if seconds := numberIn(record.Map(scheduled, "cadence_s_by_metric")[row.MetricKey]); seconds != nil && *seconds != 0 {
			return Cadence{seconds, "CAPTURE_METADATA_BY_METRIC"}
		}
	}
	explicit, listed := record.Map(scheduled, "by_kind")[row.Kind]
	if !listed || row.Kind == "" {
		explicit = scheduled["cadence_s"]
	}
	if nested := record.Map(record.Record{"entry": explicit}, "entry"); nested != nil {
		explicit = nested["cadence_s"]
	}
	if seconds := numberIn(explicit); seconds != nil && *seconds > 0 {
		return Cadence{seconds, fromMetadata}
	}
	for _, sem := range s.Semantics {
		if row.MetricKey != "" && sem.MetricKey == row.MetricKey && sem.CadenceS != nil &&
			(sem.InstrumentID == "" || sem.InstrumentID == row.InstrumentID) {
			return Cadence{sem.CadenceS, "SCOPED_METRIC_SEMANTICS"}
		}
	}
	return defaultCadence(collection, row.Kind, tierOf(s, row.InstrumentID))
}

func statedTier(s model.Snapshot) string {
	for _, source := range [...]struct {
		row record.Record
		key string
	}{{s.CaptureMetadata, "tier"}, {s.Raw, "capture_tier"}} {
		if tier, present := source.row[source.key]; present {
			return pytext.Upper(record.PyStr(tier))
		}
	}
	return ""
}

func tierOf(s model.Snapshot, instrumentID string) string {
	if tier := statedTier(s); tier != "" {
		return tier
	}
	for _, item := range record.List(s.Raw, "instruments") {
		row := record.Map(record.Record{"row": item}, "row")
		if instrumentID == "" || record.Str(row, "instrument_id") != instrumentID {
			continue
		}
		for _, key := range [...]string{"capture_tier", "tier"} {
			if tier, present := row[key]; present {
				return pytext.Upper(record.PyStr(tier))
			}
		}
		break
	}
	return "BASE"
}

func tiered(collection, kind string) bool {
	switch collection {
	case model.SeriesOI, model.SeriesFunding:
		return true
	case seriesSupply:
		return kind == kindInventory || kind == kindWalletFlows
	}
	return false
}

func defaultCadence(collection, kind, tier string) Cadence {
	byTier := func(hot, base float64) float64 {
		if tier == hotTier {
			return hot
		}
		return base
	}
	seconds, source := 0.0, "TDD_5_1"
	switch collection {
	case model.SeriesOI, model.SeriesFunding:
		seconds, source = byTier(60, 300), "TDD_5_1_"+tier
	case model.SeriesFlowBars, model.SeriesKlines:
		seconds = 60
	case model.SeriesBooks:
		seconds = 10
	case model.SeriesTickers:
		seconds, source = 60, "BASE_TICKER_POLL"
	case seriesSupply:
		source = "TDD_5_6_" + tier
		switch kind {
		case kindInventory, kindWalletFlows:
			seconds = byTier(900, 21600)
		case kindUnlocks:
			seconds = 86400
		case kindLending:
			seconds = 1800
		case "CHAIN_LIQUIDITY", "STABLECOIN_CHAIN", kindFundamentals:
			seconds = 21600
		}
	}
	if seconds == 0 {
		return Cadence{nil, notConfigured}
	}
	return Cadence{&seconds, source}
}

type interval struct {
	start, deadline time.Time
	allowedS        float64
}

func secondsOf(seconds float64) time.Duration {
	whole, part := math.Modf(seconds)
	return time.Duration(whole)*time.Second + time.Duration(math.RoundToEven(part*1e6))*time.Microsecond
}

func sourceInterval(s model.Snapshot, row Series, at time.Time) *interval {
	if row.MetricKey == "" {
		return nil
	}
	var scoped, shared *model.Semantic
	for i, sem := range s.Semantics {
		if sem.MetricKey != row.MetricKey || sem.SourceIntervalS == nil || *sem.SourceIntervalS == 0 {
			continue
		}
		switch sem.InstrumentID {
		case "":
			shared = &s.Semantics[i]
		case row.InstrumentID:
			scoped = &s.Semantics[i]
		}
	}
	if scoped == nil {
		scoped = shared
	}
	if scoped == nil {
		return nil
	}
	out := interval{start: at, allowedS: 2 * *scoped.SourceIntervalS}
	if scoped.PublishLagS != nil {
		out.allowedS += *scoped.PublishLagS
	}
	if scoped.TimestampMeaning == "BUCKET_END" {
		out.start = at.Add(-secondsOf(*scoped.SourceIntervalS))
	}
	out.deadline = out.start.Add(secondsOf(out.allowedS))
	return &out
}

func watermarkOf(s model.Snapshot, collection, instrumentID string) any {
	mark := entryMap(s, collection)["observed_through"]
	if marks := record.Map(record.Record{"marks": mark}, "marks"); marks != nil {
		return marks[instrumentID]
	}
	return mark
}

func observedThrough(s model.Snapshot, collection, instrumentID string) (*time.Time, error) {
	mark := watermarkOf(s, collection, instrumentID)
	if !record.Truthy(mark) {
		return nil, nil
	}
	at, err := timeprec.ParseTime(mark)
	return &at, err
}

func isBar(collection string) bool {
	return slices.Contains([]string{model.SeriesFlowBars, model.SeriesKlines}, collection)
}
