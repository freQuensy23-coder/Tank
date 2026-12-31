package timer

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	defaultCloseDays = 7

	settleTimeout    = 8 * time.Second
	stepTimeout      = 50 * time.Second
	retentionTimeout = 30 * time.Minute

	quietEvents = `SELECT e.event_id FROM tank.events e
WHERE e.lifecycle = 'OPEN' AND (@id::text IS NULL OR e.event_id = @id)
	AND e.last_news_at <= @before::timestamptz
	AND NOT EXISTS (SELECT 1 FROM tank.milestones m WHERE m.event_id = e.event_id AND m.status = 'ARMED')
ORDER BY e.event_id COLLATE "C"`

	closeEvent = `UPDATE tank.events SET lifecycle = 'CLOSED' WHERE event_id = @id AND lifecycle = 'OPEN'`
)

type PriceMoves interface {
	Since(ctx context.Context, token string, since, now time.Time) (percent float64, known bool, err error)
}

type upkeep struct {
	store         *store.Store
	moves         PriceMoves
	sessions      contracts.Sessions
	log           *slog.Logger
	closeDays     float64
	settling      time.Duration
	retentionHour int
	retained      time.Time
}

func each[T any](
	ctx context.Context, u *upkeep, what string, all []T, id func(T) string,
	settle func(ctx context.Context, tx store.Tx, one T) error,
) error {
	var failures []error
	for _, one := range all {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failures, err)...)
		}
		if err := fault.Guard(func() error {
			limited, cancel := context.WithTimeout(ctx, u.settling)
			defer cancel()
			return u.store.InTx(limited, func(ctx context.Context, tx store.Tx) error { return settle(ctx, tx, one) })
		}); err != nil {
			u.log.Warn("The timer could not settle one row", "step", what, "id", id(one),
				"error", fault.KindOf(err), "site", fault.Site(err))
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (u *upkeep) milestones(ctx context.Context, now time.Time) error {
	due, err := eventsdb.DueMilestones(ctx, u.store, now)
	if err != nil {
		return err
	}
	return each(ctx, u, "milestones", due, func(m rows.Milestone) string { return m.MilestoneID },
		func(ctx context.Context, tx store.Tx, m rows.Milestone) error { return u.fire(ctx, tx, m, nil, now) })
}

func (u *upkeep) prices(ctx context.Context, now time.Time) error {
	waiting, err := eventsdb.PricedMilestones(ctx, u.store, now)
	if err != nil {
		return err
	}
	var failures []error
	for _, m := range waiting {
		percent, known, err := u.moves.Since(ctx, *m.TokenID, m.CreatedAt, now)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		moved := math.Round(percent*10) / 10
		if !known || *m.MovePercent < 0 && moved > *m.MovePercent || *m.MovePercent > 0 && moved < *m.MovePercent {
			continue
		}
		failures = append(failures, each(ctx, u, "prices", []rows.Milestone{m},
			func(m rows.Milestone) string { return m.MilestoneID },
			func(ctx context.Context, tx store.Tx, m rows.Milestone) error { return u.fire(ctx, tx, m, &moved, now) }))
	}
	return errors.Join(failures...)
}

func (u *upkeep) fire(ctx context.Context, tx store.Tx, m rows.Milestone, moved *float64, now time.Time) error {
	event, err := eventsdb.LockSurvivor(ctx, tx, m.EventID)
	if err != nil {
		return err
	}
	fired, err := eventsdb.SetMilestone(ctx, tx, m.MilestoneID, rows.MilestoneFired, now)
	if err != nil || !fired {
		return err
	}
	if err := eventsdb.FreshNews(ctx, tx, event.EventID, now); err != nil {
		return err
	}
	message := rows.MilestonePayload{
		Kind: string(contracts.Milestone), EventID: event.EventID, MilestoneID: m.MilestoneID, Text: m.Text,
		DueAt: timeprec.ISO(m.DueAt), Moved: moved,
	}
	if m.TokenID != nil {
		message.TokenID = *m.TokenID
	}
	if m.SourceID != nil {
		message.SourceID = *m.SourceID
	}
	payload, err := json.Marshal(message)
	if err != nil {
		return err
	}
	_, err = u.sessions.Post(ctx, tx, contracts.Input{
		To: contracts.Address{EventID: event.EventID}, Kind: contracts.Milestone,
		Key: contracts.KeyMilestone(m.MilestoneID), Priority: rows.NewsPriority, Payload: payload,
	})
	return err
}

func (u *upkeep) closeEvents(ctx context.Context, now time.Time) error {
	before := now.Add(-days(u.closeDays))
	quiet, err := store.Collect[string](ctx, u.store, quietEvents, pgx.NamedArgs{"id": nil, "before": before})
	if err != nil {
		return err
	}
	return each(ctx, u, "lifecycle", quiet, func(id string) string { return id },
		func(ctx context.Context, tx store.Tx, id string) error {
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
}

func days(n float64) time.Duration { return time.Duration(n * float64(24*time.Hour)) }
