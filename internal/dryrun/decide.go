package dryrun

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const (
	articleLimit = 2 * time.Hour

	busySQL = `SELECT EXISTS (SELECT FROM tank.agent_sessions WHERE status = 'OPEN' AND turn_started_at IS NOT NULL)
	OR EXISTS (SELECT FROM tank.telegram_messages WHERE kind = 'ALERT' AND status = 'PENDING')`

	lastMessageSQL = `SELECT coalesce(max(id), 0) FROM tank.agent_messages`

	decisionSQL = `SELECT send, coalesce(text, '') AS text, coalesce(source_url, '') AS source_url, reason, created_at
FROM tank.decisions WHERE item_id = @item ORDER BY created_at DESC, decision_id DESC LIMIT 1`

	spentSQL = `SELECT count(*) AS calls, coalesce(sum(coalesce(tokens_in, 0)::bigint + coalesce(tokens_out, 0)), 0)::bigint AS tokens
FROM tank.agent_messages WHERE id > @after AND kind IN ('ASSISTANT', 'SUMMARY')`
)

type Outcome struct {
	Item                                   Item
	Sent                                   bool
	Text, SourceURL, Reason, Failure, Case string
	Minutes                                float64
	Calls                                  int
	Tokens                                 int64
}

type decision struct {
	Send                    bool
	Text, SourceURL, Reason string
	CreatedAt               time.Time
}

type spent struct {
	Calls  int
	Tokens int64
}

func Decide(ctx context.Context, d Deps, items []Item) ([]Outcome, error) {
	if d.Parallel < 1 {
		return nil, fault.Value("At least one case has to run")
	}
	s, err := openServer(ctx, d.ServerURL, d.IDs)
	if err != nil {
		return nil, err
	}
	cases := casesOf(items)
	found := make([][]Outcome, len(cases))
	places := make(chan struct{}, d.Parallel)
	var running sync.WaitGroup
	for i, one := range cases {
		places <- struct{}{}
		running.Go(func() {
			defer func() { <-places }()
			found[i] = d.rehearse(ctx, s, one)
		})
	}
	running.Wait()
	return slices.Concat(found...), errors.Join(ctx.Err(), s.close(ctx))
}

type group struct {
	name  string
	items []Item
}

func casesOf(items []Item) []group {
	var cases []group
	for i, item := range items {
		at := -1
		if item.Case != "" {
			at = slices.IndexFunc(cases, func(g group) bool { return g.name == item.Case })
		}
		if at < 0 {
			name := item.Case
			if name == "" {
				name = fmt.Sprintf("article-%d", i+1)
			}
			at, cases = len(cases), append(cases, group{name: name})
		}
		cases[at].items = append(cases[at].items, item)
	}
	for i := range cases {
		cases[i].items = inOrder(cases[i].items)
	}
	return cases
}

func (d Deps) rehearse(ctx context.Context, s *server, one group) []Outcome {
	outcomes := make([]Outcome, len(one.items))
	for i, item := range one.items {
		outcomes[i] = Outcome{Item: item, Case: one.name}
	}
	next := 0
	err := fault.Guard(func() error {
		return d.play(ctx, s, one.items[0].ObservedAt, mode{agent: true, scores: true}, func(ctx context.Context, on *scene) error {
			for ; next < len(outcomes); next++ {
				if err := on.decide(ctx, &outcomes[next]); err != nil {
					return err
				}
			}
			return nil
		})
	})
	if err == nil {
		return outcomes
	}
	d.Log.Error("A case of the dry run did not complete", "case", one.name, "error", fault.KindOf(err), "site", fault.Site(err))
	for ; next < len(outcomes); next++ {
		outcomes[next].Failure = failure(err)
	}
	return outcomes
}

func failure(err error) string {
	if text, ok := fault.SafeText(err); ok {
		return text
	}
	return fault.KindOf(err)
}

func (on *scene) decide(ctx context.Context, o *Outcome) error {
	limited, cancel := context.WithTimeoutCause(ctx, articleLimit, errTooLong)
	defer cancel()
	before, _, err := store.One[int64](limited, on.Store, lastMessageSQL, nil)
	if err != nil {
		return err
	}
	id, err := on.give(limited, o.Item)
	if err != nil {
		return err
	}
	given := on.Clock.Now()
	var item *rows.Item
	if err := on.wait(limited, func(ctx context.Context) (ready bool, err error) {
		item, ready, err = on.settled(ctx, id)
		return ready, err
	}); err != nil {
		if ctx.Err() == nil && limited.Err() != nil {
			err = context.Cause(limited)
		}
		return err
	}
	return on.read(ctx, o, item, given, before)
}

func (on *scene) settled(ctx context.Context, id string) (*rows.Item, bool, error) {
	item, err := newsdb.Get(ctx, on.Store, id)
	if err != nil || item == nil || item.Status == rows.ItemNew || item.Status == rows.ItemWithAgent {
		return item, false, err
	}
	busy, _, err := store.One[bool](ctx, on.Store, busySQL, nil)
	return item, !busy, err
}

func (on *scene) read(ctx context.Context, o *Outcome, item *rows.Item, given time.Time, before int64) error {
	used, _, err := store.One[spent](ctx, on.Store, spentSQL, pgx.NamedArgs{"after": before})
	if err != nil {
		return err
	}
	o.Calls, o.Tokens = used.Calls, used.Tokens
	made, found, err := store.One[decision](ctx, on.Store, decisionSQL, pgx.NamedArgs{"item": item.ItemID})
	if err != nil {
		return err
	}
	if !found {
		o.Minutes, o.Failure = on.Clock.Now().Sub(given).Minutes(), undecided(*item)
		return nil
	}
	o.Minutes, o.Sent = made.CreatedAt.Sub(given).Minutes(), made.Send
	o.Text, o.SourceURL, o.Reason = made.Text, made.SourceURL, made.Reason
	return nil
}

func undecided(item rows.Item) string {
	switch {
	case item.Status == rows.ItemFilteredOut && item.Relevance != nil:
		return fmt.Sprintf("the filter took it out, relevance %.2f", *item.Relevance)
	case item.Outcome != nil:
		return string(item.Status) + ": " + *item.Outcome
	}
	return string(item.Status)
}
