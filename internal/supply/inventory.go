package supply

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	etherscanURL         = "https://api.etherscan.io/v2/api"
	decimalsCall         = "0x313ce567"
	transferPages        = 100
	pageRows             = 100
	flowReach            = 24 * time.Hour
	planChainUnsupported = "ETHERSCAN_FREE_PLAN_CHAIN_NOT_SUPPORTED"
)

func isPlanChainUnsupported(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "free api access is not supported for this chain")
}

var chainIDs = map[string]string{
	"Ethereum": "1", "BNB Chain": "56", "Base": "8453", "Arbitrum": "42161", "Optimism": "10", "Polygon": "137", "Avalanche": "43114",
}

type walletList struct {
	venue     string
	commit    any
	addresses []string
}

type contract struct {
	chain, address string
	chainID        any
	decimals       int
}

type inventory struct {
	balances, transfers, errors []any
	queries                     int
}

func walletLists(gen *config.Generation) ([]walletList, error) {
	document, err := gen.YAML("exchange_addresses")
	if err != nil {
		return nil, err
	}
	var lists []walletList
	for _, group := range records(document, "wallet_lists") {
		lists = append(lists, walletList{record.Str(group, "venue"), group["commit"], record.Strings(group, "addresses")})
	}
	return lists, nil
}

func (r *Reader) etherscan(ctx context.Context, chainID any, reserved bool, params map[string]string) (any, error) {
	if r.key == "" {
		return nil, semantic("ETHERSCAN_API_KEY_UNCONFIGURED")
	}
	if err := r.budget.spend(ctx, reserved); err != nil {
		return nil, err
	}
	query := url.Values{"chainid": {record.PyStr(chainID)}, "apikey": {r.key}}
	for name, value := range params {
		query.Set(name, value)
	}
	raw, err := r.web.get(ctx, etherscanURL, query, r.budget.admit)
	if err != nil {
		return nil, err
	}
	answer, err := object(raw)
	if err != nil {
		return nil, err
	}
	if answer["status"] == "0" {
		text := record.PyStr(answer["result"])
		if strings.Contains(text, "Max daily rate limit") {
			return nil, r.budget.providerLimitReached()
		}
		if answer["message"] != "No transactions found" {
			return nil, semantic("Etherscan request failed: %s", text)
		}
	}
	if _, failed := answer["error"]; failed {
		return nil, semantic("Etherscan proxy error")
	}
	return need(answer, "result")
}

func (r *Reader) readInventory(ctx context.Context, token record.Record) error {
	contracts := records(token, "contracts")
	if len(contracts) == 0 {
		return r.record(ctx, token, rows.SupplyInventory, "", "NOT_SUPPORTED_NATIVE_OR_NON_EVM", nil)
	}
	found := inventory{balances: []any{}, transfers: []any{}, errors: []any{}}
	ready, err := r.readyContracts(ctx, contracts, &found)
	if err != nil {
		return err
	}
	baseline := 0
	for _, group := range r.wallets {
		baseline += 2 * len(group.addresses)
	}
	for position, c := range ready {
		chainKey := record.PyStr(c.chainID)
		if r.unsupportedChains[chainKey] {
			found.errors = append(found.errors, record.Record{
				"chain": c.chain, "chainid": c.chainID, "contract": c.address, "reason": planChainUnsupported,
			})
			continue
		}
		if err := r.budget.reserve(ctx, baseline); err != nil {
			var later *deferredError
			if position == 0 || !errors.As(err, &later) {
				return err
			}
			found.errors = append(found.errors, record.Record{
				"chain": c.chain, "chainid": c.chainID, "contract": c.address, "operation": "reserve", "reason": later.reason,
			})
			continue
		}
		for _, group := range r.wallets {
			if err := r.readWallets(ctx, c, group, &found); err != nil {
				return err
			}
			if r.unsupportedChains[chainKey] {
				break
			}
		}
	}
	return r.recordInventory(ctx, token, found)
}

