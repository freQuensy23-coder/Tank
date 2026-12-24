package pipeline

import (
	"context"
	"errors"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

type filter struct{ *Pipeline }

var _ workloop.Source[string, rows.Item] = filter{}

func (f filter) Due(ctx context.Context, now time.Time, busy []string, n int) ([]rows.Item, error) {
	return newsdb.Due(ctx, f.Store, newsdb.StageFilter, now, busy, n)
}

func (f filter) Key(item rows.Item) string { return item.ItemID }

func (f filter) Do(ctx context.Context, item rows.Item) workloop.Outcome {
	cutoff, err := f.cutoff("filter_cutoff")
	if err != nil {
		return workloop.Retry(err)
	}
	given, err := f.ask(ctx, item)
	if err != nil {
		return workloop.Retry(err)
	}
	score, usage := given.score, given.usage
	err = f.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := newsdb.AddScore(ctx, tx, item.ItemID, newsdb.Score{
			Relevance: &score, Calls: 1, TokensIn: usage.TokensIn, TokensOut: usage.TokensOut, Now: f.Clock.Now(),
		}); err != nil {
			return err
		}
		if score < cutoff {
			if _, err := newsdb.FilterOut(ctx, tx, item.ItemID); err != nil {
				return err
			}
		} else {
			tx.AfterCommit(func(context.Context) { f.routeLoop.Wake() })
		}
		return f.OpsCards.Items(ctx, tx, item.ItemID)
	})
	if err != nil {
		return workloop.Retry(err)
	}
	f.forget(item.ItemID)
	return workloop.Done()
}

func (f filter) ask(ctx context.Context, item rows.Item) (answer, error) {
	state := f.views.FilterState(f.views.Item(item))
	key, err := record.SHA256(state)
	if err != nil {
		return answer{}, err
	}
	if given, ok := f.known(item.ItemID, key); ok {
		return given, nil
	}
	score, usage, err := f.Classifier.Score(ctx, f.views.FilterQuestion(), state)
	if err != nil {
		if usage != (contracts.Usage{}) {
			err = errors.Join(err, f.spend(ctx, item.ItemID, usage))
		}
		return answer{}, err
	}
	given := answer{score: score, usage: usage}
	f.remember(item.ItemID, key, given)
	return given, nil
}

func (f filter) Later(ctx context.Context, item rows.Item, at time.Time) error {
	return newsdb.Later(ctx, f.Store, item.ItemID, at)
}

func (f filter) Fail(ctx context.Context, item rows.Item, class string, _ bool, after time.Duration) error {
	return f.fail(ctx, item, class, newsdb.StageFilter, after)
}
