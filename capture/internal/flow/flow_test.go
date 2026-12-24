package flow_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

var minute = time.UnixMilli(1781654400000).UTC()

func market(rate any) *venue.Instrument {
	return &venue.Instrument{
		ID: "binance:spot:ABC", TokenID: "test:ABC", Venue: "binance", MarketType: "SPOT", Symbol: "ABCUSDT", QuoteAsset: "USDT", QuoteUSDRate: rate,
	}
}

func print(t *testing.T, inst *venue.Instrument, id int, price, qty string, after time.Duration, sell bool) *normalize.Trade {
	t.Helper()
	raw := map[string]any{"a": id, "p": price, "q": qty, "T": minute.Add(after).UnixMilli(), "m": sell}
	trade, err := normalize.NormalizeTrade(inst, raw, testkit.Now(), "WS", normalize.NewFX())
	if err != nil {
		t.Fatal(err)
	}
	return trade
}

func recorded(acc *flow.Accumulator, complete bool, now time.Time) marketdata.FlowBar {
	return acc.Record(flow.KeyOf("binance:spot:ABC", minute), &complete, now)
}

func ptr[T any](v T) *T { return &v }

func TestPort_test_flow_exact_sum_sq_size_buckets_and_gap(t *testing.T) {
	acc, inst := flow.New(), market("1")
	acc.Add(print(t, inst, 1, "100000", "2", 0, false), true)
	bar := acc.Record(flow.KeyOf(inst.ID, minute), nil, testkit.Now())
	var buckets map[string]flow.Bucket
	if err := json.Unmarshal([]byte(*bar.SizeBuckets), &buckets); err != nil || buckets["B4"].BuyQty != "2" || bar.SumSqQty.String() != "4" {
		t.Fatalf("%v %s %v", buckets, bar.SumSqQty, err)
	}
	acc.Add(print(t, inst, 3, "100001", "1", time.Millisecond, true), true)
	bar = recorded(acc, true, testkit.Now())
	if bar.Complete || *bar.GapReason != "TRADE_ID_GAP" || bar.SumSqQty.String() != "5" {
		t.Fatalf("%+v", bar)
	}
}

func TestPort_test_evm_squared_flow_sizes_are_not_rounded_to28digits(t *testing.T) {
	acc, qty := flow.New(), pydec.MustParse("123456789012345678.123456789012345678")
	acc.Add(print(t, market("1"), 1, "1", qty.String(), 0, false), true)
	if bar := recorded(acc, true, testkit.Now()); !bar.SumSqQty.Equal(pydec.Mul(qty, qty, 200)) {
		t.Fatal(bar.SumSqQty)
	}
}

func TestPort_test_native_only_flow_preserves_complete_native_evidence_and_explicit_null_reasons(t *testing.T) {
	acc := flow.New()
	acc.Add(print(t, market(nil), 1, "2", "3", 0, false), true)
	bar := recorded(acc, true, testkit.Now())
	if !bar.Complete || bar.BuyQty.String() != "3" || bar.SumSqQty.String() != "9" || bar.BuyUSD != nil || bar.SellUSD != nil || bar.SizeBuckets != nil {
		t.Fatalf("%+v", bar)
	}
}

func TestBarKeepsTheHighestAndLowestPrice(t *testing.T) {
	acc, inst := flow.New(), market("1")
	for i, price := range []string{"5", "9", "3", "4"} {
		acc.Add(print(t, inst, i+1, price, "1", time.Duration(i)*time.Second, false), true)
	}
	bar := recorded(acc, true, testkit.Now())
	if bar.H.String() != "9" || bar.L.String() != "3" || bar.C.String() != "4" || *bar.FirstTradeID != "1" || *bar.LastTradeID != "4" {
		t.Fatalf("%+v", bar)
	}
	empty := flow.New()
	empty.EmptyMinute(inst, minute)
	if bar := recorded(empty, true, testkit.Now()); bar.H != nil || bar.L != nil || bar.C != nil || !bar.Complete {
		t.Fatalf("%+v", bar)
	}
}