func (r *Reader) readyContracts(ctx context.Context, listed []record.Record, found *inventory) ([]contract, error) {
	var ready []contract
	for _, row := range listed {
		c := contract{chain: record.Str(row, "chain"), address: record.Str(row, "address")}
		switch known, listed := chainIDs[c.chain]; {
		case record.Truthy(row["chain_id"]):
			c.chainID = row["chain_id"]
		case record.Truthy(row["chainid"]):
			c.chainID = row["chainid"]
		case listed:
			id, err := strconv.ParseInt(known, 10, 64)
			if err != nil {
				return nil, err
			}
			c.chainID = id
		default:
			found.errors = append(found.errors, record.Record{"chain": c.chain, "reason": "CHAIN_NOT_SUPPORTED"})
			continue
		}
		chainKey := record.PyStr(c.chainID)
		if r.unsupportedChains[chainKey] {
			found.errors = append(found.errors, record.Record{
				"chain": c.chain, "chainid": c.chainID, "contract": c.address, "reason": planChainUnsupported,
			})
			continue
		}
		var err error
		if c.decimals, err = r.decimalsOf(ctx, row, c); err != nil {
			var later *deferredError
			if ctx.Err() != nil || errors.As(err, &later) {
				return nil, err
			}
			if isPlanChainUnsupported(err) {
				r.unsupportedChains[chainKey] = true
			}
			found.errors = append(found.errors, record.Record{
				"chain": c.chain, "chainid": c.chainID, "contract": c.address, "operation": "decimals", "reason": err.Error(),
			})
			continue
		}
		ready = append(ready, c)
	}
	return ready, nil
}

func (r *Reader) decimalsOf(ctx context.Context, row record.Record, c contract) (int, error) {
	if known, ok := record.Int(row, "decimals"); ok {
		return int(known), nil
	}
	key := record.PyStr(c.chainID) + ":" + c.address
	if known, ok := r.decimals[key]; ok {
		return known, nil
	}
	value, err := r.etherscan(ctx, c.chainID, false, map[string]string{
		"module": "proxy", "action": "eth_call", "to": c.address, "data": decimalsCall, "tag": "latest",
	})
	if err != nil {
		return 0, err
	}
	text, _ := value.(string)
	if !strings.HasPrefix(text, "0x") || text == "0x" {
		return 0, semantic("ERC20 decimals unavailable")
	}
	decimals, err := integer(text, 16)
	if err != nil {
		return 0, err
	}
	if decimals < 0 || decimals > 255 {
		return 0, semantic("invalid ERC20 decimals")
	}
	r.decimals[key] = decimals
	return decimals, nil
}

func (r *Reader) readWallets(ctx context.Context, c contract, group walletList, found *inventory) error {
	total, observed := pydec.Zero, 0
	own := make(map[string]bool, len(group.addresses))
	for _, address := range group.addresses {
		own[strings.ToLower(address)] = true
	}
	for _, wallet := range group.addresses {
		held, err := r.balance(ctx, c, wallet)
		if err == nil {
			total, observed = add(total, held), observed+1
			err = r.readTransfers(ctx, c, group.venue, wallet, own, found)
		}
		if stopped := ctx.Err(); stopped != nil {
			return stopped
		}
		var later *deferredError
		if errors.As(err, &later) && later.reason == dailyLimitReached {
			return err
		}
		if isPlanChainUnsupported(err) {
			r.unsupportedChains[record.PyStr(c.chainID)] = true
			found.errors = append(found.errors, record.Record{
				"chain": c.chain, "chainid": c.chainID, "contract": c.address, "reason": planChainUnsupported,
			})
			return nil
		}
		if err != nil {
			found.errors = append(found.errors, record.Record{"wallet": wallet, "chainid": c.chainID, "reason": err.Error()})
		}
	}
	var quantity any
	if observed > 0 {
		quantity = total.String()
	}
	found.balances = append(found.balances, record.Record{
		"venue": group.venue, "chainid": c.chainID, "contract": c.address, "qty_native": quantity, "observed_wallets": observed,
		"expected_wallets": len(group.addresses), "complete": observed == len(group.addresses), "wallet_list_commit": group.commit,
	})
	return nil
}

func (r *Reader) balance(ctx context.Context, c contract, wallet string) (pydec.Dec, error) {
	raw, err := r.etherscan(ctx, c.chainID, true, map[string]string{
		"module": "account", "action": "tokenbalance", "contractaddress": c.address, "address": wallet, "tag": "latest",
	})
	if err != nil {
		return pydec.Zero, err
	}
	return scaled(raw, c.decimals)
}

