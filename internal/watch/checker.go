package watch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

const (
	StepName = "EVAL_CONDITIONS"

	batchBudget     = 15 * time.Second
	conditionBudget = 8 * time.Second
	keepUnusedReads = 600 * time.Second
	checkTimeout    = 50 * time.Second
	readsAtOnce     = 4
	unfinishedReads = 2 * readsAtOnce

	messagePriority = 1
)

type Deps struct {
	Store    *store.Store
	Truth    contracts.Truth
	Sessions contracts.Sessions
	Clock    clock.Clock
	Log      *slog.Logger
}

type Checker struct {
	store         *store.Store
	sessions      contracts.Sessions
	clock         clock.Clock
	log           *slog.Logger
	reads         *marketReads
	batch, single time.Duration
	settling      time.Duration
	atOnce        int
	attempted     map[string]time.Time
}

func New(d Deps) (*Checker, error) {
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	log := d.Log.With(redact.LoggerKey, "tank.watch")
	return &Checker{
		store: d.Store, sessions: d.Sessions, clock: d.Clock, log: log, batch: batchBudget, single: conditionBudget,
		settling:  SettleBudget,
		atOnce:    readsAtOnce,
		attempted: map[string]time.Time{},
		reads: &marketReads{
			truth: d.Truth, clock: d.Clock, log: log, keep: keepUnusedReads, most: unfinishedReads,
			started: map[readKey]*marketRead{}, cancels: map[*marketRead]context.CancelFunc{},
			ended: make(chan struct{}, 1),
		},
	}, nil
}

func (c *Checker) Step() workloop.Step {
	return workloop.Step{Name: StepName, Every: time.Minute, Timeout: checkTimeout, Run: c.Check}
}

func (c *Checker) Close() { c.reads.close() }

type armed struct {
	watch rows.Watch
	expr  condexpr.Expr
	err   error
}

type batch struct {
	needed map[pair][]condexpr.Requirement
	begun  map[truthKey]begunRead
	truths map[truthKey]answer
	events map[string]loaded
	missed truthKey

	now, ends time.Duration
}

type begunRead struct {
	*marketRead
	until time.Duration
	late  bool
}

type truthKey struct {
	pair
	at    int64
	exact bool
}

type answer struct {
	reading
	err error
}

type loaded struct {
	eventsdb.Snapshot
	err error
}

func (c *Checker) Check(ctx context.Context, now time.Time) error {
	cutoff := timeprec.MinuteFloor(now)
	watches, err := eventsdb.LiveWatches(ctx, c.store, rows.WatchMetric)
	if err != nil {
		return err
	}
	c.reads.sweep()
	conditions := c.order(watches)
	b := batch{needed: needs(conditions), begun: map[truthKey]begunRead{}, truths: map[truthKey]answer{}, events: map[string]loaded{}}
	b.ends = c.clock.Mono() + c.batch
	rest, postponed, unread := conditions, 0, 0
	overdue := map[truthKey][]armed{}
	var failures []error
	for len(rest) > 0 {
		b.now = max(b.now, c.clock.Mono())
		if b.now <= b.ends {
			c.startReads(ctx, &b, rest, cutoff)
		}
		next, until := c.choose(&b, rest, cutoff)
		if next < 0 {
			if b.now > b.ends {
				postponed = len(rest)
				break
			}
			if err := c.waitForAny(ctx, &b, rest, cutoff); err != nil {
				return errors.Join(append(failures, err)...)
			}
			continue
		}
		condition := rest[next]
		rest = slices.Delete(rest, next, next+1)
		err := fault.Guard(func() error { return c.check(ctx, &b, condition, cutoff, until) })
		if ctx.Err() != nil {
			return errors.Join(append(failures, ctx.Err())...)
		}
		for key, waiting := range overdue {
			if b.has(key) {
				rest = append(rest, waiting...)
				delete(overdue, key)
			}
		}
		if errors.Is(err, errNoFreeRead) {
			unread++
			continue
		}
		c.attempted[condition.watch.WatchID] = cutoff
		if errors.Is(err, errStillReading) {
			overdue[b.missed] = append(overdue[b.missed], condition)
			c.log.Warn("EVAL_CONDITIONS: market read for " + condition.watch.WatchID + " still running after " +
				seconds(c.single) + "s; it continues in the background and serves the next minute")
			continue
		}
		if err != nil {
			c.log.Warn("EVAL_CONDITIONS: a condition failed", "watch_id", condition.watch.WatchID,
				"error", fault.KindOf(err), "site", fault.Site(err))
			failures = append(failures, err)
		}
	}
	if unread > 0 {
		c.log.Warn("EVAL_CONDITIONS: " + count(c.reads.most) + " market reads were already running; " +
			count(unread) + " conditions wait for the next minute")
	}
	if postponed > 0 {
		c.log.Warn("EVAL_CONDITIONS budget of " + seconds(c.batch) + "s reached; " +
			count(postponed) + " of " + count(len(conditions)) + " conditions continue next minute")
	}
	return errors.Join(failures...)
}

