package marketdata

import (
	"cmp"
	"math"
	"math/big"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
)

var noon = time.Date(2026, time.December, 24, 12, 0, 0, 123456000, time.UTC)

func dec(text string) pydec.Dec { return pydec.MustParse(text) }

func ptr[T any](v T) *T { return &v }

func TestRoundingIsHalfToEvenAtTheScaleOfTheColumn(t *testing.T) {
	for text, want := range map[string]string{
		"1.50": "1.5", "0": "0", "-0.0": "0", "1E+3": "1000", "1e80": "1E+80",
		"0.0000000000000000019": "0.000000000000000002",
		"0.0000000000000000015": "0.000000000000000002", "0.0000000000000000025": "0.000000000000000002",
		"0.00000000000000000250000000000000001": "0.000000000000000003",
		"0.0000000000000000005":                 "0", "0.00000000000000000051": "0.000000000000000001", "1e-999999999": "0",
		"-0.0000000000000000019": "-0.000000000000000002", "-0.0000000000000000001": "0",
		"9.9999999999999999999": "10", "123.456": "123.456",
		"1234567890123456789012345678901234567890.1234567890123456785": "1234567890123456789012345678901234567890.123456789012345678",
	} {
		if got := plain(round(dec(text), scale)); got != want {
			t.Errorf("%s: %s, want %s", text, got, want)
		}
	}
	if got := plain(round(dec("0.0000000000000000000000000000000000015"), squareScale)); got != "0.000000000000000000000000000000000002" {
		t.Error(got)
	}
}

func TestRoundingAgreesWithExactArithmetic(t *testing.T) {
	source := rand.New(rand.NewPCG(1, 2))
	unit := new(big.Rat).SetFrac(big.NewInt(1), new(big.Int).Exp(big.NewInt(10), big.NewInt(scale), nil))
	half := new(big.Rat).Mul(unit, big.NewRat(1, 2))
	for range 3000 {
		value := dec(strconv.FormatInt(source.Int64()-math.MaxInt64/2, 10) + "E-" + strconv.Itoa(source.IntN(45)))
		result := round(value, scale)
		if result.Exp() < -scale || !round(result, scale).Equal(result) {
			t.Fatalf("%s became %s", value, result)
		}
		before, _ := new(big.Rat).SetString(value.String())
		after, _ := new(big.Rat).SetString(result.String())
		if before.Sub(before, after).Abs(before).Cmp(half) > 0 {
			t.Fatalf("%s became %s", value, result)
		}
	}
}

func TestSourceNamesSayWhoseTimeItIs(t *testing.T) {
	for _, c := range []struct {
		source   SourcePath
		text     string
		received bool
	}{
		{RestSource(OIBinance, false), "rest:binance.usdm.openInterest", false},
		{RestSource(OIHyperliquid, true), "rest:hyperliquid.perp.ctx@received", true},
		{StreamSource("bybit.linear.tickers", true), "ws:bybit.linear.tickers@received", true},
		{StreamSource("okx.swap.funding", false), "ws:okx.swap.funding", false},
	} {
		if string(c.source) != c.text || c.source.Received() != c.received {
			t.Errorf("%s %v", c.source, c.source.Received())
		}
	}
	if got := RestSource(OIHyperliquid, true).Path(); got != OIHyperliquid {
		t.Error(got)
	}
	if got := StreamSource("okx.swap.funding", false).Path(); got != "okx.swap.funding" {
		t.Error(got)
	}
}

