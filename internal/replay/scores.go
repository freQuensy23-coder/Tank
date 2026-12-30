package replay

import (
	"context"
	"strconv"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/pipeline"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const (
	scoreVersion = "replay"

	freshEventsSQL = `SELECT event_id, statement, token_ids, entities, lifecycle, merged_into, known_at, last_news_at
FROM tank.events ORDER BY event_id COLLATE "C"`
)

type classifier struct {
	c     *Case
	store *store.Store
	views *pipeline.Views
	abort *abort
}

var _ contracts.Classifier = (*classifier)(nil)

func (*classifier) PromptVersion() string { return scoreVersion }

func (s *classifier) Score(
	ctx context.Context, question contracts.Question, state any,
) (float64, contracts.Usage, error) {
	wanted, err := record.SHA256(state)
	if err != nil {
		return 0, contracts.Usage{}, err
	}
	var value float64
	var found bool
	if question.Name == s.views.FilterQuestion().Name {
		value, found, err = s.relevant(ctx, wanted)
	} else {
		value, found, err = s.sameEvent(ctx, wanted)
	}
	if err == nil && !found {
		err = s.abort.set(refuse("missing score"))
	}
	return value, contracts.Usage{}, err
}

func (s *classifier) stored(ctx context.Context) (map[string]record.Record, error) {
	views := map[string]record.Record{}
	for _, item := range s.c.items {
		if views[item.Ref] != nil {
			continue
		}
		row, err := newsdb.Get(ctx, s.store, item.Row.ItemID)
		if err != nil {
			return nil, err
		}
		if row != nil && row.Body != nil {
			views[item.Ref] = s.views.Item(*row)
		}
	}
	return views, nil
}

func (s *classifier) relevant(ctx context.Context, wanted string) (float64, bool, error) {
	views, err := s.stored(ctx)
	if err != nil {
		return 0, false, err
	}
	for _, given := range s.c.scores {
		if given.question != questionRelevant || views[given.item] == nil {
			continue
		}
		state, err := record.SHA256(s.views.FilterState(views[given.item]))
		if err != nil {
			return 0, false, err
		}
		if state == wanted {
			return given.value, true, nil
		}
	}
	return 0, false, nil
}

func (s *classifier) sameEvent(ctx context.Context, wanted string) (float64, bool, error) {
	views, err := s.stored(ctx)
	if err != nil {
		return 0, false, err
	}
	fresh, err := store.Collect[rows.Event](ctx, s.store, freshEventsSQL, nil)
	if err != nil {
		return 0, false, err
	}
	events := map[string]record.Record{}
	for i, event := range fresh {
		events["e"+strconv.Itoa(i+1)] = pipeline.Event(event)
	}
	for _, given := range s.c.scores {
		if given.question != questionSameEvent || views[given.item] == nil || events[given.candidate] == nil {
			continue
		}
		state, err := record.SHA256(s.views.RouteState(views[given.item], events[given.candidate]))
		if err != nil {
			return 0, false, err
		}
		if state == wanted {
			return given.value, true, nil
		}
	}
	return 0, false, nil
}
