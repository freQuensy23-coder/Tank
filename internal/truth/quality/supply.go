package quality

import (
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const (
	ambiguous     = "AMBIGUOUS"
	unlockHorizon = 14 * model.Day
)

type SupplyScope struct {
	Window     string
	Start, End time.Time
	Snapshot   model.Snapshot
	Evidence   model.SupplyEvidence
}

type supplyRow struct {
	record.Record
	kind string
	at   time.Time
}

func (r supplyRow) available() bool { return r.Record["available"] != false }

func (r supplyRow) reason() any {
	if reason, present := r.Record["reason"]; present {
		return plain(reason)
	}
	return model.Incomplete
}

type interpretation struct {
	SupplyScope
	params    model.Params
	rows      []supplyRow
	future    bool
	available bool
	evidence  bool
	out       Supply
}

func kindOf(row record.Record) any {
	if kind, present := row["kind"]; present {
		return kind
	}
	return row["type"]
}

func kindText(row record.Record) string {
	kind, _ := kindOf(row).(string)
	return kind
}

func InterpretSupply(p model.Params, scope SupplyScope) (Supply, error) {
	i := &interpretation{SupplyScope: scope, params: p}
	i.out = Supply{
		Flows: []record.Record{}, Unlocks: []record.Record{}, ChainContexts: []Chain{},
		Window: scope.Window, Start: scope.Start, Cutoff: scope.End,
	}
	for _, row := range scope.Snapshot.Supply {
		at, _, err := model.RowTime(row)
		if err != nil {
			return Supply{}, err
		}
		kind := kindText(row)
		switch {
		case at == nil:
		case at.After(scope.End):
			i.future = i.future || kind == kindFundamentals
		default:
			i.rows = append(i.rows, supplyRow{row, kind, *at})
		}
	}
	slices.SortStableFunc(i.rows, func(a, b supplyRow) int { return a.at.Compare(b.at) })
	i.inventory()
	for _, step := range [...]func() error{i.walletFlows, i.singleFlows, i.unlocks, i.lending, i.revenue} {
		if err := step(); err != nil {
			return Supply{}, err
		}
	}
	i.chains()
	switch {
	case i.evidence:
		i.out.InEvidence = InEvidence
	case i.available:
		i.out.InEvidence = NotInEvidence
	default:
		i.out.InEvidence = EvidenceAbsent
	}
	return i.out, nil
}

func (i *interpretation) latest(kinds ...string) *supplyRow {
	for n := len(i.rows) - 1; n >= 0; n-- {
		if slices.Contains(kinds, i.rows[n].kind) {
			return &i.rows[n]
		}
	}
	return nil
}

func (i *interpretation) lacks(name string, reason any) {
	i.out.Unavailable = i.out.Unavailable.Set(name, reason)
}

func (i *interpretation) inventory() {
	current := i.latest(kindOldInventory, kindInventory)
	if current == nil || !current.available() {
		var reason any = model.Incomplete
		if current != nil {
			reason = current.reason()
		}
		i.lacks("exchange_inventory", reason)
		i.out.ExchangeInventory.Unavailable = &Unavailable{Reason: model.Incomplete}
		return
	}
	i.available = true
	out := &Inventory{
		PerVenue: []InventoryVenue{}, Reason: model.Ptr(model.Incomplete), ObservedAt: current.at, Window: model.W24H,
		Coverage: InventoryCoverage{Errors: current.listed("coverage_errors"), UnsupportedVenues: current.listed("unsupported_venues")},
	}
	i.out.ExchangeInventory.Inventory = out
	r, found := i.Evidence.InventoryOf(i.Window)
	if !found {
		return
	}
	out.Coverage.BalanceCounts = &BalanceCounts{r.CompleteBalances, r.ObservedBalances, r.ComparableBalances}
	out.Change24h, out.ChangePct = r.Change, r.Pct
	if r.Change != nil {
		out.Reason = nil
	}
	for n := range r.Venues {
		out.PerVenue = append(out.PerVenue, InventoryVenue{
			r.Venues[n], r.ChainIDs[n], r.Contracts[n], &r.QtyNative[n], &r.ChgNative[n], r.ChgPct[n],
		})
	}
	if i.params.HistoryUsable(r.FirstAt, r.CurrentAt) && r.Samples != 0 && r.NormalLow != nil && r.NormalHigh != nil {
		out.NormalRange = &Bounds{*r.NormalLow, *r.NormalHigh}
		i.evidence = r.Pct != nil && *r.Pct > *r.NormalHigh
	}
}

func (r supplyRow) listed(name string) any {
	if value, present := r.Record[name]; present {
		return plain(value)
	}
	return []any{}
}

func (i *interpretation) flow(row record.Record, class any, present bool, exchange any) record.Record {
	flow := record.CloneRecord(row)
	if !present {
		class = ambiguous
	}
	flow["class"] = class
	switch class {
	case "UNLOCK_DISTRIBUTION", "TREASURY_INTERNAL", "MM_INVENTORY":
		i.evidence = i.evidence || exchange == true
	}
	i.out.Flows = append(i.out.Flows, flow)
	return flow
}

func (i *interpretation) within(at time.Time) bool { return !at.Before(i.Start) && at.Before(i.End) }

func recordsIn(row record.Record, key string) []record.Record {
	var found []record.Record
	for n := range record.List(row, key) {
		if item := record.Map(record.Record{"item": record.List(row, key)[n]}, "item"); item != nil {
			found = append(found, item)
		}
	}
	return found
}

func (i *interpretation) walletFlows() error {
	wallet := i.latest(kindWalletFlows)
	if wallet == nil {
		if i.latest(kindFlow, kindWalletFlow) == nil {
			i.lacks("flows", model.Incomplete)
		}
		return nil
	}
	if !wallet.available() {
		i.lacks("flows", wallet.reason())
		return nil
	}
	i.available = true
	for _, f := range recordsIn(wallet.Record, "flows") {
		if !record.Truthy(f["ts"]) {
			continue
		}
		at, err := timeprec.ParseTime(f["ts"])
		if err != nil {
			return err
		}
		if !i.within(at) {
			continue
		}
		quantity, err := decimalOf(f["qty_native"])
		if err != nil {
			return err
		}
		class, present := f["classification"]
		flow := i.flow(f, class, present, f["reaches_exchange"])
		flow["qty"] = nil
		if quantity != nil {
			flow["qty"] = *quantity
		}
	}
	return nil
}

func decimalOf(v any) (*model.Dec, error) {
	if nested := record.Map(record.Record{"value": v}, "value"); nested != nil {
		v = nested["value"]
	}
	if v == nil {
		return nil, nil
	}
	d, err := num.FromAny(v)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func (i *interpretation) singleFlows() error {
	for _, row := range i.rows {
		if row.kind != kindFlow && row.kind != kindWalletFlow || !row.available() || !i.within(row.at) {
			continue
		}
		class, present := row.Record["class"]
		i.flow(row.Record, class, present, row.Record["to_exchange"])
		i.available = true
	}
	return nil
}

func (i *interpretation) unlocks() error {
	var schedules []record.Record
	unlock := i.latest(kindUnlocks)
	switch {
	case unlock != nil && unlock.available():
		i.available = true
		schedules = recordsIn(unlock.Record, "unlocks")
	case unlock != nil:
		i.lacks("unlocks", unlock.reason())
	case i.latest(kindUnlock) == nil:
		i.lacks("unlocks", model.Incomplete)
	}
	for _, row := range i.rows {
		if row.kind == kindUnlock && row.available() {
			schedules = append(schedules, row.Record)
		}
	}
	for _, schedule := range schedules {
		stamp, dated := schedule["date"]
		if !dated {
			stamp = schedule["ts"]
		}
		if !record.Truthy(stamp) {
			continue
		}
		at, err := timeprec.ParseTime(stamp)
		if err != nil {
			return err
		}
		if at.Before(i.End) || at.After(i.End.Add(unlockHorizon)) {
			continue
		}
		i.available = true
		planned := record.CloneRecord(schedule)
		planned["inference"] = "POTENTIAL_SUPPLY_IS_NOT_A_SALE"
		for _, name := range [...]string{"pct_circulating", "recipient_class", "transferable"} {
			planned[name] = schedule[name]
		}
		i.out.Unlocks = append(i.out.Unlocks, planned)
	}
	return nil
}

func (i *interpretation) lending() error {
	i.out.Lending = Unavailable{Reason: model.Incomplete}
	row := i.latest(kindLending)
	if row == nil || !row.available() {
		var reason any = model.Incomplete
		if row != nil {
			reason = row.reason()
		}
		i.lacks("lending", reason)
		return nil
	}
	i.available = true
	lending := record.CloneRecord(row.Record)
	if _, present := row.Record["pools"]; present {
		pools := []any{}
		for _, pool := range recordsIn(lending, "pools") {
			pool["borrow_apr"], pool["borrow_apr_reason"], pool["chg_24h"] = nil, notEstimable, nil
			for _, r := range i.Evidence.Pools {
				if r.PoolID == record.Str(pool, "pool_id") && r.Chg24h != nil {
					pool["chg_24h"] = *r.Chg24h
				}
			}
			pools = append(pools, pool)
		}
		lending["pools"], lending["borrow_apr"], lending["reason"] = pools, nil, "APY_IS_NOT_APR"
	}
	lending["window"] = model.W24H
	i.out.Lending = lending
	return nil
}

func (i *interpretation) chains() {
	if len(i.Evidence.Chains) == 0 {
		i.lacks("stablecoin_chain", model.Incomplete)
	}
	for _, r := range i.Evidence.Chains {
		if !r.Available() {
			i.lacks("stablecoin_chain", *r.Reason)
			continue
		}
		i.available = true
		chain := Chain{Chain: r.Chain, SupplyUSD: r.SupplyUSD, Change24h: r.SupplyChg24h, Change7d: r.SupplyChg7d}
		if r.SupplyUSD == nil {
			chain.Reason = model.Ptr(model.Incomplete)
		}
		i.out.ChainContexts = append(i.out.ChainContexts, chain)
	}
	if len(i.out.ChainContexts) > 0 {
		i.out.StablecoinChain.Chain = &i.out.ChainContexts[0]
	} else {
		i.out.StablecoinChain.Unavailable = &Unavailable{Reason: model.Incomplete}
	}
}