func fullRows() []Row {
	instrument := Instrument{"okx:perp:AAVE", "aave", "okx"}
	return []Row{
		Kline{Instrument: instrument, OpenTime: noon, O: dec("1"), H: dec("2"), L: dec("0.5"), C: dec("1.5"), VolumeNative: dec("10"),
			VolumeUSD: ptr(dec("15")), QuoteUSDRate: ptr(dec("0.99")), Complete: true},
		FlowBar{Instrument: instrument, MinuteStart: noon, BuyQty: dec("1"), SellQty: dec("2"), BuyUSD: ptr(dec("3")), SellUSD: ptr(dec("4")),
			NBuy: 5, NSell: 6, SumSqQty: dec("7"), H: ptr(dec("8")), L: ptr(dec("9")), C: ptr(dec("10")), SizeBuckets: ptr(`{"a":1}`),
			BoundarySegments: ptr(`[1]`), ReferencePoints: ptr(`[2]`), LastTrade: ptr(`{"p":"1"}`), FirstTradeID: ptr("f"), LastTradeID: ptr("l"), GapReason: ptr("g"), Complete: true},
		Book{Instrument: instrument, ExchangeTS: noon, Mid: dec("1"), SpreadBps: dec("2"), Depth: ptr(`{"b":1}`), RangeCoveredPct: ptr(`{"c":1}`),
			AskImpact: ptr(`[]`), QuoteUSDRate: ptr(dec("1")), IntegrityOK: true, SecondPathConfirmed: true, IndependentREST: ptr(`{"d":1}`)},
		Reading{Instrument: instrument, Metric: FundingSettled, TS: noon, Source: "rest:x", Value: dec("1"), ValueUSD: ptr(dec("2")),
			IntervalH: ptr(dec("8")), FundingTime: ptr(noon), BucketS: ptr(uint32(300))},
		Liquidation{Instrument: instrument, TS: noon, EventHash: "h", Side: "LONG_LIQ", QtyNative: dec("1"), Price: ptr(dec("2")), NotionalUSD: ptr(dec("3")), CompleteFeed: true},
	}
}

func TestADifferenceInAnyColumnIsSeen(t *testing.T) {
	for _, row := range fullRows() {
		if !row.SameFacts(row) || !row.SameFacts(row.Rounded()) || row.SameFacts(nil) {
			t.Errorf("%s does not equal itself", row.Table())
		}
		lines := strings.Split(strings.Trim(string(row.JSON(noon, 7)), "{}"), `,"`)
		for _, changed := range changes(row) {
			if row.SameFacts(changed) || changed.SameFacts(row) {
				t.Errorf("a change was missed: %s", changed.JSON(noon, 7))
			}
		}
		if want := len(lines) - 2; len(changes(row)) < want {
			t.Errorf("%s: %d changes for %d columns", row.Table(), len(changes(row)), want)
		}
	}
	rows := fullRows()
	if rows[0].SameFacts(rows[1]) {
		t.Error("two tables were compared")
	}
}

