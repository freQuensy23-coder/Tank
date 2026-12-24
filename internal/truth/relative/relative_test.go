package relative

import (
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

func scopeOf(t *testing.T) (model.Params, Scope) {
	t.Helper()
	end := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	snapshot, err := model.ParseSnapshot(record.Record{
		"token_id": "t:T", "cutoff": "2026-12-20T12:00:00Z", "anchor": record.Record{"ts": "2026-12-20T10:00:00Z", "ts_prec": "EXACT"},
		"instruments": []any{record.Record{"instrument_id": "binance:spot:T", "token_id": "t:T"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	params, err := model.NewParams(nil)
	if err != nil {
		t.Fatal(err)
	}
	first := end.Add(-90 * model.Day)
	row := model.RelativeHorizon{
		RawReturn: model.Ptr(0.05), BTCAdjustedReturn: model.Ptr(0.04), Measure: model.Ptr(0.01), SampleCount: 90,
		HistoryQ025: model.Ptr(-0.02), HistoryQ25: model.Ptr(-0.01), HistoryQ75: model.Ptr(0.01), HistoryQ975: model.Ptr(0.03),
		PriceFirstClose: &first, PriceLastClose: &end, HistoryLastEnd: &end,
	}
	event, before := row, row
	event.Name, before.Name = model.Event, model.PreEvent
	return params, Scope{
		Snapshot: snapshot, Registry: model.NewRegistry(snapshot), Start: end.Add(-2 * time.Hour), End: end,
		Evidence: model.RelativeEvidence{
			Reference: "binance:spot:T", Horizons: []model.RelativeHorizon{event, before},
			References: []model.ReferencePrice{{InstrumentID: "binance:spot:T", LastClose: model.Ptr(model.FromFloat(2)), LastCloseTime: &end}},
		},
	}
}

func TestDocumentWithoutAnEventHasNoEventNumbers(t *testing.T) {
	params, scope := scopeOf(t)
	full, err := Compute(params, scope)
	if err != nil {
		t.Fatal(err)
	}
	if full.RepricingBand == nil || *full.RepricingBand != Heavy {
		t.Fatalf("repricing band %v", full.RepricingBand)
	}
	shown, err := model.Document(full.WithoutEvent())
	if err != nil {
		t.Fatal(err)
	}
	document := shown.(record.Object).Record()
	if document["repricing_band"] != nil {
		t.Errorf("repricing band %v", document["repricing_band"])
	}
	anchor := document["anchor"].(record.Object).Record()
	if len(anchor) != 4 || anchor["type"] != nil || anchor["ts"] != nil || anchor["ref_price"] != nil || anchor["reason"] != model.Incomplete {
		t.Errorf("anchor %v", anchor)
	}
	event, _ := document["windows"].(record.Object).Get(model.Event)
	for name, value := range event.(record.Object).Record() {
		if name == "reason" && value == model.Incomplete || name != "reason" && value == nil {
			continue
		}
		t.Errorf("EVENT.%s = %v", name, value)
	}
	if kept, _ := full.Windows.Get(model.Event); kept.Return == nil {
		t.Error("the first document lost its EVENT window")
	}
}

func TestUnreadableTradesAreReported(t *testing.T) {
	broken := `{"price": "1", "ts": "yesterday"}`
	for _, place := range []func(*model.ReferencePrice, *string){
		func(r *model.ReferencePrice, trade *string) { r.AnchorTrade = trade },
		func(r *model.ReferencePrice, trade *string) { r.EntryTrade = trade },
	} {
		for text, kind := range map[string]string{broken: "ValueError", "{": "JSONDecodeError"} {
			params, scope := scopeOf(t)
			place(&scope.Evidence.References[0], &text)
			if _, err := Compute(params, scope); err == nil || fault.KindOf(err) != kind {
				t.Errorf("%s: %v (%s), want %s", text, err, fault.KindOf(err), kind)
			}
		}
	}
}
