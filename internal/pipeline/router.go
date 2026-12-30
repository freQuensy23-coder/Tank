package pipeline

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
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

	routingCalls   = 8
	statementLimit = 300
)

var (
	errNotOpen = errors.New("the chosen event is not open any more")
	errSettled = errors.New("the item was settled meanwhile")
)

type router struct {
	*Pipeline
	window time.Duration
	most   int
}

var _ workloop.Source[string, rows.Item] = (*router)(nil)

func (r *router) Due(ctx context.Context, now time.Time, busy []string, n int) ([]rows.Item, error) {
	return newsdb.Due(ctx, r.Store, newsdb.StageRoute, now, busy, n)
}

func (r *router) Key(item rows.Item) string { return item.ItemID }

func (r *router) Do(ctx context.Context, item rows.Item) workloop.Outcome {
	for {
		route, err := r.choose(ctx, item, r.Clock.Now())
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

func (r *router) choose(ctx context.Context, item rows.Item, now time.Time) (rows.Route, error) {
	if assets := assetsOf(item); len(assets) > 0 {
		event, found, err := r.instrumentEvent(ctx, item, assets, now)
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
	if left := len(candidates) - r.most; left > 0 {
		r.Log.Warn("The oldest candidates were left out", "item_id", item.ItemID, "left_out", left)
		candidates = candidates[:r.most]
	}
	slices.SortFunc(candidates, func(a, b record.Record) int {
		return strings.Compare(record.Str(a, "event_id"), record.Str(b, "event_id"))
	})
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
	places := make(chan struct{}, routingCalls)
	var asking sync.WaitGroup
	for i, event := range candidates {
		state := r.views.RouteState(view, event)
		key, err := record.SHA256(state)
		if err != nil {
			return nil, err
		}
		if known, ok := r.known(itemID, key); ok {
			scores[i] = known.score
			continue
		}
		asking.Go(func() {
			places <- struct{}{}
			defer func() { <-places }()
			defer func() {
				if recover() != nil {
					r.Log.Error("Decision-1 call panicked", "class", string(fault.Panic), "at", fault.PanicSite())
					failures[i] = fault.Wrap(fault.Panic, nil, "Decision-1 call panicked")
				}
			}()
			scores[i], usages[i], failures[i] = r.Classifier.Score(ctx, r.views.RouteQuestion(), state)
			if failures[i] == nil {
				r.remember(itemID, key, answer{score: scores[i], usage: usages[i]})
			}
			paid[i] = failures[i] == nil || usages[i] != (contracts.Usage{})
		})
	}
	asking.Wait()
	var spent []contracts.Usage
	for i, usage := range usages {
		if paid[i] {
			spent = append(spent, usage)
		}
	}
	return scores, errors.Join(errors.Join(failures...), r.spend(ctx, itemID, spent...))
}

func (r *router) give(ctx context.Context, item rows.Item, route rows.Route) error {
	return r.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		eventID, kind, err := r.story(ctx, tx, item, route)
		if err != nil {
			return err
		}
		if kind == contracts.ItemAdded {
			route.EventID = eventID
		}
		routed := item
		routed.Route = &route
		posted, err := r.Sessions.PostItem(ctx, tx, eventID, routed, kind)
		if err == nil && posted.Duplicate {
			err = errSettled
		}
		return err
	})
}

func (r *router) story(ctx context.Context, tx store.Tx, item rows.Item, route rows.Route) (string, contracts.InputKind, error) {
	if route.EventID == "" {
		event := r.newStory(item)
		return event.EventID, contracts.NewItem, eventsdb.Create(ctx, tx, event)
	}
	event, err := eventsdb.LockSurvivor(ctx, tx, route.EventID)
	if err == nil && event.Lifecycle != rows.LifecycleOpen {
		err = errNotOpen
	}
	if err != nil {
		return "", "", err
	}
	return event.EventID, contracts.ItemAdded, eventsdb.FreshNews(ctx, tx, event.EventID, r.Clock.Now())
}

func (r *router) newStory(item rows.Item) rows.Event {
	tokenIDs, entities := r.views.Identities(item)
	return rows.Event{
		EventID: r.IDs.NewID(rows.PrefixEvent), Statement: statement(item), TokenIDs: tokenIDs, Entities: entities,
		Lifecycle: rows.LifecycleOpen, KnownAt: item.ObservedAt, LastNewsAt: r.Clock.Now(),
	}
}

func statement(item rows.Item) string {
	if item.Title != nil {
		if title := pytext.CollapseSpace(*item.Title); title != "" {
			return title
		}
	}
	if item.Body != nil {
		if text := pytext.CollapseSpace(*item.Body); text != "" {
			return pytext.Slice(text, 0, statementLimit)
		}
	}
	if item.URL != nil {
		return *item.URL
	}
	return ""
}

func (r *router) Later(ctx context.Context, item rows.Item, at time.Time) error {
	return newsdb.Later(ctx, r.Store, item.ItemID, at)
}

func (r *router) Fail(ctx context.Context, item rows.Item, class string, _ bool, after time.Duration) error {
	return r.fail(ctx, item, class, newsdb.StageRoute, after)
}
