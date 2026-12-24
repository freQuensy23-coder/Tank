package supply

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	firstWallet  = "0x4444444444444444444444444444444444444444"
	secondWallet = "0x6666666666666666666666666666666666666666"
	noTransfers  = `{"status":"0","message":"No transactions found","result":[]}`
)

func contractOf(digit, chain string) string { return "0x" + strings.Repeat(digit, 39) + chain }

func evmToken(digit string, chains ...string) record.Record {
	contracts := []any{}
	for _, chain := range chains {
		contracts = append(contracts, record.Record{
			"chain": "chain-" + chain, "chain_id": jsonInt(chain), "address": contractOf(digit, chain), "decimals": 6,
		})
	}
	return record.Record{"token_id": "evm:T" + digit, "contracts": contracts}
}

func scan(chain, contract, wallet, action, more string) string {
	return "https://api.etherscan.io/v2/api?action=" + action + "&address=" + wallet + "&chainid=" + chain +
		"&contractaddress=" + contract + "&module=account" + more
}

func held(chain, contract, wallet string) string {
	return scan(chain, contract, wallet, "tokenbalance", "&tag=latest")
}

func moved(chain, contract, wallet string) string {
	return scan(chain, contract, wallet, "tokentx", "&offset=100&page=1&sort=desc")
}

func budgeted(t *testing.T, perHour int, wallets []any, tokens ...any) *harness {
	t.Helper()
	documents := registry(tokens...)
	documents["exchange_addresses"] = record.Record{"wallet_lists": []any{record.Record{"venue": "test", "commit": "c", "addresses": wallets}}}
	limit := record.Record{"provider": "etherscan"}
	if perHour > 0 {
		limit["tank_max_requests_per_day"] = 24 * perHour
	}
	documents["api_limits"] = record.Record{"limits": []any{limit}}
	replay := map[string][]any{}
	for _, item := range tokens {
		for _, c := range records(item.(record.Record), "contracts") {
			chain, address := record.PyStr(c["chain_id"]), record.Str(c, "address")
			for _, wallet := range wallets {
				replay[held(chain, address, wallet.(string))] = []any{jsonInt("200"), `{"status":"1","result":"1000000"}`}
				replay[moved(chain, address, wallet.(string))] = []any{jsonInt("200"), noTransfers}
			}
		}
	}
	h := newHarness(t, documents, "KEY", replay)
	h.steps = h.steps[1:2]
	return h
}

func fullPage(wallet string) string {
	row := `{"hash":"0x1","logIndex":"0","from":"0x5","to":"` + wallet + `","value":"1","tokenDecimal":"6","timeStamp":"` +
		strconv.FormatInt(testkit.Now().Unix(), 10) + `"}`
	return `{"status":"1","result":[` + strings.TrimSuffix(strings.Repeat(row+",", 100), ",") + `]}`
}

func (h *harness) inventories() (tokens []string) {
	for _, obs := range h.saved {
		if obs.Kind == rows.SupplyInventory {
			tokens = append(tokens, obs.TokenID)
		}
	}
	return tokens
}

func (h *harness) errorsOf(t *testing.T) []any {
	t.Helper()
	last := h.saved[len(h.saved)-1]
	if last.Kind != rows.SupplyInventory || last.Reason != nil {
		t.Fatalf("%+v", last)
	}
	return record.List(last.Payload, "coverage_errors")
}

