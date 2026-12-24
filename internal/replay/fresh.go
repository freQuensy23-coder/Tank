package replay

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const (
	pollEvery = 10 * time.Millisecond

	turnFailed   = "replay agent turn failed before a settled completion"
	turnEnded    = "replay agent session terminated before a settled completion"
	noFirstItem  = "insufficient_fixture: initial source item is absent"
	noItem       = "insufficient_fixture: replay source item or timestamp is absent"
	notFired     = "Recorded timer predicate does not fire for the actual fresh object at its original trigger"
	tooLate      = "Original condition trigger predates the fresh available-state clock"
	notDelivered = "Fresh routing did not deliver the recorded item message: "
	notFinished  = "incomplete_replay: source extraction did not finish: "

	progressSQL = `SELECT
  EXISTS (SELECT FROM tank.agent_sessions WHERE status = 'FAILED' OR status = 'OPEN' AND next_turn_at IS NOT NULL) AS failed,
  EXISTS (SELECT FROM tank.agent_messages m JOIN tank.agent_sessions s USING (session_id)
    WHERE m.seq IS NULL AND s.status = 'CLOSED') AS ended,
  EXISTS (SELECT FROM tank.agent_sessions WHERE status = 'OPEN' AND turn_started_at IS NOT NULL)
    OR EXISTS (SELECT FROM tank.agent_messages m JOIN tank.agent_sessions s USING (session_id)
      WHERE m.seq IS NULL AND s.status = 'OPEN') AS working,
  EXISTS (SELECT FROM tank.items WHERE status = 'NEW' AND attempts > 0) AS unrouted,
  EXISTS (SELECT FROM tank.items
    WHERE status = 'NEW' AND content_hash IS NOT NULL AND next_attempt_at <= @now::timestamptz) AS due,
  (SELECT min(next_attempt_at) FROM tank.items WHERE status = 'NEW' AND content_hash IS NOT NULL) AS next_item`

	inputsSQL = `SELECT id, dedup_key, content->'payload'->>'kind' AS kind FROM tank.agent_messages
WHERE kind = 'INPUT' AND id > @after ORDER BY id`

	lastInputSQL = `SELECT coalesce(max(id), 0) FROM tank.agent_messages`

	turnsSQL = `SELECT count(*) FROM tank.agent_messages WHERE kind = 'INPUT' AND seq IS NOT NULL`
)

type progress struct {
	Failed, Ended, Working, Unrouted, Due bool
	NextItem                              *time.Time
}

type inputRow struct {
	ID       int64
	DedupKey string
	Kind     string
}

func (r *run) freshSession(ctx context.Context) error {
	if err := r.loader.load(ctx); err != nil {
		return err
	}
	first, err := newsdb.Get(ctx, r.world.Store, r.c.itemID(r.c.messages[0].item))
	if err != nil {
		return err
	}
	if first == nil || first.Body == nil {
		return refuse(noFirstItem)
	}
	r.background(ctx, r.services.Sessions.Run)
	r.background(ctx, r.services.Pipeline.Run)
	groups := r.c.groups()
	for i, group := range groups {
		limit := r.c.cutoff
		if i+1 < len(groups) {
			limit = groups[i+1][0].at
		}
		if err := r.deliver(ctx, group[0].at); err != nil {
			return err
		}
		if err := r.receive(ctx, group, limit, i+1 == len(groups)); err != nil {
			return err
		}
	}
	if err := r.deliver(ctx, r.c.cutoff); err != nil {
		return err
	}
	return r.finished(ctx)
}

func (c *Case) groups() [][]message {
	var groups [][]message
	for _, m := range c.messages {
		last := len(groups) - 1
		if m.item == "" && last >= 0 && groups[last][0].item == "" &&
			groups[last][0].at.Truncate(time.Minute).Equal(m.at.Truncate(time.Minute)) {
			groups[last] = append(groups[last], m)
			continue
		}
		groups = append(groups, []message{m})
	}
	return groups
}

func (r *run) receive(ctx context.Context, group []message, limit time.Time, last bool) error {
	first, at := group[0], group[len(group)-1].at
	if r.world.Clock.Now().After(at) && slices.ContainsFunc(group, func(m message) bool { return m.kind == contracts.ConditionFired }) {
		return diverge(tooLate)
	}
	if err := r.loader.reach(ctx, at); err != nil {
		return err
	}
	if first.item == "" {
		if err := r.fire(ctx, group, at); err != nil {
			return err
		}
		return r.settle(ctx, limit, last)
	}
	if err := r.settle(ctx, limit, last); err != nil {
		return err
	}
	return r.routed(ctx, first)
}

