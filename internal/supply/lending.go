package supply

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const (
	lendingURL   = "https://yields.llama.fi/lendBorrow"
	lendingReuse = 30 * time.Minute
)

var lendingProjects = []string{
	"aave", "aave-v2", "aave-v3", "aave-v4", "morpho", "morpho-aave", "morpho-aavev3", "morpho-blue", "euler", "euler-v2",
}

type lendingPools struct {
	at    time.Time
	pools []any
}

func (r *Reader) lendingPools(ctx context.Context) ([]any, error) {
	now := r.clock.Now()
	if r.lending != nil && now.Sub(r.lending.at) < lendingReuse {
		return r.lending.pools, nil
	}
	raw, err := r.web.get(ctx, lendingURL, nil, nil)
	if err != nil {
		return nil, err
	}
	pools, ok := raw.([]any)
	if !ok {
		return nil, semantic("DefiLlama lendBorrow schema absent")
	}
	r.lending = &lendingPools{at: now, pools: pools}
	return pools, nil
}

func (r *Reader) readLending(ctx context.Context, token record.Record) error {
	pools, err := r.lendingPools(ctx)
	if err != nil {
		return err
	}
	held := map[string][]string{}
	for _, row := range records(token, "contracts") {
		address := strings.ToLower(record.Str(row, "address"))
		held[address] = append(held[address], record.Str(row, "chain"))
	}
	matched, unmapped := []any{}, []string{}
	for _, item := range pools {
		pool, err := object(item)
		if err != nil {
			return err
		}
		var shared []string
		for _, address := range record.Strings(pool, "underlyingTokens") {
			if address = strings.ToLower(address); held[address] != nil {
				shared = append(shared, address)
			}
		}
		if len(shared) == 0 {
			continue
		}
		id, err := need(pool, "pool")
		if err != nil {
			return err
		}
		known, registered := r.pools[record.PyStr(id)]
		if !registered {
			unmapped = append(unmapped, record.PyStr(id))
			continue
		}
		chain, underlying := record.Str(known, "chain"), record.Strings(known, "underlying_tokens")
		if !slices.Contains(lendingProjects, record.Str(known, "project")) || !slices.ContainsFunc(shared, func(address string) bool {
			return slices.Contains(underlying, address) && slices.Contains(held[address], chain)
		}) {
			continue
		}
		row, err := lendingPool(pool, known)
		if err != nil {
			return err
		}
		matched = append(matched, row)
	}
	slices.Sort(unmapped)
	return r.record(ctx, token, rows.SupplyLending, "", unlessAvailable(len(matched) > 0, "NO_MATCHED_LENDING_POOLS"), record.Record{
		"pools": matched,
		"identity_evidence": record.Record{
			"match_method": "REGISTERED_POOL_UUID_CHAIN_UNDERLYING_CONTRACT", "unmapped_pool_ids": unmapped,
			"pool_identity_source": record.Record{
				"source_url": r.catalog["source_url"], "captured_at": r.catalog["captured_at"], "source_sha256": r.catalog["source_sha256"],
			},
		},
	})
}

func lendingPool(pool, known record.Record) (record.Record, error) {
	supplied, borrowed := pool["totalSupplyUsd"], pool["totalBorrowUsd"]
	var utilization any
	if supplied != nil && borrowed != nil {
		whole, err := number(supplied)
		if err != nil {
			return nil, err
		}
		if whole.Sign() > 0 {
			part, err := number(borrowed)
			if err != nil {
				return nil, err
			}
			if utilization, err = divide(part, whole); err != nil {
				return nil, err
			}
		}
	}
	return record.Record{
		"pool_id": pool["pool"], "project": known["project"], "chain": known["chain"], "utilization": utilization,
		"borrow_apy": pool["apyBaseBorrow"], "total_supply_usd": supplied, "total_borrow_usd": borrowed,
	}, nil
}
