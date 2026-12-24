package timer

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/watch"
)

const (
	keepDays    = 90
	deleteBatch = 1000

	deleteAnalyses = `DELETE FROM tank.token_analyses WHERE analysis_id IN (
	SELECT a.analysis_id FROM tank.token_analyses a
	WHERE a.created_at < @before::timestamptz
		AND NOT EXISTS (SELECT 1 FROM tank.cards c, unnest(c.analysis_ids) AS named(id) WHERE named.id = a.analysis_id)
	LIMIT @n)`

	forgetErrors = `UPDATE tank.feeds f SET reported_errors = (
	SELECT coalesce(jsonb_object_agg(key, value), '{}') FROM jsonb_each(f.reported_errors)
	WHERE value #>> '{}' COLLATE "C" >= @before)
WHERE EXISTS (SELECT 1 FROM jsonb_each(f.reported_errors) WHERE value #>> '{}' COLLATE "C" < @before)`
)

func (u *upkeep) deleteOld(ctx context.Context, now time.Time) error {
	now = now.UTC()
	day := now.Truncate(24 * time.Hour)
	if now.Hour() < u.retentionHour || !day.After(u.retained) {
		return nil
	}
	before := now.AddDate(0, 0, -keepDays)
	var failures []error
	for _, rule := range []struct {
		name string
		run  func(ctx context.Context) error
	}{
		{"agent_messages", func(ctx context.Context) error {
			return inBatches(ctx, func(ctx context.Context) (int64, error) {
				return agentdb.DeleteOld(ctx, u.store, before, deleteBatch)
			})
		}},
		{"token_analyses", func(ctx context.Context) error {
			return inBatches(ctx, func(ctx context.Context) (int64, error) {
				return store.Affected(ctx, u.store, deleteAnalyses, pgx.NamedArgs{"before": before, "n": deleteBatch})
			})
		}},
		{"supply_obs", func(ctx context.Context) error {
			_, err := capturedb.DeleteSupply(ctx, u.store, now)
			return err
		}},
		{"capture_targets", func(ctx context.Context) error {
			_, err := capturedb.DeleteTargets(ctx, u.store, before)
			return err
		}},
		{"feeds", func(ctx context.Context) error {
			_, err := store.Affected(ctx, u.store, forgetErrors, pgx.NamedArgs{"before": before.Format(time.DateOnly)})
			return err
		}},
	} {
		if err := watch.Guard(func() error { return rule.run(ctx) }); err != nil {
			u.log.Warn("Old rows were not deleted", "table", rule.name, "error", fault.KindOf(err), "site", watch.Site(err))
			failures = append(failures, err)
		}
	}
	if len(failures) == 0 {
		u.retained = day
	}
	return errors.Join(failures...)
}

func inBatches(ctx context.Context, remove func(ctx context.Context) (int64, error)) error {
	for {
		removed, err := remove(ctx)
		if err != nil || removed < deleteBatch {
			return err
		}
	}
}
