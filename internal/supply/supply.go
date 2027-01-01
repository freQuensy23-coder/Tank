package supply

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/ratebudget"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
)

const (
	loopSleep    = time.Minute
	longestState = 24 * time.Hour
	seriesReach  = 8 * 24 * time.Hour
	incomplete   = "INCOMPLETE"
	loggerName   = "tank.market.supply"
)

type Deps struct {
	Store     *store.Store
	Gen       *config.Generation
	Clock     clock.Clock
	Log       *slog.Logger
	Budgets   *ratebudget.Budgets
	Transport http.RoundTripper
}

type unsavedError struct{ error }

func (e *unsavedError) Unwrap() error { return e.error }

type due struct {
	tokenID string
	kind    rows.SupplyKind
}

type step struct {
	kind rows.SupplyKind
	read func(ctx context.Context, token record.Record) error
}

type Reader struct {
	store             *store.Store
	clock             clock.Clock
	log               *slog.Logger
	replay            bool
	key               string
	secrets           []string
	tokens            []record.Record
	wallets           []walletList
	catalog           record.Record
	pools             map[string]record.Record
	web               *web
	budget            *etherscanBudget
	steps             []step
	decimals          map[string]int
	unsupportedChains map[string]bool
	save              func(ctx context.Context, obs rows.SupplyObs) error

	refreshed   map[due]time.Time
	resumed     bool
	longestPass time.Duration
	deferred    []string
	lending     *lendingPools
}

func New(d Deps) (*Reader, error) {
	if d.Store == nil || d.Gen == nil || d.Clock == nil || d.Log == nil || d.Budgets == nil {
		return nil, errors.New("supply: the store, the configuration, the clock, the log and the request budgets are required")
	}
	registry, err := d.Gen.YAML("registry")
	if err != nil {
		return nil, err
	}
	settings := d.Gen.Settings()
	r := &Reader{
		store: d.Store, clock: d.Clock, log: d.Log.With(redact.LoggerKey, loggerName), replay: settings.Replay,
		key: settings.EtherscanAPIKey.Reveal(), secrets: settings.Secrets(), tokens: records(registry, "tokens"),
		catalog: record.Map(registry, "lending_pool_catalog"), pools: map[string]record.Record{},
		web:               newWeb(d.Clock, d.Budgets, settings.UserAgent, d.Transport),
		decimals:          map[string]int{},
		unsupportedChains: map[string]bool{},
		refreshed:         map[due]time.Time{},
	}
	for _, pool := range records(r.catalog, "pools") {
		r.pools[record.Str(pool, "pool_id")] = pool
	}
	if r.wallets, err = walletLists(d.Gen); err != nil {
		return nil, err
	}
	if r.budget, err = newEtherscanBudget(d.Gen, d.Clock, d.Budgets); err != nil {
		return nil, err
	}
	r.save = r.insert
	r.steps = []step{
		{rows.SupplyUnlocks, r.readUnlocks},
		{rows.SupplyInventory, r.readInventory},
		{rows.SupplyLending, r.readLending},
		{rows.SupplyChainLiquidity, r.readChainLiquidity},
		{rows.SupplyFundamentals, r.readFundamentals},
	}
	return r, nil
}

func records(r record.Record, key string) []record.Record {
	var found []record.Record
	for _, item := range record.List(r, key) {
		if row, ok := item.(record.Record); ok {
			found = append(found, row)
		}
	}
	return found
}

func Cadences(hot bool) map[rows.SupplyKind]time.Duration {
	inventory := 6 * time.Hour
	if hot {
		inventory = 15 * time.Minute
	}
	return map[rows.SupplyKind]time.Duration{
		rows.SupplyInventory:      inventory,
		rows.SupplyWalletFlows:    inventory,
		rows.SupplyUnlocks:        24 * time.Hour,
		rows.SupplyLending:        30 * time.Minute,
		rows.SupplyChainLiquidity: 6 * time.Hour,
		rows.SupplyFundamentals:   6 * time.Hour,
	}
}

func refreshDue(age, cadence, cycle time.Duration) bool {
	return age >= max(0, min(cadence/10*9, cadence-2*cycle))
}

func (r *Reader) Run(ctx context.Context) error {
	if r.replay {
		return nil
	}
	for {
		if err := r.guarded(ctx); err != nil && ctx.Err() == nil {
			r.log.Warn("supply capture failed: "+fault.KindOf(err), "at", fault.Site(err))
		}
		if err := r.clock.Sleep(ctx, loopSleep); err != nil {
			return err
		}
	}
}

func (r *Reader) guarded(ctx context.Context) (err error) {
	defer func() {
		if caught := recover(); caught != nil {
			err = fault.Wrap(fault.Panic, nil, "supply capture stopped by a %T", caught)
		}
	}()
	active, err := capturedb.Active(ctx, r.store, r.clock.Now())
	if err != nil {
		return err
	}
	hot := make(map[string]bool, len(active))
	for _, target := range active {
		hot[target.TokenID] = true
	}
	return r.pass(ctx, hot)
}

