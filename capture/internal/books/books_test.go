package books_test

import (
	"encoding/json"
	"hash/crc32"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/books"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const stamp = int64(1781654400000)

type still struct{}

func (still) Monotonic() time.Duration { return 0 }

func market(venueName, kind string) *venue.Instrument {
	return &venue.Instrument{
		ID: venueName + ":" + kind + ":ABC", TokenID: "test:ABC", Venue: venueName, MarketType: kind, Symbol: "ABCUSDT",
		QuoteAsset: "USDT", QuoteUSDRate: "1", ContractMultiplier: "2", Active: true,
	}
}

func levels(pairs ...string) []any {
	var found []any
	for i := 0; i < len(pairs); i += 2 {
		found = append(found, []any{pairs[i], pairs[i+1]})
	}
	return found
}

func opened(t *testing.T, inst *venue.Instrument, bids, asks []any, sequence, checksum any) *books.Book {
	t.Helper()
	book := books.New(inst, still{}, testkit.Now)
	if err := book.Snapshot(bids, asks, sequence, stamp, checksum, ""); err != nil {
		t.Fatal(err)
	}
	return book
}

func signed(text string) int64 { return int64(int32(crc32.ChecksumIEEE([]byte(text)))) }

func TestPort_test_book_snapshot_sequence_gap_and_incomplete_depth(t *testing.T) {
	book := opened(t, market("binance", "SPOT"), levels("99", "10"), levels("101", "10"), 10, nil)
	row, err := book.Summary()
	if err != nil {
		t.Fatal(err)
	}
	var depth books.Depth
	if err := json.Unmarshal([]byte(*row.Depth), &depth); err != nil {
		t.Fatal(err)
	}
	if depth["bid"]["p2"] != nil || row.SpreadBps.String() != "200.00" || !row.IntegrityOK {
		t.Fatalf("%v %s", *row.Depth, row.SpreadBps)
	}
	if _, err := book.Update(levels("99", "11"), nil, 13, nil, 12, stamp, nil, false); err == nil || !strings.Contains(err.Error(), "sequence") {
		t.Fatal(err)
	}
	if book.IntegrityOK {
		t.Fatal("a gap keeps the book whole")
	}
}

func TestPort_test_okx_checksum_uses_original_decimal_strings(t *testing.T) {
	book := opened(t, market("okx", "SPOT"), levels("99.00", "2.0"), levels("101.00", "3.0"), 1, signed("99.00:2.0:101.00:3.0"))
	if !book.IntegrityOK {
		t.Fatal("a correct checksum was refused")
	}
	if err := book.Verify(0); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatal(err)
	}
}

func TestPort_test_kraken_checksum_ask_then_bid(t *testing.T) {
	book := opened(t, market("kraken", "SPOT"), levels("99.00", "2.0"), levels("101.00", "3.0"), 1, int64(crc32.ChecksumIEEE([]byte("1010030990020"))))
	if !book.IntegrityOK {
		t.Fatal("a correct checksum was refused")
	}
}

func TestPort_test_current_okx_zero_checksum_uses_sequences_and_handles_sequence_reset(t *testing.T) {
	book := opened(t, market("okx", "SPOT"), levels("99", "2"), levels("101", "3"), 100, 0)
	for _, step := range [][2]int{{101, 100}, {1, 101}} {
		if applied, err := book.Update(levels("99", "4"), nil, step[0], step[1], nil, stamp, 0, false); err != nil || !applied {
			t.Fatalf("%v: %v %v", step, applied, err)
		}
	}
	if _, err := book.Update(nil, nil, 3, 2, nil, stamp, 0, false); err == nil || !strings.Contains(err.Error(), "sequence") {
		t.Fatal(err)
	}
}

func TestPort_test_kraken_checksum_tiny_decimal_is_fixed_point(t *testing.T) {
	bids := []any{map[string]any{"price": json.Number("0.0000001"), "qty": json.Number("0.0100")}}
	asks := []any{map[string]any{"price": json.Number("0.0000002"), "qty": json.Number("0.0010")}}
	book := opened(t, market("kraken", "SPOT"), bids, asks, 1, nil)
	if err := book.Verify(int64(crc32.ChecksumIEEE([]byte("2101100")))); err != nil {
		t.Fatal(err)
	}
}