func changes(row Row) []Row {
	other := dec("77")
	switch r := row.(type) {
	case Kline:
		return apply(r,
			func(k *Kline) { k.InstrumentID = "x" }, func(k *Kline) { k.TokenID = "x" }, func(k *Kline) { k.Venue = "x" },
			func(k *Kline) { k.OpenTime = noon.Add(time.Microsecond) }, func(k *Kline) { k.O = other }, func(k *Kline) { k.H = other },
			func(k *Kline) { k.L = other }, func(k *Kline) { k.C = other }, func(k *Kline) { k.VolumeNative = other },
			func(k *Kline) { k.VolumeUSD = nil }, func(k *Kline) { k.QuoteUSDRate = &other }, func(k *Kline) { k.Complete = false })
	case FlowBar:
		return apply(r,
			func(f *FlowBar) { f.InstrumentID = "x" }, func(f *FlowBar) { f.TokenID = "x" }, func(f *FlowBar) { f.Venue = "x" },
			func(f *FlowBar) { f.MinuteStart = noon.Add(time.Minute) }, func(f *FlowBar) { f.BuyQty = other }, func(f *FlowBar) { f.SellQty = other },
			func(f *FlowBar) { f.BuyUSD = nil }, func(f *FlowBar) { f.SellUSD = nil }, func(f *FlowBar) { f.NBuy++ }, func(f *FlowBar) { f.NSell++ },
			func(f *FlowBar) { f.SumSqQty = other }, func(f *FlowBar) { f.H = nil }, func(f *FlowBar) { f.L = &other }, func(f *FlowBar) { f.C = nil },
			func(f *FlowBar) { f.SizeBuckets = nil }, func(f *FlowBar) { f.BoundarySegments = ptr("[7]") }, func(f *FlowBar) { f.ReferencePoints = ptr("broken") },
			func(f *FlowBar) { f.LastTrade = ptr(`{"p":"2"}`) }, func(f *FlowBar) { f.FirstTradeID = nil }, func(f *FlowBar) { f.LastTradeID = ptr("x") },
			func(f *FlowBar) { f.GapReason = nil }, func(f *FlowBar) { f.Complete = false })
	case Book:
		return apply(r,
			func(b *Book) { b.InstrumentID = "x" }, func(b *Book) { b.TokenID = "x" }, func(b *Book) { b.Venue = "x" },
			func(b *Book) { b.ExchangeTS = noon.Add(time.Second) }, func(b *Book) { b.Mid = other }, func(b *Book) { b.SpreadBps = other },
			func(b *Book) { b.Depth = nil }, func(b *Book) { b.RangeCoveredPct = nil }, func(b *Book) { b.AskImpact = nil }, func(b *Book) { b.QuoteUSDRate = nil },
			func(b *Book) { b.IntegrityOK = false }, func(b *Book) { b.SecondPathConfirmed = false }, func(b *Book) { b.IndependentREST = nil })
	case Reading:
		return apply(r,
			func(r *Reading) { r.InstrumentID = "x" }, func(r *Reading) { r.TokenID = "x" }, func(r *Reading) { r.Venue = "x" },
			func(r *Reading) { r.Metric = OI }, func(r *Reading) { r.TS = noon.Add(time.Second) }, func(r *Reading) { r.Source = "ws:x" },
			func(r *Reading) { r.Value = other }, func(r *Reading) { r.ValueUSD = nil }, func(r *Reading) { r.IntervalH = nil },
			func(r *Reading) { r.FundingTime = nil }, func(r *Reading) { r.FundingTime = ptr(noon.Add(time.Second)) },
			func(r *Reading) { r.BucketS = nil }, func(r *Reading) { r.BucketS = ptr(uint32(60)) })
	case Liquidation:
		return apply(r,
			func(l *Liquidation) { l.InstrumentID = "x" }, func(l *Liquidation) { l.TokenID = "x" }, func(l *Liquidation) { l.Venue = "x" },
			func(l *Liquidation) { l.TS = noon.Add(time.Second) }, func(l *Liquidation) { l.EventHash = "x" }, func(l *Liquidation) { l.Side = "SHORT_LIQ" },
			func(l *Liquidation) { l.Price = nil }, func(l *Liquidation) { l.QtyNative = other }, func(l *Liquidation) { l.NotionalUSD = nil },
			func(l *Liquidation) { l.CompleteFeed = false })
	}
	return nil
}

func apply[T Row](row T, edits ...func(*T)) []Row {
	changed := make([]Row, len(edits))
	for i, edit := range edits {
		next := row
		edit(&next)
		changed[i] = next
	}
	return changed
}

func TestWritingStyleIsNotADifference(t *testing.T) {
	bar := fullRows()[1].(FlowBar)
	same := bar
	same.BuyQty, same.H = dec("1.0000000000000000001"), ptr(dec("8.000"))
	same.LastTrade, same.SizeBuckets = ptr(`{ "p": "1" }`), ptr("{\"a\": 1}")
	same.MinuteStart = noon.In(time.FixedZone("", 3600)).Add(400 * time.Nanosecond)
	if !same.SameFacts(bar) || !bar.SameFacts(same) || same.Key() != bar.Key() {
		t.Fatal("equal facts differ")
	}
}

