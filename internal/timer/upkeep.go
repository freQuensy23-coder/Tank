package timer

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/watch"
)

const (
	defaultCallDays  = 7
	defaultCloseDays = 7

	stepTimeout      = 50 * time.Second
	refreshTimeout   = 25 * time.Minute
	retentionTimeout = 30 * time.Minute

	closedByExpiry = "EXPIRED"

	dueText    = "Verify outcome against the scheduled official source; retain a quote. Mark a missed window explicitly."
	missedText = "Milestone verification window elapsed without accepted resolution. Re-score; verify source outcome. " +
		"Timer expiry is not evidence that the source milestone failed."

	dueReviews = `SELECT w.watch_id, w.event_id FROM tank.watches w JOIN tank.events e USING (event_id)
WHERE w.status = 'ARMED' AND w.kind = 'REVIEW'
	AND (w.due_at <= @now::timestamptz OR w.expires_at <= @now::timestamptz OR e.lifecycle <> 'OPEN')
ORDER BY w.due_at, w.watch_id COLLATE "C"`

	dueSchedules = `SELECT w.watch_id, w.event_id FROM tank.watches w JOIN tank.events e USING (event_id)
WHERE w.status = 'ARMED' AND w.kind = 'SCHEDULE'
	AND (w.due_at <= @now::timestamptz OR w.expires_at <= @now::timestamptz OR e.lifecycle <> 'OPEN')
ORDER BY w.due_at, w.watch_id COLLATE "C"`

	dueMilestones = `SELECT watch_id, event_id FROM tank.watches
WHERE kind = 'MILESTONE' AND (status = 'ARMED' AND due_at <= @now::timestamptz
	OR status IN ('ARMED', 'FIRED') AND expires_at <= @now::timestamptz)
ORDER BY due_at, watch_id COLLATE "C"`

	quietEvents = `SELECT e.event_id FROM tank.events e
WHERE e.lifecycle = 'OPEN' AND (@id::text IS NULL OR e.event_id = @id)
	AND e.last_news_at <= @before::timestamptz
	AND NOT EXISTS (SELECT 1 FROM tank.calls c WHERE c.event_id = e.event_id
		AND (c.closed_at IS NULL OR c.closed_at > @before::timestamptz))
	AND NOT EXISTS (SELECT 1 FROM tank.watches w WHERE w.event_id = e.event_id
		AND (w.status = 'ARMED' OR w.status = 'FIRED' AND w.kind = 'MILESTONE' OR w.fired_at > @before::timestamptz))
	AND NOT EXISTS (SELECT 1 FROM tank.cards d WHERE d.event_id = e.event_id
		AND (d.created_at > @before::timestamptz OR EXISTS (SELECT 1 FROM tank.telegram_messages m
			WHERE m.dedup_key = 'card:' || d.event_id || ':' || d.version AND m.status = 'PENDING')))
ORDER BY e.event_id COLLATE "C"`

	closeEvent = `UPDATE tank.events SET lifecycle = 'CLOSED' WHERE event_id = @id AND lifecycle = 'OPEN'`
)

type upkeep struct {
	store               *store.Store
	clock               clock.Clock
	truth               contracts.Truth
	sessions            contracts.Sessions
	log                 *slog.Logger
	callDays, closeDays float64
	settling            time.Duration
	retentionHour       int
	refused             map[eventRefresh]bool
	retained            time.Time
}

type eventRefresh struct {
	eventID, tokenID string
	cutoff           int64
}

type watchRef struct{ WatchID, EventID string }