func (c *Checker) choose(b *batch, rest []armed, cutoff time.Time) (next int, until time.Duration) {
	late := -1
	for i, a := range rest {
		key, reads := a.newestRead(cutoff)
		if !reads || b.has(key) {
			return i, min(b.ends, b.now+c.single)
		}
		begun, known := b.begun[key]
		switch {
		case !known:
		case begun.finished():
			return i, min(b.ends, b.now+c.single)
		case late < 0 && b.now >= begun.until:
			late = i
		}
	}
	if late >= 0 {
		key, _ := rest[late].newestRead(cutoff)
		b.begun[key] = begunRead{marketRead: b.begun[key].marketRead, until: b.now + c.single, late: true}
	}
	return late, 0
}

func (c *Checker) waitForAny(ctx context.Context, b *batch, rest []armed, cutoff time.Time) error {
	until := b.ends
	var running []*marketRead
	for _, a := range rest {
		key, _ := a.newestRead(cutoff)
		begun, known := b.begun[key]
		if !known {
			continue
		}
		if begun.finished() {
			return nil
		}
		running = append(running, begun.marketRead)
		if begun.until > b.now {
			until = min(until, begun.until)
		}
	}
	if len(running) == 0 {
		running = c.reads.unfinished()
	}
	if len(running) == 0 {
		return ctx.Err()
	}
	finished, err := c.reads.any(ctx, running, until-b.now)
	if err == nil && !finished {
		b.now = max(b.now, until+1)
	}
	return err
}

func (b *batch) has(key truthKey) bool {
	_, known := b.truths[key]
	return known
}

func (a armed) newestRead(cutoff time.Time) (key truthKey, reads bool) {
	if a.err != nil || a.expr.Milestone() || a.expr.Timed || !a.watch.ExpiresAt.After(cutoff) {
		return truthKey{}, false
	}
	asked := condition{expr: a.expr, created: a.watch.CreatedAt}
	at, exact, _, err := asked.newest(cutoff)
	return truthKey{pair: pairOf(a.watch), at: at.UnixMicro(), exact: exact}, err == nil && asked.reads(at)
}

func (c *Checker) startReads(ctx context.Context, b *batch, next []armed, cutoff time.Time) {
	running := map[*marketRead]bool{}
	for _, a := range next {
		if len(running) >= c.atOnce || c.clock.Mono() > b.ends {
			return
		}
		key, reads := a.newestRead(cutoff)
		if !reads || b.has(key) {
			continue
		}
		if begun, found := c.begin(ctx, b, key); found && !begun.finished() && !begun.late {
			running[begun.marketRead] = true
		}
	}
}

func (c *Checker) order(watches []rows.Watch) []armed {
	conditions := make([]armed, len(watches))
	attempted := make(map[string]time.Time, len(watches))
	for i, watch := range watches {
		expr, err := condexpr.Parse(watch.Expr)
		conditions[i] = armed{watch: watch, expr: expr, err: err}
		if at, known := c.attempted[watch.WatchID]; known {
			attempted[watch.WatchID] = at
		}
	}
	c.attempted = attempted
	slices.SortFunc(conditions, func(a, b armed) int {
		return cmp.Or(
			first(len(a.expr.Requirements()) == 0, len(b.expr.Requirements()) == 0),
			attempted[a.watch.WatchID].Compare(attempted[b.watch.WatchID]),
			first(invalidates(a.watch), invalidates(b.watch)),
			cmp.Compare(a.watch.WatchID, b.watch.WatchID),
		)
	})
	return conditions
}