func TestKeysNameTheTable(t *testing.T) {
	seen := map[string]bool{}
	for _, row := range fullRows() {
		seen[row.Key()] = true
	}
	kline := fullRows()[0].(Kline)
	bar := FlowBar{Instrument: kline.Instrument, MinuteStart: kline.OpenTime}
	if len(seen) != 5 || kline.Key() == bar.Key() {
		t.Fatal(seen)
	}
}

func TestLinesHoldEveryColumnAndNullForUnknown(t *testing.T) {
	line := string(Kline{Instrument: Instrument{"i", "t", "v"}, OpenTime: noon, O: dec("1E-7"), H: dec("0.0000000000000000019")}.JSON(noon, 18446744073709551615))
	want := `{"instrument_id":"i","token_id":"t","venue":"v","open_time":"2026-12-24 12:00:00.123456","o":"0.0000001","h":"0.000000000000000002",` +
		`"l":"0","c":"0","volume_native":"0","volume_usd":null,"quote_usd_rate":null,"complete":false,` +
		`"recorded_at":"2026-12-24 12:00:00.123456","_version":18446744073709551615}`
	if line != want {
		t.Fatalf("%s", line)
	}
	for _, row := range fullRows() {
		back, err := Decode(row.Table(), row.JSON(noon, 1))
		if err != nil || !row.SameFacts(back) {
			t.Errorf("%s: %+v %v", row.Table(), back, err)
		}
	}
	if _, err := Decode("trades", []byte("{}")); err == nil {
		t.Error("a trade was read as a market row")
	}
	if _, err := Decode(KlinesTable, []byte(`{"open_time":"never"}`)); err == nil {
		t.Error("a broken time was read")
	}
}

func TestTheHashCoversTheVenueFieldsAndThePosition(t *testing.T) {
	price := ptr(dec("300.10"))
	base := EventHash("bybit:AAVE", noon, "LONG_LIQ", price, dec("1.0"), 1)
	if base != EventHash("bybit:AAVE", noon.In(time.FixedZone("", 7200)), "LONG_LIQ", ptr(dec("300.1")), dec("1"), 1) || len(base) != 64 {
		t.Fatal(base)
	}
	seen := map[string]bool{base: true}
	for _, other := range []string{
		EventHash("okx:AAVE", noon, "LONG_LIQ", price, dec("1"), 1), EventHash("bybit:AAVE", noon.Add(time.Millisecond), "LONG_LIQ", price, dec("1"), 1),
		EventHash("bybit:AAVE", noon, "SHORT_LIQ", price, dec("1"), 1), EventHash("bybit:AAVE", noon, "LONG_LIQ", nil, dec("1"), 1),
		EventHash("bybit:AAVE", noon, "LONG_LIQ", ptr(dec("0")), dec("1"), 1), EventHash("bybit:AAVE", noon, "LONG_LIQ", price, dec("2"), 1),
		EventHash("bybit:AAVE", noon, "LONG_LIQ", price, dec("1"), 2),
	} {
		if seen[other] {
			t.Error("two different liquidations have one hash")
		}
		seen[other] = true
	}
}

func TestTheLadderIsWrittenInOrder(t *testing.T) {
	text, err := EncodeAskImpact([]AskStep{{1000, ptr("0.7")}, {3000, ptr("1.25")}, {10000, nil}})
	if err != nil || text != `[{"usd":1000,"impact_bps":"0.7"},{"usd":3000,"impact_bps":"1.25"},{"usd":10000,"impact_bps":null}]` {
		t.Fatalf("%s %v", text, err)
	}
	if text, err := EncodeAskImpact(nil); err != nil || text != "[]" {
		t.Fatalf("%s %v", text, err)
	}
	for _, steps := range [][]AskStep{
		{{3000, ptr("1")}, {1000, ptr("2")}}, {{1000, ptr("1")}, {1000, ptr("1")}}, {{0, ptr("1")}},
		{{1000, nil}, {3000, ptr("1")}}, {{1000, ptr("NaN")}}, {{1000, ptr("")}},
	} {
		if _, err := EncodeAskImpact(steps); fault.KindOf(err) != "ValueError" {
			t.Errorf("%+v: %v", steps, err)
		}
	}
	amounts := AskAmounts()
	if len(amounts) != 10 || amounts[0] != 1000 || amounts[9] != 5000000 {
		t.Fatal(amounts)
	}
	amounts[0] = 5
	if AskAmounts()[0] != 1000 {
		t.Fatal("the amounts can be changed")
	}
}