func each[T any](ctx context.Context, u *upkeep, what string, all []T, id func(T) string, do func(context.Context, T) error) error {
	var failures []error
	for _, one := range all {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failures, err)...)
		}
		if err := fault.Guard(func() error { return do(ctx, one) }); err != nil {
			u.log.Warn("The timer could not settle one row", "step", what, "id", id(one),
				"error", fault.KindOf(err), "site", fault.Site(err))
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (u *upkeep) eachWatch(ctx context.Context, what, sql string, now time.Time, settle func(ctx context.Context, tx store.Tx, event rows.Event, w rows.Watch) error) error {
	due, err := store.Collect[watchRef](ctx, u.store, sql, pgx.NamedArgs{"now": now})
	if err != nil {
		return err
	}
	return each(ctx, u, what, due, func(r watchRef) string { return r.WatchID }, func(ctx context.Context, r watchRef) error {
		return watch.Settle(ctx, u.store, u.settling, func(ctx context.Context, tx store.Tx) error {
			event, err := eventsdb.LockSurvivor(ctx, tx, r.EventID)
			if err != nil {
				return err
			}
			current, found, err := watch.Current(ctx, tx, r.WatchID)
			if err != nil || !found {
				return err
			}
			return settle(ctx, tx, event, current)
		})
	})
}

func (u *upkeep) reviews(ctx context.Context, now time.Time) error {
	minute := timeprec.MinuteFloor(now)
	return u.eachWatch(ctx, "reviews", dueReviews, minute, func(ctx context.Context, tx store.Tx, event rows.Event, w rows.Watch) error {
		armed := []rows.WatchStatus{rows.WatchArmed}
		switch {
		case w.Status != rows.WatchArmed:
			return nil
		case !w.ExpiresAt.After(minute):
			_, err := eventsdb.SetWatch(ctx, tx, w.WatchID, armed, rows.WatchExpired, minute)
			return err
		case event.Lifecycle != rows.LifecycleOpen:
			_, err := eventsdb.SetWatch(ctx, tx, w.WatchID, armed, rows.WatchCancelled, minute)
			return err
		case w.DueAt.After(minute):
			return nil
		}
		w.Status, w.FiredAt = rows.WatchFired, &minute
		view := eventdom.WatchView(w)
		view["last_evaluated_at"] = timeprec.ISO(minute)
		if err := watch.Post(ctx, tx, u.sessions, contracts.ConditionFired, w.EventID, contracts.KeyWatch(w.WatchID),
			record.Record{
				"watch_id": w.WatchID, "token_id": nil, "condition": view,
				"review_at": timeprec.ISO(*w.DueAt), "review_question": w.Text,
			}); err != nil {
			return err
		}
		fired, err := eventsdb.Fire(ctx, tx, w.WatchID, minute)
		return watch.Changed(fired != nil, err)
	})
}

func (u *upkeep) schedules(ctx context.Context, now time.Time) error {
	minute := timeprec.MinuteFloor(now)
	return u.eachWatch(ctx, "schedules", dueSchedules, minute, func(ctx context.Context, tx store.Tx, event rows.Event, w rows.Watch) error {
		if w.Status != rows.WatchArmed || w.Kind != rows.WatchSchedule {
			return nil
		}
		var ended rows.WatchStatus
		switch {
		case !w.ExpiresAt.After(minute):
			ended = rows.WatchExpired
		case event.Lifecycle != rows.LifecycleOpen || event.EventID != w.EventID:
			ended = rows.WatchCancelled
		case w.DueAt.After(minute):
			return nil
		}
		if ended != "" {
			if _, err := eventsdb.SetWatch(ctx, tx, w.WatchID, []rows.WatchStatus{rows.WatchArmed}, ended, minute); err != nil {
				return err
			}
			return agentdb.DropWaitingKeys(ctx, tx, contracts.KeyScheduleWakes(w.WatchID))
		}
		if err := eventsdb.NextTick(ctx, tx, w.WatchID, minute.Add(time.Duration(*w.EveryMin)*time.Minute)); err != nil {
			return err
		}
		payload, err := json.Marshal(rows.WakePayload{
			Kind: string(contracts.ScheduleWake), EventID: w.EventID, WatchID: w.WatchID, Question: w.Text,
			EveryMinutes: *w.EveryMin, TickAt: timeprec.ISO(minute), EndsAt: timeprec.ISO(w.ExpiresAt),
		})
		if err != nil {
			return err
		}
		_, err = u.sessions.Post(ctx, tx, contracts.Input{
			To: contracts.Address{EventID: w.EventID}, Kind: contracts.ScheduleWake,
			Key: contracts.KeyScheduleWake(w.WatchID, minute), Priority: contracts.WakePriority, IfIdle: true,
			Payload: payload,
		})
		return err
	})
}

func (u *upkeep) milestones(ctx context.Context, now time.Time) error {
	return u.eachWatch(ctx, "milestones", dueMilestones, now, func(ctx context.Context, tx store.Tx, _ rows.Event, w rows.Watch) error {
		from, to := []rows.WatchStatus{rows.WatchArmed}, rows.WatchFired
		message := record.Record{
			"watch_id": w.WatchID, "milestone": w.Text, "outcome": nil, "quotes": []any{},
			"evidence": []any{}, "verification_required": true, "instruction": dueText,
		}
		key, missed := contracts.KeyWatch(w.WatchID), !w.ExpiresAt.After(now)
		if missed {
			from, to = append(from, rows.WatchFired), rows.WatchExpired
			key, message["instruction"] = contracts.KeyWatchMissed(w.WatchID), missedText
			message["due_at"], message["source_id"] = timeprec.ISO(*w.DueAt), nil
			if w.SourceID != nil {
				message["source_id"] = *w.SourceID
			}
		}
		if !slices.Contains(from, w.Status) || !missed && w.DueAt.After(now) {
			return nil
		}
		if err := watch.Post(ctx, tx, u.sessions, contracts.Milestone, w.EventID, key, message); err != nil {
			return err
		}
		settled, err := eventsdb.SetWatch(ctx, tx, w.WatchID, from, to, now)
		return watch.Changed(settled != nil, err)
	})
}

func (u *upkeep) expireCalls(ctx context.Context, now time.Time) error {
	before := now.Add(-days(u.callDays))
	due, err := eventsdb.DueCalls(ctx, u.store, before)
	if err != nil {
		return err
	}
	return each(ctx, u, "calls", due, func(c rows.Call) string { return c.CallID }, func(ctx context.Context, c rows.Call) error {
		return watch.Settle(ctx, u.store, u.settling, func(ctx context.Context, tx store.Tx) error {
			if _, err := eventsdb.Lock(ctx, tx, c.EventID); err != nil {
				return err
			}
			open, err := eventsdb.OpenCalls(ctx, tx, c.EventID)
			if err != nil {
				return err
			}
			for _, call := range open {
				if call.CallID != c.CallID {
					continue
				}
				if err := watch.Post(ctx, tx, u.sessions, contracts.CallExpired, call.EventID,
					contracts.KeyCallExpired(call.CallID), record.Record{"call": callView(call)}); err != nil {
					return err
				}
				return watch.Changed(eventsdb.CloseCall(ctx, tx, call.EventID, call.TokenID, closedByExpiry, now))
			}
			return nil
		})
	})
}

func callView(c rows.Call) record.Record {
	view := record.Record{
		"call_id": c.CallID, "event_id": c.EventID, "token_id": c.TokenID, "status": "OPEN",
		"opened_by_version": int64(c.CardVersion), "opened_at": timeprec.ISO(c.OpenedAt),
		"entry_ref_price": nil, "invalidation_price": nil,
	}
	if c.EntryPrice != nil {
		view["entry_ref_price"] = *c.EntryPrice
	}
	if c.InvalidationPrice != nil {
		view["invalidation_price"] = *c.InvalidationPrice
	}
	return view
}

func (u *upkeep) refreshAnalyses(ctx context.Context, now time.Time) error {
	due, err := eventsdb.DueRefreshes(ctx, u.store, now)
	if err != nil {
		return err
	}
	refused := map[eventRefresh]bool{}
	for _, r := range due {
		if key := refreshKey(r); u.refused[key] {
			refused[key] = true
		}
	}
	u.refused = refused
	return each(ctx, u, "refreshes", due, func(r eventsdb.Refresh) string { return r.EventID + " " + r.TokenID }, u.refresh)
}

func (u *upkeep) refresh(ctx context.Context, r eventsdb.Refresh) error {
	if u.refused[refreshKey(r)] {
		return nil
	}
	due, err := eventsdb.DueRefreshes(ctx, u.store, u.clock.Now())
	if err != nil || !slices.ContainsFunc(due, func(d eventsdb.Refresh) bool { return refreshKey(d) == refreshKey(r) }) {
		return err
	}
	limited, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	err = fault.Guard(func() error { return u.truth.Refresh(limited, r.EventID, r.TokenID, r.Cutoff) })
	if err != nil && ctx.Err() == nil {
		u.refused[refreshKey(r)] = true
	}
	return err
}

func refreshKey(r eventsdb.Refresh) eventRefresh {
	return eventRefresh{eventID: r.EventID, tokenID: r.TokenID, cutoff: r.Cutoff.UnixMicro()}
}

func (u *upkeep) closeEvents(ctx context.Context, now time.Time) error {
	before := now.Add(-days(u.closeDays))
	quiet, err := store.Collect[string](ctx, u.store, quietEvents, pgx.NamedArgs{"id": nil, "before": before})
	if err != nil {
		return err
	}
	return each(ctx, u, "lifecycle", quiet, func(id string) string { return id }, func(ctx context.Context, id string) error {
		return watch.Settle(ctx, u.store, u.settling, func(ctx context.Context, tx store.Tx) error {
			if _, err := eventsdb.Lock(ctx, tx, id); err != nil {
				return err
			}
			_, still, err := store.One[string](ctx, tx, quietEvents, pgx.NamedArgs{"id": id, "before": before})
			if err != nil || !still {
				return err
			}
			_, err = store.Affected(ctx, tx, closeEvent, pgx.NamedArgs{"id": id})
			return err
		})
	})
}

func days(n float64) time.Duration { return time.Duration(n * float64(24*time.Hour)) }
