package quality

import (
	"reflect"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

var end = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func parsed(t *testing.T, row record.Record) model.Snapshot {
	t.Helper()
	row["token_id"], row["cutoff"] = "t:T", "2026-12-20T12:00:00Z"
	snapshot, err := model.ParseSnapshot(row)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func defaults(t *testing.T) model.Params {
	t.Helper()
	params, err := model.NewParams(nil)
	if err != nil {
		t.Fatal(err)
	}
	return params
}

func TestUnlocksDoNotGrowFromWindowToWindow(t *testing.T) {
	due := record.Record{"date": "2026-12-25T00:00:00Z", "amount": "5"}
	snapshot := parsed(t, record.Record{"supply": []any{
		record.Record{"kind": "UNLOCKS", "ts": "2026-12-20T10:00:00Z", "available": true, "unlocks": []any{due}},
		record.Record{"kind": "UNLOCK", "ts": "2026-12-20T11:00:00Z", "date": "2026-12-26T00:00:00Z"},
	}})
	before := record.Clone(snapshot.Raw)
	for _, window := range []string{model.W1H, model.W4H, model.W24H} {
		out, err := InterpretSupply(defaults(t), SupplyScope{Window: window, Start: end.Add(-time.Hour), End: end, Snapshot: snapshot})
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Unlocks) != 2 {
			t.Errorf("%s has %d unlocks", window, len(out.Unlocks))
		}
	}
	if !reflect.DeepEqual(before, record.Clone(snapshot.Raw)) {
		t.Error("the snapshot changed")
	}
}

func TestUnreadableTimesAreReported(t *testing.T) {
	for name, row := range map[string]record.Record{
		"row":    {"kind": "LENDING", "ts": "soon"},
		"flow":   {"kind": "WALLET_FLOWS", "ts": "2026-12-20T10:00:00Z", "flows": []any{record.Record{"ts": "soon"}}},
		"unlock": {"kind": "UNLOCKS", "ts": "2026-12-20T10:00:00Z", "unlocks": []any{record.Record{"date": "soon"}}},
	} {
		snapshot := parsed(t, record.Record{"supply": []any{row}})
		_, err := InterpretSupply(defaults(t), SupplyScope{Window: model.W1H, Start: end.Add(-3 * time.Hour), End: end, Snapshot: snapshot})
		if fault.KindOf(err) != "ValueError" {
			t.Errorf("%s: %v", name, err)
		}
	}
	snapshot := parsed(t, record.Record{"capture_metadata": record.Record{"collections": record.Record{
		"klines": record.Record{"observed_through": record.Record{"a:spot:T": "soon"}},
	}}})
	health := model.SeriesEvidence{Health: []model.SeriesHealth{{Series: model.SeriesKlines, InstrumentID: "a:spot:T", LastAt: &end}}}
	if _, err := Freshness(snapshot, health, end); fault.KindOf(err) != "ValueError" {
		t.Errorf("watermark: %v", err)
	}
}

func TestAFreshnessFailureIsTheCheckWithoutItsVerdict(t *testing.T) {
	snapshot := parsed(t, record.Record{})
	old := end.Add(-time.Hour)
	health := model.SeriesEvidence{Health: []model.SeriesHealth{{Series: model.SeriesTickers, InstrumentID: "a:spot:T", LastAt: &old, LastExact: true}}}
	spot := model.Spot{Coverage: model.SpotCoverage{Complete: 2, ExactMajority: model.Ptr(true)}}
	out, err := Assess(defaults(t), snapshot, health, spot, nil, end)
	if err != nil {
		t.Fatal(err)
	}
	if out.Class != Medium || len(out.Failed) != 1 || out.Limiting == nil {
		t.Fatalf("%+v", out)
	}
	shown, err := model.Document(out.Limiting)
	if err != nil {
		t.Fatal(err)
	}
	failure := shown.(record.Object).Record()
	if _, verdict := failure["fresh"]; verdict || failure["condition"] != "freshness" || failure["reason"] != model.Incomplete || failure["age_s"] != 3600.0 {
		t.Errorf("%v", failure)
	}
}