func (r *Reader) pass(ctx context.Context, hot map[string]bool) error {
	started, now := r.clock.Mono(), r.clock.Now()
	cycle := r.longestPass + loopSleep
	if !r.resumed {
		if err := r.resume(ctx, now); err != nil {
			return err
		}
		r.resumed = true
	}
	r.budget.openPass()
	waiting := map[string]*deferredError{}
	for _, token := range r.mostOverdueFirst(hot, now) {
		tokenID := record.Str(token, "token_id")
		periods := Cadences(hot[tokenID])
		for _, step := range r.steps {
			at := due{tokenID, step.kind}
			if last, known := r.refreshed[at]; known && !refreshDue(now.Sub(last), periods[step.kind], cycle) {
				continue
			}
			err := r.attempt(ctx, step, token)
			if stopped := ctx.Err(); stopped != nil {
				return stopped
			}
			var unsaved *unsavedError
			if errors.As(err, &unsaved) {
				return err
			}
			var later *deferredError
			if errors.As(err, &later) {
				waiting[tokenID] = later
				continue
			}
			if err != nil {
				if err := r.record(ctx, token, step.kind, "", cmp.Or(err.Error(), incomplete), nil); err != nil {
					return err
				}
			}
			r.refreshed[at] = now
		}
	}
	r.reportBudget(waiting)
	r.longestPass = max(r.longestPass, r.clock.Mono()-started)
	return nil
}

func (r *Reader) attempt(ctx context.Context, step step, token record.Record) (err error) {
	defer func() {
		if caught := recover(); caught != nil {
			err = fault.Wrap(fault.Panic, nil, "supply reading stopped by a %T", caught)
			r.log.Warn("supply reading failed: "+fault.KindOf(err), "at", fault.Site(err))
		}
	}()
	return step.read(ctx, token)
}

func (r *Reader) resume(ctx context.Context, now time.Time) error {
	for _, token := range r.tokens {
		tokenID := record.Str(token, "token_id")
		newest, err := capturedb.NewestSupply(ctx, r.store, tokenID, now)
		if err != nil {
			return err
		}
		for _, row := range newest {
			at := due{tokenID, row.Kind}
			if row.Kind != rows.SupplyWalletFlows && now.Sub(row.TS) <= longestState && row.TS.After(r.refreshed[at]) {
				r.refreshed[at] = row.TS
			}
		}
	}
	return nil
}

func (r *Reader) mostOverdueFirst(hot map[string]bool, now time.Time) []record.Record {
	overdue := func(token record.Record) float64 {
		tokenID := record.Str(token, "token_id")
		last, known := r.refreshed[due{tokenID, rows.SupplyInventory}]
		if !known {
			return math.Inf(1)
		}
		return now.Sub(last).Seconds() / Cadences(hot[tokenID])[rows.SupplyInventory].Seconds()
	}
	sorted := slices.Clone(r.tokens)
	slices.SortStableFunc(sorted, func(a, b record.Record) int { return cmp.Compare(overdue(b), overdue(a)) })
	return sorted
}

func (r *Reader) reportBudget(waiting map[string]*deferredError) {
	var reasons, tokens []string
	frees := math.Inf(1)
	for tokenID, later := range waiting {
		tokens = append(tokens, tokenID)
		if !slices.Contains(reasons, later.reason) {
			reasons = append(reasons, later.reason)
		}
		frees = min(frees, later.retry.Seconds())
	}
	slices.Sort(reasons)
	slices.Sort(tokens)
	switch {
	case len(reasons) > 0 && !slices.Equal(reasons, r.deferred):
		r.log.Warn(fmt.Sprintf("Etherscan budget %s (%s requests/day): exchange inventory and wallet flows of %s deferred, budget frees in %.0f s",
			strings.Join(reasons, "/"), r.budget.limit(), strings.Join(tokens, ", "), frees))
	case len(reasons) == 0 && len(r.deferred) > 0:
		r.log.Info("Etherscan budget: deferred exchange inventory and wallet flow refreshes resumed")
	}
	r.deferred = reasons
}

func (r *Reader) record(ctx context.Context, token record.Record, kind rows.SupplyKind, chain, reason string, payload record.Record) error {
	obs := rows.SupplyObs{TokenID: record.Str(token, "token_id"), Kind: kind, Chain: chain, Payload: record.Record{}, TS: r.clock.Now()}
	if reason != "" {
		text := r.clean(reason).(string)
		obs.Reason = &text
	}
	if payload != nil {
		plain, err := record.Jsonable(payload)
		if err != nil {
			return err
		}
		obs.Payload = r.clean(plain).(record.Record)
	}
	if err := r.save(ctx, obs); err != nil {
		return &unsavedError{err}
	}
	return nil
}

func (r *Reader) insert(ctx context.Context, obs rows.SupplyObs) error {
	return r.store.InTx(ctx, func(ctx context.Context, tx store.Tx) error { return capturedb.AddSupply(ctx, tx, obs) })
}

func (r *Reader) clean(value any) any {
	switch x := value.(type) {
	case string:
		for _, secret := range r.secrets {
			if secret != "" {
				x = strings.ReplaceAll(x, secret, redact.Mask)
			}
		}
		return x
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = r.clean(item)
		}
		return out
	case record.Record:
		out := make(record.Record, len(x))
		for key, item := range x {
			out[r.clean(key).(string)] = r.clean(item)
		}
		return out
	}
	return value
}

func unlessAvailable(available bool, reason string) string {
	if available {
		return ""
	}
	return reason
}