func proven(t *testing.T, now time.Time) marketdata.FlowBar { return provenAt(t, now, "0.5") }

func provenAt(t *testing.T, now time.Time, rate any) marketdata.FlowBar {
	t.Helper()
	acc, inst := flow.New(), market(rate)
	acc.ProveRange(inst.ID, minute, minute.Add(time.Minute), true, "TEST", "", now)
	acc.RegisterBoundaries(inst.ID, []time.Time{minute.Add(20 * time.Second)})
	acc.Add(print(t, inst, 1, "5.10", "2.50", 10*time.Second, false), true)
	acc.Add(print(t, inst, 2, "6", "1", 30*time.Second, true), true)
	return recorded(acc, true, now)
}

func TestTheSameBarObservedLaterChangesNothing(t *testing.T) {
	early, late := proven(t, testkit.Now()), proven(t, testkit.Now().Add(time.Hour))
	if *early.BoundarySegments == *late.BoundarySegments {
		t.Fatal("the two evidences should differ in the time of observation")
	}
	if kept, changed := flow.Supersede(early, late); changed || *kept.BoundarySegments != *early.BoundarySegments {
		t.Fatal("a later look at the same trades is a new version")
	}
}

func TestStoredTextOfAnOlderWriterIsTheSameBar(t *testing.T) {
	bar := proven(t, testkit.Now())
	old := bar
	old.LastTrade = ptr(strings.Replace(*bar.LastTrade, `"price":"6"`, `"ts_prec":"EXACT","price":"6.000"`, 1))
	if *old.LastTrade == *bar.LastTrade {
		t.Fatal("the fixture did not change")
	}
	if _, changed := flow.Supersede(old, bar); changed {
		t.Fatal("other text for the same trade is a new version")
	}
}

func TestCompleteMinuteIsNeverReplacedByAnIncompleteOne(t *testing.T) {
	bar := proven(t, testkit.Now())
	for _, reason := range []*string{nil, ptr(flow.Incomplete), ptr("STREAM_DISCONNECTED")} {
		weaker := bar
		weaker.Complete, weaker.GapReason, weaker.BuyQty = false, reason, pydec.FromInt(1)
		if kept, changed := flow.Supersede(bar, weaker); changed || !kept.Complete {
			t.Errorf("replaced with reason %v", reason)
		}
		if kept, changed := flow.Supersede(weaker, bar); !changed || !kept.Complete {
			t.Errorf("a proof did not replace the bar with reason %v", reason)
		}
	}
	more := bar
	more.BuyQty = pydec.FromInt(7)
	if kept, changed := flow.Supersede(bar, more); !changed || !kept.BuyQty.Equal(more.BuyQty) {
		t.Fatal("a corrected complete minute was refused")
	}
}

func TestKnownDollarsSurviveARebuildWithoutARate(t *testing.T) {
	bar := proven(t, testkit.Now())
	unvalued := bar
	unvalued.BuyUSD, unvalued.SellUSD, unvalued.SizeBuckets = nil, nil, nil
	if kept, changed := flow.Supersede(bar, unvalued); changed || kept.BuyUSD == nil {
		t.Fatal("an unknown rate erased known dollars")
	}
	unvalued.BuyQty = pydec.FromInt(9)
	if kept, changed := flow.Supersede(bar, unvalued); !changed || kept.BuyUSD != nil {
		t.Fatal("dollars of other trades were kept")
	}
	if _, changed := flow.Supersede(unvalued, bar); !changed {
		t.Fatal("known dollars did not replace unknown ones")
	}
}

func TestTheFirstValuationOfTheSameTradesIsKept(t *testing.T) {
	first := provenAt(t, testkit.Now(), "0.9995")
	for _, rate := range []any{nil, "0.9996"} {
		again := provenAt(t, testkit.Now().Add(time.Hour), rate)
		kept, changed := flow.Supersede(first, again)
		if changed || !kept.SameFacts(first) || *kept.BoundarySegments != *first.BoundarySegments {
			t.Errorf("rate %v rewrote the bar: %+v", rate, kept)
		}
	}
	unknown := provenAt(t, testkit.Now(), nil)
	if kept, changed := flow.Supersede(unknown, first); !changed || !kept.SameFacts(first) {
		t.Error("a known rate did not value the bar and its segments")
	}
}

