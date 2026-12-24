package model

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func snapshotRow() record.Record {
	return record.Record{
		"token_id": "aave", "cutoff": "2026-12-20T12:00:00Z", "assembled_at": "2026-12-20T12:01:00Z",
		"anchor": record.Record{"type": "PUBLISHED_AT", "ts": "2026-12-20T10:00:00Z", "ts_prec": "EXACT"},
		"instruments": []any{
			record.Record{"instrument_id": "binance:spot:AAVEUSDT", "token_id": "aave", "quote_asset": "usdt", "base_asset": "aave"},
			record.Record{"instrument_id": "bybit:perp:AAVEUSDT", "venue": "bybit", "market_type": "PERP_LINEAR"},
			record.Record{"instrument_id": "binance:spot:BTCUSDT", "token_id": "bitcoin"},
			record.Record{"instrument_id": ""},
		},
		"tokens":                 []any{record.Record{"token_id": "aave", "symbol": "AAVE", "sector": "DEX"}},
		"series_coverage_counts": record.Record{"binance:spot:AAVEUSDT": int64(5)},
	}
}

func TestSnapshotIsReadFromTheStoredRow(t *testing.T) {
	s, err := ParseSnapshot(snapshotRow())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Instruments) != 3 || len(s.Spot()) != 1 || len(s.Perps()) != 1 {
		t.Fatalf("%+v", s.Instruments)
	}
	want := Instrument{"binance:spot:AAVEUSDT", "aave", "binance", MarketSpot, "AAVE", "USDT", ""}
	if s.Spot()[0] != want || s.SeriesCounts["binance:spot:AAVEUSDT"] != 5 {
		t.Errorf("%+v %v", s.Spot()[0], s.SeriesCounts)
	}
	start, usable := s.Start()
	if !usable || timeprec.ISO(start) != "2026-12-20T10:00:00Z" || s.Anchor.Type != "PUBLISHED_AT" || s.Anchor.Stamp.Precision != timeprec.Exact {
		t.Errorf("%v %v %+v", start, usable, s.Anchor)
	}
}

func TestSnapshotWithoutAnchorLooksFourHoursBack(t *testing.T) {
	row := snapshotRow()
	delete(row, "anchor")
	delete(row, "assembled_at")
	s, err := ParseSnapshot(row)
	if err != nil {
		t.Fatal(err)
	}
	start, usable := s.Start()
	if !usable || s.Cutoff.Sub(start) != 4*time.Hour || !s.Assembled.Equal(AsOfAll()) || s.AnchorTime() != nil {
		t.Errorf("%v %v %v", start, usable, s.Assembled)
	}
}

func TestAnchorAtTheCutoffHasNoWindow(t *testing.T) {
	row := snapshotRow()
	row["anchor"] = "2026-12-20T12:00:00Z"
	s, err := ParseSnapshot(row)
	if err != nil {
		t.Fatal(err)
	}
	if _, usable := s.Start(); usable || s.Anchor.Type != KnownAt {
		t.Errorf("%+v", s.Anchor)
	}
}

func TestBrokenTimesOfASnapshotAreRefused(t *testing.T) {
	for _, field := range []string{"cutoff", "assembled_at", "anchor"} {
		row := snapshotRow()
		row[field] = "yesterday"
		if _, err := ParseSnapshot(row); err == nil || !strings.HasPrefix(err.Error(), "Invalid "+field+" of a market snapshot: ") {
			t.Errorf("%s: %v", field, err)
		}
	}
}

func TestRowTimeTakesTheFirstNameThatHasAValue(t *testing.T) {
	at, name, err := RowTime(record.Record{"open_time": nil, "ts": "2026-12-20T12:00:00Z", "observed_at": "2026-12-20T13:00:00Z"})
	if err != nil || name != "ts" || timeprec.ISO(*at) != "2026-12-20T12:00:00Z" {
		t.Errorf("%v %q %v", at, name, err)
	}
	if at, name, err = RowTime(record.Record{}); at != nil || name != "" || err != nil {
		t.Errorf("%v %q %v", at, name, err)
	}
}

type sample struct {
	Stamp timeprec.Timestamp `json:"observed_at"`
	Bare  timeprec.Timestamp `json:"since" stamp:"bare"`
	Empty []string           `json:"empty,omitempty"`
	Named *float64           `json:"named"`
	List  []Window           `json:"-"`
}

func TestDocumentSpellsStampsAsFlatFields(t *testing.T) {
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	got, err := Document(sample{Stamp: BarStamp(&at), Bare: BarStamp(nil)})
	if err != nil {
		t.Fatal(err)
	}
	fields := got.(record.Object).Record()
	want := record.Record{"observed_at": fields["observed_at"], "observed_at_prec": "BUCKET(60s)", "observed_at_prec_reason": nil, "since": nil, "named": nil}
	if !reflect.DeepEqual(fields, want) || fields["observed_at"] == nil {
		t.Errorf("%v", fields)
	}
	if _, err := Document(make(chan int)); err == nil {
		t.Error("a channel is not a part of a document")
	}
}

func TestReadingPrecisionFollowsTheSourceOfTheRow(t *testing.T) {
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		stamp timeprec.Timestamp
		want  string
	}{
		{ReadingStamp(&at, Ptr(true), nil), "EXACT"},
		{ReadingStamp(&at, Ptr(false), nil), "COLLECTION_ONLY"},
		{ReadingStamp(&at, nil, nil), ""},
		{ReadingStamp(&at, Ptr(true), Ptr(int64(300))), "BUCKET(300s)"},
		{ReadingStamp(&at, Ptr(true), Ptr(int64(0))), "EXACT"},
		{BarStamp(&at), "BUCKET(60s)"},
	} {
		if string(c.stamp.Precision) != c.want {
			t.Errorf("%v, want %s", c.stamp, c.want)
		}
	}
	if composite := ReadingStamp(&at, nil, nil); composite.Reason != Incomplete || composite.Value != &at {
		t.Errorf("%+v, want the time with the reason of its missing precision", composite)
	}
	health := SeriesHealth{LastAt: &at, LastExact: true, LastBucketS: Ptr(int64(300))}
	if health.LastStamp().Anchor != timeprec.AnchorEnd {
		t.Error("the bucket of a health row names its end")
	}
}

func TestSumsAreCompensatedAndAHalfIsNoMajority(t *testing.T) {
	if got := SumFloats([]float64{0.1, 0.2, 0.3, 1e16, -1e16}); got != 0.6 {
		t.Errorf("SumFloats = %v", got)
	}
	if IsTrue(StrictMajority(Ptr(FromFloat(50)), Ptr(FromFloat(100)))) {
		t.Error("a half is not a majority")
	}
}