func TestPort_test_poll_stops_reserving_before_the_hourly_share_of_the_daily_budget_is_spent(t *testing.T) {
	h := budgeted(t, 5, []any{firstWallet}, evmToken("0", "1"), evmToken("1", "1"), evmToken("2", "1"))
	for range 2 {
		if err := h.pass(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
		if len(h.web.asked) != 4 || !slices.Equal(h.inventories(), []string{"evm:T0", "evm:T1"}) {
			t.Fatal(h.web.asked, h.inventories())
		}
	}
	if log := h.logs.String(); strings.Count(log, budgetExhausted) != 1 || !strings.Contains(log, "of evm:T2 deferred") {
		t.Fatal(log)
	}
}

func TestPort_test_most_overdue_token_relative_to_its_cadence_gets_the_budget_first(t *testing.T) {
	h := budgeted(t, 2, []any{firstWallet}, evmToken("0", "1"), evmToken("1", "1"))
	now := h.clock.Now()
	base, hot := due{"evm:T0", rows.SupplyInventory}, due{"evm:T1", rows.SupplyInventory}
	h.refreshed[base], h.refreshed[hot] = now.Add(-6*time.Hour), now.Add(-time.Hour)
	if err := h.pass(t.Context(), map[string]bool{"evm:T1": true}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(h.inventories(), []string{"evm:T1"}) || !h.refreshed[base].Equal(now.Add(-6*time.Hour)) || !h.refreshed[hot].Equal(now) {
		t.Fatal(h.inventories(), h.refreshed)
	}
}

func TestPort_test_etherscan_daily_limit_records_nothing_and_ends_at_midnight(t *testing.T) {
	h := budgeted(t, 0, []any{firstWallet}, evmToken("0", "1"), evmToken("1", "1"))
	answer := held("1", contractOf("0", "1"), firstWallet)
	good := h.web.replay[answer]
	h.web.replay[answer] = []any{jsonInt("200"), `{"status":"0","message":"NOTOK","result":"Max daily rate limit reached. 100000 (100%) of 100000 day/limit"}`}
	for range 2 {
		if err := h.pass(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
	}
	if len(h.web.asked) != 1 || len(h.saved) != 0 || len(h.refreshed) != 0 {
		t.Fatal(h.web.asked, h.saved)
	}
	h.web.replay[answer] = good
	h.clock.Advance(24*time.Hour - time.Second)
	if err := h.pass(t.Context(), nil); err != nil || len(h.saved) != 0 {
		t.Fatal(err, h.saved)
	}
	h.clock.Advance(time.Second)
	if err := h.pass(t.Context(), nil); err != nil || !slices.Equal(h.inventories(), []string{"evm:T0", "evm:T1"}) {
		t.Fatal(err, h.inventories())
	}
}

func TestPort_test_decimals_lookup_is_charged_and_deferred_before_any_wallet_call(t *testing.T) {
	token := evmToken("0", "1")
	delete(records(token, "contracts")[0], "decimals")
	h := budgeted(t, 2, []any{firstWallet}, token)
	h.web.replay["https://api.etherscan.io/v2/api?action=eth_call&chainid=1&data=0x313ce567&module=proxy&tag=latest&to="+contractOf("0", "1")] =
		[]any{jsonInt("200"), `{"result":"0x06"}`}
	var later *deferredError
	if err := h.readInventory(t.Context(), token); !errors.As(err, &later) || later.reason != budgetExhausted {
		t.Fatal(err)
	}
	if len(h.web.asked) != 1 || len(h.saved) != 0 || h.decimals["1:"+contractOf("0", "1")] != 6 {
		t.Fatal(h.web.asked, h.saved, h.decimals)
	}
}

func TestPort_test_each_contract_is_reserved_separately_so_no_call_runs_uncharged(t *testing.T) {
	token := evmToken("0", "1", "42161")
	h := budgeted(t, 2, []any{firstWallet}, token)
	if err := h.readInventory(t.Context(), token); err != nil {
		t.Fatal(err)
	}
	want := []any{record.Record{
		"chain": "chain-42161", "chainid": jsonInt("42161"), "contract": contractOf("0", "42161"), "operation": "reserve", "reason": budgetExhausted,
	}}
	if found := h.errorsOf(t); len(h.web.asked) != 2 || !record.Equal(found, want) {
		t.Fatal(h.web.asked, found)
	}
}

func TestPort_test_extra_pages_of_one_wallet_never_take_another_wallets_reserved_calls(t *testing.T) {
	token, contract := evmToken("0", "1"), contractOf("0", "1")
	h := budgeted(t, 4, []any{firstWallet, secondWallet}, token)
	h.web.replay[moved("1", contract, firstWallet)] = []any{jsonInt("200"), fullPage(firstWallet)}
	if err := h.readInventory(t.Context(), token); err != nil {
		t.Fatal(err)
	}
	asked := []string{held("1", contract, firstWallet), moved("1", contract, firstWallet), held("1", contract, secondWallet), moved("1", contract, secondWallet)}
	want := []any{record.Record{"wallet": firstWallet, "chainid": jsonInt("1"), "reason": budgetExhausted}}
	if found := h.errorsOf(t); !slices.Equal(h.web.asked, asked) || !record.Equal(found, want) {
		t.Fatal(h.web.asked, found)
	}
	balance := record.List(h.saved[len(h.saved)-1].Payload, "balances")[0].(record.Record)
	if observed, _ := record.Int(balance, "observed_wallets"); observed != 2 {
		t.Fatal(balance)
	}
}

func TestPort_test_lending_invalid_free_endpoint_schema_is_not_cached(t *testing.T) {
	h := newHarness(t, registry(), "", map[string][]any{lendingURL: {jsonInt("200"), `{"data":[]}`}})
	for asked := 1; asked <= 2; asked++ {
		err := h.readLending(t.Context(), record.Record{"token_id": "t"})
		if err == nil || err.Error() != "DefiLlama lendBorrow schema absent" || h.lending != nil || len(h.web.asked) != asked {
			t.Fatal(err, h.web.asked)
		}
	}
}
