package quality

import (
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

func expectCadence(t *testing.T, s model.Snapshot, collection string, row Series, seconds *float64, source string) {
	t.Helper()
	found := CaptureCadence(s, collection, row)
	same := found.Seconds == nil && seconds == nil || found.Seconds != nil && seconds != nil && *found.Seconds == *seconds
	if !same || found.Source != source {
		t.Errorf("%s %+v: %v %s", collection, row, found.Seconds, found.Source)
	}
}

func TestPort_test_capture_cadence_prefers_the_per_metric_cadence(t *testing.T) {
	snapshot := parsed(t, record.Record{"capture_metadata": record.Record{"collections": record.Record{"oi": record.Record{
		"cadence_s": 60.0, "cadence_s_by_metric": record.Record{"bybit.linear.open-interest": 300.0},
	}}}})
	expectCadence(t, snapshot, "oi", Series{MetricKey: "bybit.linear.open-interest"}, model.Ptr(300.0), "CAPTURE_METADATA_BY_METRIC")
	expectCadence(t, snapshot, "oi", Series{MetricKey: "binance.usdm.openInterest"}, model.Ptr(60.0), "CAPTURE_METADATA")
}

func TestPort_test_unknown_historical_capture_tier_does_not_fall_back_to_base(t *testing.T) {
	const unavailable = "CAPTURE_TIER_HISTORY_UNAVAILABLE"
	unknown := record.Record{"cadence_s": nil, "reason": unavailable}
	snapshot := parsed(t, record.Record{"capture_metadata": record.Record{"tier": "UNKNOWN", "collections": record.Record{
		"oi": unknown, "funding": unknown,
		"supply": record.Record{"by_kind": record.Record{"EXCHANGE_INVENTORY": nil, "WALLET_FLOWS": nil, "FUNDAMENTALS": 21600.0}},
	}}})
	for _, collection := range []string{"oi", "funding"} {
		expectCadence(t, snapshot, collection, Series{}, nil, unavailable)
	}
	for _, kind := range []string{"EXCHANGE_INVENTORY", "WALLET_FLOWS"} {
		expectCadence(t, snapshot, "supply", Series{Kind: kind}, nil, unavailable)
	}
	expectCadence(t, snapshot, "supply", Series{Kind: "FUNDAMENTALS"}, model.Ptr(21600.0), "CAPTURE_METADATA")
}
