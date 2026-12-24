//go:build integration

package ch_test

import (
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func observed(key string, fields map[string]any) string {
	stamp := clickhouse.Time(noon)
	return line(map[string]any{"storage_key": key, "instrument_id": "okx:perp_linear:A", "token_id": "t", "recorded_at": stamp, "_version": 1}, fields)
}

func (s *service) readings(columns string) string {
	s.t.Helper()
	return s.value("SELECT groupArray((" + columns + ")) FROM (SELECT * FROM mkt.readings FINAL ORDER BY metric, ts, source)")
}

func TestThePrimaryFundingObservationWins(t *testing.T) {
	t.Parallel()
	s := oldService(t)
	stamp := clickhouse.Time(noon)
	settled := map[string]any{"metric_key": "okx.swap.funding", "kind": "SETTLED", "as_of": stamp, "as_of_prec": "EXACT", "rate": "0.2", "interval_h": "8",
		"primary_source": "PUBLIC_REST", "capture_source": "PUBLIC_REST", "source_path": "okx.swap:rest:funding",
		"source_observations": `{"ARCHIVE":{"interval_h":"8","rate":"0.1"},"PUBLIC_REST":{"interval_h":"8","rate":"0.2","source_path":"okx.swap:rest:funding"}}`}
	s.insert("funding_obs", observed("a", settled))
	report := s.convert()
	if got := s.readings("metric, source, value"); got != "[('FUNDING_SETTLED','rest:okx.swap.funding',0.2)]" {
		t.Fatal(got)
	}
	if len(report.NotConverted) != 1 || report.NotConverted[0].Column != "source_observations" {
		t.Fatalf("%+v", report.NotConverted)
	}
	s.verify()
}

func TestTheMarkOfAReceivedTimeAndItsIndexShareOneSource(t *testing.T) {
	t.Parallel()
	s := oldService(t)
	stamp, earlier := clickhouse.Time(noon), clickhouse.Time(noon.Add(-20*time.Second))
	origin := func(path, at, precision string) map[string]any {
		return map[string]any{"source_path": path, "as_of": at, "as_of_prec": precision, "capture_source": "PUBLIC_REST"}
	}
	ticker := func(key, tsPrecision string, mark, index map[string]any) string {
		at := noon
		if key == "b" {
			at = noon.Add(time.Hour)
		}
		text, err := record.Dumps(record.Record{"mark_price": mark, "index_price": index}, record.CanonicalStyle)
		if err != nil {
			t.Fatal(err)
		}
		return observed(key, map[string]any{"ts": clickhouse.Time(at), "ts_prec": tsPrecision, "mark_price": "2", "index_price": "1",
			"capture_source": "PUBLIC_REST", "field_sources": string(text)})
	}
	later := clickhouse.Time(noon.Add(time.Hour))
	s.insert("tickers_24h",
		ticker("a", "EXACT", origin("okx.swap:rest:mark-price", earlier, "COLLECTION_ONLY"), origin("okx.swap:rest:mark-price", stamp, "EXACT")),
		ticker("b", "COLLECTION_ONLY", origin("okx.swap:rest:mark-price", later, "COLLECTION_ONLY"), origin("okx.swap:rest:mark-price", stamp, "EXACT")),
	)
	s.insert("oi_obs", observed("a", map[string]any{"metric_key": "binance.usdm.openInterest", "ts": stamp, "ts_prec": "EXACT", "oi_native": "5",
		"mark_price": "2", "mark_as_of": earlier, "mark_as_of_prec": "COLLECTION_ONLY", "index_price": "1", "index_as_of": earlier, "index_as_of_prec": "COLLECTION_ONLY"}),
		observed("b", map[string]any{"metric_key": "bybit.linear.open-interest", "ts": stamp, "ts_prec": "EXACT", "oi_native": "6"}))
	s.convert()
	if got := s.readings("metric, toHour(ts), source"); got != "[('INDEX',12,'rest:binance.usdm.openInterest'),('INDEX',12,'rest:okx.swap.mark-price'),('INDEX',13,'rest:okx.swap.mark-price@received'),"+
		"('MARK',12,'rest:binance.usdm.openInterest'),('MARK',12,'rest:okx.swap.mark-price'),('MARK',13,'rest:okx.swap.mark-price@received'),('OI',12,'rest:binance.usdm.openInterest'),('OI',12,'rest:bybit.linear.open-interest')]" {
		t.Fatal(got)
	}
	s.verify()
}

func TestLiquidationsHaveTheHashOfTheNewCapture(t *testing.T) {
	t.Parallel()
	s := oldService(t)
	at := noon.Add(123 * time.Millisecond)
	s.insert("liq_obs",
		observed("a", map[string]any{"ts": clickhouse.Time(at), "side": "LONG_LIQ", "qty_native": "1520.50", "price": "0.45610", "coverage": "COMPLETE"}),
		observed("b", map[string]any{"ts": clickhouse.Time(at), "side": "LONG_LIQ", "qty_native": "1.5205E+3", "price": "0.4561", "coverage": "COMPLETE", "recorded_at": clickhouse.Time(noon.Add(time.Minute))}),
		observed("c", map[string]any{"ts": clickhouse.Time(at), "side": "SHORT_LIQ", "qty_native": "0.0000000000000000015", "price": nil}),
	)
	s.convert()
	price := pydec.MustParse("0.4561")
	hash := func(side string, price *pydec.Dec, qty string, nth int) string {
		return marketdata.EventHash("okx:perp_linear:A", at, side, price, pydec.MustParse(qty), nth)
	}
	want := map[string]bool{
		hash("LONG_LIQ", &price, "1520.5", 1): true, hash("LONG_LIQ", &price, "1520.5", 2): true,
		hash("SHORT_LIQ", nil, "0.0000000000000000015", 1): true,
	}
	found := s.rows("SELECT event_hash FROM mkt.liq_obs FINAL")
	if len(found) != len(want) {
		t.Fatal(found)
	}
	for _, row := range found {
		if !want[record.Str(row, "event_hash")] {
			t.Error(row)
		}
	}
}