func (r *run) settle(ctx context.Context, limit time.Time, last bool) error {
	r.services.Pipeline.Wake()
	r.services.Sessions.Wake()
	for {
		if err := r.abort.cause(); err != nil {
			return err
		}
		now := r.world.Clock.Now()
		state, _, err := store.One[progress](ctx, r.world.Store, progressSQL, pgx.NamedArgs{"now": now})
		switch {
		case err != nil:
			return err
		case state.Failed || state.Unrouted:
			return refuse(turnFailed)
		case state.Ended:
			return refuse(turnEnded)
		case state.Working || state.Due:
			if err := r.world.Clock.Sleep(ctx, pollEvery); err != nil {
				return err
			}
			continue
		}
		if state.NextItem == nil || state.NextItem.After(limit) || state.NextItem.Equal(limit) && !last {
			return nil
		}
		if err := r.loader.advance(ctx, *state.NextItem); err != nil {
			return err
		}
		r.services.Pipeline.Wake()
	}
}

func (r *run) routed(ctx context.Context, m message) error {
	id := r.c.itemID(m.item)
	item, err := newsdb.Get(ctx, r.world.Store, id)
	if err != nil {
		return err
	}
	if item == nil || item.Body == nil {
		return refuse(noItem)
	}
	delivered, err := r.inputs(ctx, 0)
	if err != nil {
		return err
	}
	var kinds []string
	for _, in := range delivered {
		if key := contracts.KeyItem(id, 0); in.DedupKey == key || strings.HasPrefix(in.DedupKey, key+":") {
			kinds = append(kinds, in.Kind)
		}
	}
	if len(kinds) == 0 {
		return diverge("%s", notDelivered+string(item.Status))
	}
	expected := r.expected(m)
	if len(kinds) < len(expected) || kinds[len(expected)-1] != string(m.kind) {
		return diverge("Fresh routing delivered the item as %s instead of %s", kinds[min(len(kinds), len(expected))-1], m.kind)
	}
	return nil
}

func (r *run) expected(m message) []message {
	var before []message
	for _, other := range r.c.messages {
		if other.item == m.item && !other.at.After(m.at) {
			before = append(before, other)
		}
	}
	return before
}

func (r *run) inputs(ctx context.Context, after int64) ([]inputRow, error) {
	return store.Collect[inputRow](ctx, r.world.Store, inputsSQL, pgx.NamedArgs{"after": after})
}

func (r *run) fire(ctx context.Context, group []message, at time.Time) error {
	before, _, err := store.One[int64](ctx, r.world.Store, lastInputSQL, nil)
	if err != nil {
		return err
	}
	if err := r.services.Timer.Tick(ctx, at); err != nil {
		return err
	}
	produced, err := r.inputs(ctx, before)
	if err != nil {
		return err
	}
	wanted, got := make([]string, len(group)), make([]string, len(produced))
	for i, m := range group {
		wanted[i] = string(m.kind)
	}
	for i, in := range produced {
		got[i] = in.Kind
		if !strings.HasPrefix(in.DedupKey, keyPrefix(contracts.InputKind(in.Kind))) {
			return diverge(notFired)
		}
	}
	slices.Sort(wanted)
	slices.Sort(got)
	if !slices.Equal(wanted, got) {
		return diverge(notFired)
	}
	return nil
}

func keyPrefix(kind contracts.InputKind) string {
	if kind == contracts.CallExpired {
		return contracts.KeyCallExpired("")
	}
	return contracts.KeyWatch("")
}

func (r *run) finished(ctx context.Context) error {
	var left []string
	for _, m := range r.c.messages {
		if m.item == "" {
			continue
		}
		id := r.c.itemID(m.item)
		item, err := newsdb.Get(ctx, r.world.Store, id)
		if err != nil {
			return err
		}
		if item == nil || item.Status != rows.ItemDone {
			left = append(left, id)
		}
	}
	if len(left) == 0 {
		return nil
	}
	slices.Sort(left)
	return refuse("%s", notFinished+strings.Join(slices.Compact(left), ", "))
}

func (r *run) turns(ctx context.Context) (int, error) {
	count, _, err := store.One[int64](ctx, r.world.Store, turnsSQL, nil)
	return int(count), err
}