func scaled(raw any, decimals int) (pydec.Dec, error) {
	value, err := number(raw)
	if err != nil {
		return pydec.Zero, err
	}
	unit, err := tenTo(decimals)
	if err != nil {
		return pydec.Zero, err
	}
	return divide(value, unit)
}

func (r *Reader) readTransfers(ctx context.Context, c contract, venue, wallet string, own map[string]bool, found *inventory) error {
	for page := 1; page <= transferPages; page++ {
		raw, err := r.etherscan(ctx, c.chainID, page == 1, map[string]string{
			"module": "account", "action": "tokentx", "contractaddress": c.address, "address": wallet,
			"page": strconv.Itoa(page), "offset": strconv.Itoa(pageRows), "sort": "desc",
		})
		if err != nil {
			return err
		}
		listed, ok := raw.([]any)
		if !ok {
			return semantic("unexpected tokentx payload")
		}
		found.queries++
		passed := len(listed) < pageRows
		for _, item := range listed {
			row, err := object(item)
			if err != nil {
				return err
			}
			at, err := instant(row, "timeStamp")
			if err != nil {
				return err
			}
			if at.Before(r.clock.Now().Add(-flowReach)) {
				passed = true
				continue
			}
			flow, err := transfer(row, at, c.chainID, venue, own)
			if err != nil {
				return err
			}
			found.transfers = append(found.transfers, flow)
		}
		if passed {
			return nil
		}
	}
	return nil
}

func transfer(row record.Record, at time.Time, chainID any, venue string, own map[string]bool) (record.Record, error) {
	from, err := textOf(row, "from")
	if err != nil {
		return nil, err
	}
	to, err := textOf(row, "to")
	if err != nil {
		return nil, err
	}
	hash, err := need(row, "hash")
	if err != nil {
		return nil, err
	}
	value, err := need(row, "value")
	if err != nil {
		return nil, err
	}
	places, err := need(row, "tokenDecimal")
	if err != nil {
		return nil, err
	}
	decimals, err := integer(record.PyStr(places), 10)
	if err != nil {
		return nil, err
	}
	quantity, err := scaled(value, decimals)
	if err != nil {
		return nil, err
	}
	arrives := own[strings.ToLower(to)]
	classification := "AMBIGUOUS"
	if arrives && own[strings.ToLower(from)] {
		classification = "CEX_CUSTODY_MIGRATION"
	}
	return record.Record{
		"chainid": chainID, "tx_hash": hash, "log_index": row["logIndex"], "from": from, "to": to, "ts": timeprec.ISO(at), "ts_prec": "EXACT",
		"qty_native": quantity.String(), "classification": classification, "exchange": venue, "reaches_exchange": arrives,
		"directional_inference": nil,
	}, nil
}

func (r *Reader) recordInventory(ctx context.Context, token record.Record, found inventory) error {
	flows, err := unique(found.transfers)
	if err != nil {
		return err
	}
	reason := incomplete
	if len(found.errors) > 0 {
		reason = "SOURCE_FAILED"
	}
	err = r.record(ctx, token, rows.SupplyWalletFlows, "", unlessAvailable(found.queries > 0, reason), record.Record{
		"flows": flows, "coverage_errors": found.errors, "transfer_queries_succeeded": found.queries, "classification_required": true,
	})
	if err != nil {
		return err
	}
	observed := slices.ContainsFunc(found.balances, func(row any) bool { return row.(record.Record)["qty_native"] != nil })
	return r.record(ctx, token, rows.SupplyInventory, "", unlessAvailable(observed, incomplete), record.Record{
		"balances": found.balances, "coverage_errors": found.errors, "unsupported_venues": []any{"coinbase", "bybit", "kraken"},
	})
}

func unique(transfers []any) ([]any, error) {
	kept, places := []any{}, map[string]int{}
	for _, item := range transfers {
		row := item.(record.Record)
		identity := record.Record{}
		for _, key := range []string{"chainid", "tx_hash", "log_index", "from", "to", "qty_native"} {
			identity[key] = row[key]
		}
		digest, err := record.SHA256(identity)
		if err != nil {
			return nil, err
		}
		if place, seen := places[digest]; seen {
			kept[place] = row
			continue
		}
		places[digest] = len(kept)
		kept = append(kept, row)
	}
	return kept, nil
}