func impactOf(t *testing.T, row marketdata.Book) map[uint32]string {
	t.Helper()
	var steps []marketdata.AskStep
	if err := json.Unmarshal([]byte(*row.AskImpact), &steps); err != nil {
		t.Fatal(err)
	}
	found := map[uint32]string{}
	for _, step := range steps {
		found[step.USD] = "none"
		if step.ImpactBps != nil {
			found[step.USD] = *step.ImpactBps
		}
	}
	return found
}

func TestAskImpactIsTheAveragePaidAboveMid(t *testing.T) {
	inst := market("bybit", "SPOT")
	row, err := opened(t, inst, levels("99", "1"), levels("101", "10", "202", "100"), 1, nil).Summary()
	if err != nil {
		t.Fatal(err)
	}
	got := impactOf(t, row)
	if got[1000] != "100" || got[30000] != "none" || got[5000000] != "none" || len(got) != len(marketdata.AskAmounts()) {
		t.Fatalf("%v", got)
	}
	bought := pydec.Add(pydec.FromInt(10), pydec.MustDiv(pydec.FromInt(1990), pydec.FromInt(202), 60), 60)
	want := pydec.Mul(pydec.Sub(pydec.MustDiv(pydec.MustDiv(pydec.FromInt(3000), bought, 60), pydec.FromInt(100), 60), pydec.FromInt(1), 60), pydec.FromInt(10000), 12)
	if !pydec.MustParse(got[3000]).Equal(want) {
		t.Fatalf("3000 USD: %s, want %s", got[3000], want)
	}
	if bps, known := marketdata.AskImpactAt([]marketdata.AskStep{{USD: 1000, ImpactBps: &[]string{got[1000]}[0]}}, 1000); !known || bps != 100 {
		t.Fatalf("the reader sees %v %v", bps, known)
	}
}

func TestAskImpactUsesTheContractSizeAndTheQuoteRate(t *testing.T) {
	inst := market("okx", "PERP_LINEAR")
	inst.ContractMultiplier, inst.QuoteUSDRate = "0.1", "0.5"
	row, err := opened(t, inst, levels("99", "1"), levels("101", "200", "500", "1000000000"), 1, nil).Summary()
	if err != nil {
		t.Fatal(err)
	}
	if got := impactOf(t, row); got[1000] != "100" || got[3000] == "100" || got[3000] == "none" {
		t.Fatalf("%v", got)
	}
	inst.QuoteUSDRate = nil
	row, err = opened(t, inst, levels("99", "1"), levels("101", "200"), 1, nil).Summary()
	if err != nil || row.QuoteUSDRate != nil {
		t.Fatal(row.QuoteUSDRate, err)
	}
	for usd, bps := range impactOf(t, row) {
		if bps != "none" {
			t.Errorf("%d USD without a rate: %s", usd, bps)
		}
	}
}

func TestSecondPathIsWrittenOnTheSameRow(t *testing.T) {
	row, err := opened(t, market("binance", "SPOT"), levels("99", "1"), levels("101", "1"), 1, nil).Summary()
	if err != nil {
		t.Fatal(err)
	}
	path := books.SecondPath{Confirmed: true, REST: books.Independent{Source: "rest", Mid: "100", ToleranceBps: "5"}}
	confirmed, err := path.Apply(row)
	if err != nil || confirmed.Key() != row.Key() || !confirmed.SecondPathConfirmed || !strings.Contains(*confirmed.IndependentREST, `"mid":"100"`) {
		t.Fatalf("%+v %v", confirmed, err)
	}
	if row.SecondPathConfirmed || row.IndependentREST != nil {
		t.Fatal("the summary itself changed")
	}
}

func TestFrozenBookIsNotTouchedByLaterUpdates(t *testing.T) {
	book := opened(t, market("bybit", "SPOT"), levels("99", "1"), levels("101", "1"), 1, nil)
	frozen := book.Frozen()
	if _, err := book.Update(levels("100", "5"), nil, 2, nil, nil, stamp+1, nil, false); err != nil {
		t.Fatal(err)
	}
	before, err := frozen.Summary()
	if err != nil {
		t.Fatal(err)
	}
	after, err := book.Summary()
	if err != nil || before.Mid.Equal(after.Mid) || !after.ExchangeTS.After(before.ExchangeTS) {
		t.Fatalf("%s %s %v", before.Mid, after.Mid, err)
	}
}