func first(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

func invalidates(w rows.Watch) bool { return w.Role != nil && *w.Role == "INVALIDATION" }

func needs(conditions []armed) map[pair][]condexpr.Requirement {
	needed := map[pair][]condexpr.Requirement{}
	for _, condition := range conditions {
		p := pairOf(condition.watch)
		needed[p] = append(needed[p], condition.expr.Requirements()...)
	}
	for p, all := range needed {
		slices.SortFunc(all, func(a, b condexpr.Requirement) int {
			return cmp.Or(cmp.Compare(a.Metric, b.Metric), cmp.Compare(a.Window, b.Window))
		})
		needed[p] = slices.Compact(all)
	}
	return needed
}

func pairOf(w rows.Watch) pair {
	p := pair{eventID: w.EventID}
	if w.TokenID != nil {
		p.tokenID = *w.TokenID
	}
	return p
}

func (c *Checker) check(ctx context.Context, b *batch, a armed, cutoff time.Time, until time.Duration) error {
	if !a.watch.ExpiresAt.After(cutoff) {
		return c.expire(ctx, a.watch, cutoff)
	}
	if a.err != nil {
		return a.err
	}
	if a.expr.Milestone() || a.expr.Timed {
		return nil
	}
	p := pairOf(a.watch)
	event := record.Record{}
	if slices.ContainsFunc(a.expr.All, condexpr.Leaf.ReadsEvent) {
		snapshot, err := c.snapshot(ctx, b, p.eventID)
		if err != nil {
			return err
		}
		event["event_state"] = snapshot.Event.Stage
		event["contradiction_fatal"] = eventdom.Fatal(snapshot, p.tokenID)
	}
	asked := condition{expr: a.expr, created: a.watch.CreatedAt, needsClear: a.watch.NeedsClear, event: event}
	var taken []*marketRead
	result, err := asked.evaluate(ctx, cutoff, func(ctx context.Context, at time.Time, exact bool) (reading, error) {
		found, err := c.read(ctx, b, p, at, exact, until)
		if err == nil && exact {
			taken = append(taken, b.begun[truthKey{pair: p, at: at.UnixMicro(), exact: exact}].marketRead)
		}
		return found, err
	})
	if errors.Is(err, errStillReading) || errors.Is(err, errNoFreeRead) {
		c.reads.keepForNextMinute(taken)
	}
	switch {
	case err != nil:
		return err
	case result.cleared:
		return c.clear(ctx, a.watch)
	case result.fired:
		return c.fire(ctx, a.watch, cutoff, result.counters)
	}
	return nil
}

func (c *Checker) begin(ctx context.Context, b *batch, key truthKey) (begunRead, bool) {
	read, known := b.begun[key]
	if !known {
		read.until = max(b.now, c.clock.Mono()) + c.single
		read.marketRead = c.reads.find(ctx, key.pair, b.needed[key.pair], time.UnixMicro(key.at).UTC(), key.exact)
		if read.marketRead == nil {
			return read, false
		}
		b.begun[key] = read
	}
	return read, true
}

func (c *Checker) snapshot(ctx context.Context, b *batch, eventID string) (eventsdb.Snapshot, error) {
	found, known := b.events[eventID]
	if !known {
		found.Snapshot, found.err = eventsdb.Load(ctx, c.store, eventID)
		b.events[eventID] = found
	}
	return found.Snapshot, found.err
}

func (c *Checker) read(ctx context.Context, b *batch, p pair, at time.Time, exact bool, until time.Duration) (reading, error) {
	key := truthKey{pair: p, at: at.UnixMicro(), exact: exact}
	found, known := b.truths[key]
	if !known {
		begun, started := c.begin(ctx, b, key)
		if !started {
			return reading{}, errNoFreeRead
		}
		found.reading, found.err = c.reads.wait(ctx, begun.marketRead, until-c.clock.Mono())
		if errors.Is(found.err, errStillReading) {
			b.missed = key
			return found.reading, found.err
		}
		b.truths[key] = found
	}
	return found.reading, found.err
}

func (c *Checker) expire(ctx context.Context, w rows.Watch, cutoff time.Time) error {
	return Settle(ctx, c.store, c.settling, func(ctx context.Context, tx store.Tx) error {
		if _, err := eventsdb.Lock(ctx, tx, w.EventID); err != nil {
			return err
		}
		_, err := eventsdb.SetWatch(ctx, tx, w.WatchID, []rows.WatchStatus{rows.WatchArmed}, rows.WatchExpired, cutoff)
		return err
	})
}

func (c *Checker) clear(ctx context.Context, w rows.Watch) error {
	return Settle(ctx, c.store, c.settling, func(ctx context.Context, tx store.Tx) error {
		if _, err := eventsdb.Lock(ctx, tx, w.EventID); err != nil {
			return err
		}
		_, err := eventsdb.ClearWatch(ctx, tx, w.WatchID)
		return err
	})
}

func (c *Checker) fire(ctx context.Context, w rows.Watch, cutoff time.Time, counters record.Record) error {
	return Settle(ctx, c.store, c.settling, func(ctx context.Context, tx store.Tx) error {
		if _, err := eventsdb.Lock(ctx, tx, w.EventID); err != nil {
			return err
		}
		fired, found, err := Current(ctx, tx, w.WatchID)
		if err != nil || !found || fired.Status != rows.WatchArmed || fired.NeedsClear || !fired.ExpiresAt.After(cutoff) {
			return err
		}
		fired.Status, fired.FiredAt = rows.WatchFired, &cutoff
		view := eventdom.WatchView(fired)
		view["counters"], view["last_evaluated_at"] = counters, timeprec.ISO(cutoff)
		if err := Post(ctx, tx, c.sessions, contracts.ConditionFired, fired.EventID, contracts.KeyWatch(fired.WatchID),
			record.Record{"watch_id": fired.WatchID, "token_id": optional(fired.TokenID), "condition": view}); err != nil {
			return err
		}
		changed, err := eventsdb.Fire(ctx, tx, w.WatchID, cutoff)
		return Changed(changed != nil, err)
	})
}

func Post(ctx context.Context, tx store.Tx, sessions contracts.Sessions, kind contracts.InputKind, eventID, key string, payload record.Record) error {
	payload["kind"], payload["event_id"] = string(kind), eventID
	encoded, err := record.Dumps(payload, record.FingerprintStyle)
	if err != nil {
		return err
	}
	_, err = sessions.Post(ctx, tx, contracts.Input{
		To: contracts.Address{EventID: eventID}, Kind: kind, Key: key, Priority: messagePriority,
		Payload: json.RawMessage(encoded),
	})
	return err
}

func optional(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func seconds(d time.Duration) string { return strconv.FormatFloat(d.Seconds(), 'f', -1, 64) }

func count(n int) string { return strconv.Itoa(n) }
