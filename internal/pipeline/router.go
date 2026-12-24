package pipeline

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

const (
	decisionAdded      = "ADDED"
	decisionNewSession = "NEW_SESSION"
	basisInstrument    = "INSTRUMENT_ASSET"
)

var (
	errNotOpen = errors.New("the chosen event is not open any more")
	errSettled = errors.New("the item was settled meanwhile")
)

type router struct {
	*Pipeline
	window, wait time.Duration

	mu      sync.Mutex
	answers map[string]map[string]float64
}

var _ workloop.Source[string, rows.Item] = (*router)(nil)

func (r *router) Due(ctx context.Context, now time.Time, busy []string, n int) ([]rows.Item, error) {
	return newsdb.Due(ctx, r.Store, newsdb.StageRoute, now, busy, n)
}

func (r *router) Key(item rows.Item) string { return item.ItemID }

func (r *router) Do(ctx context.Context, item rows.Item) workloop.Outcome {
	now := r.Clock.Now()
	related := relationOf(item)
	if deadline := item.ObservedAt.Add(r.wait); !related.empty() && now.Before(deadline) {
		sibling, waits, err := r.sibling(ctx, item, related, now)
		if err != nil {
			return workloop.Retry(err)
		}
		if waits {
			r.Log.Info("Routing waits for the event of sibling "+sibling, "item_id", item.ItemID)
			return workloop.Later(earlier(now.Add(siblingRecheck), deadline))
		}
	}
	for {
		route, err := r.choose(ctx, item, related, now)
		if err != nil {
			return workloop.Retry(err)
		}
		err = r.give(ctx, item, route)
		switch {
		case errors.Is(err, errNotOpen):
			continue
		case err != nil && !errors.Is(err, errSettled):
			return workloop.Retry(err)
		}
		r.forget(item.ItemID)
		return workloop.Done()
	}
}

func earlier(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func (r *router) choose(ctx context.Context, item rows.Item, related relation, now time.Time) (rows.Route, error) {
	if len(related.assets) > 0 {
		event, found, err := r.instrumentEvent(ctx, item, related.assets, now)
		if err != nil {
			return rows.Route{}, err
		}
		if found {
			return rows.Route{Decision: decisionAdded, EventID: event, Basis: basisInstrument}, nil
		}
	}
	open, err := r.openEvents(ctx, now)
	if err != nil {
		return rows.Route{}, err
	}
	view := r.views.Item(item)
	candidates := r.views.related(view, open)
	if len(candidates) == 0 {
		return rows.Route{Decision: decisionNewSession}, nil
	}
	cutoff, err := r.cutoff("routing_cutoff")
	if err != nil {
		return rows.Route{}, err
	}
	scores, err := r.score(ctx, item.ItemID, view, candidates)
	if err != nil {
		return rows.Route{}, err
	}
	route := rows.Route{Decision: decisionNewSession, Scores: map[string]float64{}}
	for i, event := range candidates {
		id := record.Str(event, "event_id")
		route.Candidates = append(route.Candidates, id)
		route.Scores[id] = scores[i]
	}
	if winner := winner(route.Candidates, route.Scores, cutoff); winner != "" {
		route.Decision, route.EventID = decisionAdded, winner
	}
	return route, nil
}

func winner(candidates []string, scores map[string]float64, cutoff float64) string {
	best, highest := "", -1.0
	for _, id := range candidates {
		if score := scores[id]; score >= cutoff && score > highest {
			best, highest = id, score
		}
	}
	return best
}

func (r *router) score(ctx context.Context, itemID string, view record.Record, candidates []record.Record) ([]float64, error) {
	scores, failures := make([]float64, len(candidates)), make([]error, len(candidates))
	usages := make([]contracts.Usage, len(candidates))
	paid := make([]bool, len(candidates))
	var asking sync.WaitGroup
	for i, event := range candidates {
		state := r.views.RouteState(view, event)
		key, err := record.SHA256(state)
		if err != nil {
			return nil, err
		}
		if known, ok := r.known(itemID, key); ok {
			scores[i] = known
			continue
		}
		asking.Go(func() {
			defer func() {
				if caught := recover(); caught != nil {
					failures[i] = fault.Wrap(fault.Panic, nil, "Decision-1 call panicked")
				}
			}()
			scores[i], usages[i], failures[i] = r.Classifier.Score(ctx, r.views.RouteQuestion(), state)
			if failures[i] == nil {
				r.remember(itemID, key, scores[i])
			}
			paid[i] = failures[i] == nil || usages[i] != (contracts.Usage{})
		})
	}
	asking.Wait()
	spent := newsdb.Score{Now: r.Clock.Now()}
	for i, usage := range usages {
		if paid[i] {
			spent.Calls++
			spent.TokensIn += usage.TokensIn
			spent.TokensOut += usage.TokensOut
		}
	}
	failure := errors.Join(failures...)
	if spent.Calls > 0 {
		failure = errors.Join(failure, newsdb.AddScore(ctx, r.Store, itemID, spent))
	}
	return scores, failure
}

func (r *router) known(itemID, key string) (float64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	score, ok := r.answers[itemID][key]
	return score, ok
}

func (r *router) remember(itemID, key string, score float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.answers[itemID] == nil {
		r.answers[itemID] = map[string]float64{}
	}
	r.answers[itemID][key] = score
}

func (r *router) forget(itemID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.answers, itemID)
}

func (r *router) give(ctx context.Context, item rows.Item, route rows.Route) error {
	return r.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		to, kind, route := contracts.Address{NewSubject: true}, contracts.NewItem, route
		if route.EventID != "" {
			event, err := eventsdb.LockSurvivor(ctx, tx, route.EventID)
			if err != nil {
				return err
			}
			if event.Lifecycle != rows.LifecycleOpen {
				return errNotOpen
			}
			if _, err := store.Affected(ctx, tx, freshNewsSQL, pgx.NamedArgs{"id": event.EventID, "now": r.Clock.Now()}); err != nil {
				return err
			}
			route.EventID = event.EventID
			to, kind = contracts.Address{EventID: event.EventID}, contracts.ItemAdded
		}
		routed := item
		routed.Route = &route
		posted, err := r.Sessions.PostItem(ctx, tx, to, routed, kind, item.Priority)
		if err == nil && posted.Duplicate {
			err = errSettled
		}
		return err
	})
}

func (r *router) Later(ctx context.Context, item rows.Item, at time.Time) error {
	return newsdb.Later(ctx, r.Store, item.ItemID, at)
}

func (r *router) Fail(ctx context.Context, item rows.Item, class string, _ bool, after time.Duration) error {
	status, err := r.fail(ctx, item, class, newsdb.StageRoute, after)
	if err == nil && status != rows.ItemNew {
		r.forget(item.ItemID)
	}
	return err
}