func TestTheLadderDoesNotGuess(t *testing.T) {
	steps := []AskStep{{1000, ptr("2")}, {3000, ptr("4")}, {10000, nil}}
	for usd, want := range map[float64]float64{1: 2, 999: 2, 1000: 2, 3000: 4} {
		if bps, known := AskImpactAt(steps, usd); !known || bps != want {
			t.Errorf("%v: %v %v", usd, bps, known)
		}
	}
	if bps, known := AskImpactAt(steps, 2000); !known || bps < 3 || bps > 4 {
		t.Errorf("%v %v", bps, known)
	}
	for _, usd := range []float64{0, -5, 3000.01, 10000, 1e9, math.NaN(), math.Inf(1)} {
		if bps, known := AskImpactAt(steps, usd); known || bps != 0 {
			t.Errorf("%v: %v", usd, bps)
		}
	}
	for _, steps := range [][]AskStep{nil, {{1000, nil}}, {{1000, ptr("x")}}} {
		if _, known := AskImpactAt(steps, 500); known {
			t.Errorf("%+v", steps)
		}
	}
}

type level struct{ price, size float64 }

func walk(levels []level, mid, usd float64) (bps float64, filled bool) {
	spent, bought := 0.0, 0.0
	for _, l := range levels {
		if cost := l.price * l.size; spent+cost < usd {
			spent, bought = spent+cost, bought+l.size
			continue
		}
		return (usd/(bought+(usd-spent)/l.price)/mid - 1) * bpsPerUnit, true
	}
	return 0, false
}

func TestTheLadderNeverLooksBetterThanTheBook(t *testing.T) {
	source := rand.New(rand.NewPCG(3, 4))
	compared, unknown := 0, 0
	for range 500 {
		mid := math.Exp(source.Float64()*16 - 8)
		deep := math.Exp(source.Float64()*9 + 2)
		var levels []level
		for i := range 5 + source.IntN(200) {
			levels = append(levels, level{mid * (1 + 0.0001 + float64(i)*0.0004*(1+source.Float64())), source.ExpFloat64() * deep / mid})
		}
		slices.SortFunc(levels, func(a, b level) int { return cmp.Compare(a.price, b.price) })
		var steps []AskStep
		for _, usd := range AskAmounts() {
			step := AskStep{USD: usd}
			if bps, filled := walk(levels, mid, float64(usd)); filled {
				step.ImpactBps = ptr(strconv.FormatFloat(bps, 'g', -1, 64))
			}
			steps = append(steps, step)
		}
		if _, err := EncodeAskImpact(steps); err != nil {
			t.Fatal(err)
		}
		for range 40 {
			usd := math.Exp(source.Float64()*11 + 5)
			real, filled := walk(levels, mid, usd)
			shown, known := AskImpactAt(steps, usd)
			switch {
			case known && !filled:
				t.Fatalf("%v USD do not fit into the book, the ladder shows %v bps", usd, shown)
			case known && shown < real-1e-6:
				t.Fatalf("%v USD: the ladder shows %v bps, the book %v", usd, shown, real)
			case known:
				compared++
			default:
				unknown++
			}
		}
	}
	if compared < 5000 || unknown < 1000 {
		t.Fatalf("%d compared, %d unknown", compared, unknown)
	}
}
