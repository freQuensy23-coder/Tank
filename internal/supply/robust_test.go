package supply

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

func TestAReadingThatCouldNotBeSavedIsReadAgainAndNotCalledASourceFailure(t *testing.T) {
	const address = "https://defillama-datasets.llama.fi/emissions/slug"
	h := newHarness(t, registry(record.Record{"token_id": "t", "unlock_slug": "slug"}), "", map[string][]any{
		address: {jsonInt("200"), `{"documentedData":{"data":[]}}`},
	})
	h.steps = h.steps[:1]
	save, lost := h.save, errors.New("the connection is lost")
	h.save = func(ctx context.Context, obs rows.SupplyObs) error {
		h.save = save
		return lost
	}
	if err := h.pass(t.Context(), nil); !errors.Is(err, lost) || len(h.saved) != 0 || len(h.refreshed) != 0 {
		t.Fatalf("%v %+v %v", err, h.saved, h.refreshed)
	}
	if err := h.pass(t.Context(), nil); err != nil || len(h.saved) != 1 || h.saved[0].Reason != nil || len(h.web.asked) != 2 {
		t.Fatalf("%v %+v %v", err, h.saved, h.web.asked)
	}
}

func TestAPanicOfOneReadingLeavesTheOthersAlone(t *testing.T) {
	h := newHarness(t, registry(record.Record{"token_id": "a"}, record.Record{"token_id": "b"}), "", nil)
	read := func(_ context.Context, token record.Record) error {
		if record.Str(token, "token_id") == "a" {
			panic("secret text")
		}
		return h.record(t.Context(), token, rows.SupplyLending, "", "", record.Record{"pools": []any{}})
	}
	h.steps = []step{{rows.SupplyLending, read}}
	if err := h.pass(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if len(h.saved) != 2 || h.saved[0].TokenID != "a" || h.saved[0].Reason == nil || h.saved[1].Reason != nil || len(h.refreshed) != 2 {
		t.Fatalf("%+v %v", h.saved, h.refreshed)
	}
	if log := h.logs.String(); !strings.Contains(log, "supply reading failed: "+string(fault.Panic)) || strings.Contains(log, "secret text") ||
		strings.Contains(*h.saved[0].Reason, "secret text") {
		t.Fatal(log, *h.saved[0].Reason)
	}
}

func TestTheFirstBrokenAmountIsNamedInAFixedOrder(t *testing.T) {
	const address = "https://stablecoins.llama.fi/stablecoincharts/Ethereum"
	amounts := []string{}
	for _, name := range strings.Split("abcdefgh", "") {
		amounts = append(amounts, `"`+name+`":{"`+name+`":1}`)
	}
	reasons := map[string]bool{}
	for range 20 {
		h := newHarness(t, registry(), "", map[string][]any{
			address: {jsonInt("200"), `[{"date":1,"totalCirculatingUSD":{` + strings.Join(amounts, ",") + `}}]`},
		})
		if err := h.readChainLiquidity(t.Context(), record.Record{"token_id": "t", "chains": []any{"Ethereum"}}); err != nil {
			t.Fatal(err)
		}
		reasons[*h.saved[0].Reason] = true
	}
	if len(reasons) != 1 {
		t.Fatal(reasons)
	}
}

func TestPort_test_market_transport_and_recursive_metadata_never_persist_api_key(t *testing.T) {
	const secret = "secret-test-provider-key"
	h := newHarness(t, registry(), secret, nil)
	err := h.record(t.Context(), record.Record{"token_id": "t"}, rows.SupplyInventory, "", "bad "+secret, record.Record{
		"coverage_errors": []any{record.Record{"reason": "nested url?apikey=" + secret, "context": record.Record{secret: secret}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := record.Record{"coverage_errors": []any{record.Record{
		"reason": "nested url?apikey=[REDACTED]", "context": record.Record{"[REDACTED]": "[REDACTED]"},
	}}}
	if !record.Equal(h.saved[0].Payload, want) || *h.saved[0].Reason != "bad [REDACTED]" {
		t.Fatalf("%+v", h.saved[0])
	}
}