func TestSegmentsOfOtherTradesAreValuedAnew(t *testing.T) {
	build := func(rate any, trades int) marketdata.FlowBar {
		acc, inst := flow.New(), market(rate)
		acc.ProveRange(inst.ID, minute, minute.Add(time.Minute), true, "TEST", "", testkit.Now())
		acc.RegisterBoundaries(inst.ID, []time.Time{minute.Add(20 * time.Second)})
		for id := range trades {
			acc.Add(print(t, inst, id, "5", "2", time.Duration(10+15*id)*time.Second, false), true)
		}
		return recorded(acc, true, testkit.Now())
	}
	valued := func(bar marketdata.FlowBar) map[string]bool {
		segments, err := flow.Segments(bar)
		if err != nil {
			t.Fatal(err)
		}
		found := map[string]bool{}
		for _, segment := range segments {
			found[segment.Start[17:19]+"-"+segment.End[17:19]] = segment.BuyNotional != nil
		}
		return found
	}
	stored := build("0.5", 1)
	more := build("0.6", 2)
	if kept, changed := flow.Supersede(stored, more); !changed || !kept.SameFacts(more) {
		t.Fatal("a bar with more trades mixes two valuations")
	}
	kept, changed := flow.Supersede(stored, build(nil, 2))
	if got := valued(kept); !changed || kept.BuyUSD != nil || !got["00-20"] || got["20-00"] {
		t.Fatalf("%v %v", changed, got)
	}
}

func TestEvidenceForOtherBoundariesIsMerged(t *testing.T) {
	build := func(second int, complete bool) marketdata.FlowBar {
		acc, inst := flow.New(), market("0.5")
		acc.ProveRange(inst.ID, minute, minute.Add(time.Minute), complete, "TEST", "", testkit.Now())
		acc.RegisterBoundaries(inst.ID, []time.Time{minute.Add(time.Duration(second) * time.Second)})
		acc.Add(print(t, inst, 1, "5", "2", 10*time.Second, false), true)
		return recorded(acc, complete, testkit.Now())
	}
	first, second := build(20, true), build(40, true)
	merged, changed := flow.Supersede(first, second)
	points, err := flow.References(merged)
	if err != nil || !changed || len(points) != 2 {
		t.Fatalf("%v %v %v", points, changed, err)
	}
	segments, err := flow.Segments(merged)
	if err != nil || len(segments) != 4 {
		t.Fatalf("%d segments, %v", len(segments), err)
	}
	if again, changed := flow.Supersede(merged, second); changed || *again.ReferencePoints != *merged.ReferencePoints {
		t.Fatal("the merged evidence is not stable")
	}
	unproven := build(20, false)
	unproven.Complete, unproven.GapReason = true, nil
	kept, changed := flow.Supersede(first, unproven)
	if changed {
		t.Fatalf("a weaker proof replaced a complete one: %s", *kept.ReferencePoints)
	}
}

func TestReadersOfTheEvidence(t *testing.T) {
	bar := proven(t, testkit.Now())
	last, err := flow.LastTrade(bar)
	if err != nil || last.TradeID != "2" || last.Price != "6" || !last.TS.Equal(minute.Add(30*time.Second)) {
		t.Fatalf("%+v %v", last, err)
	}
	if none, err := flow.LastTrade(marketdata.FlowBar{}); err != nil || none != nil {
		t.Fatalf("%+v %v", none, err)
	}
	bar.ReferencePoints = ptr("[")
	if _, err := flow.References(bar); err == nil {
		t.Fatal("broken JSON was read")
	}
	if kept, changed := flow.Supersede(bar, proven(t, testkit.Now())); !changed || *kept.ReferencePoints == "[" {
		t.Fatal("a broken stored document was not repaired")
	}
}
