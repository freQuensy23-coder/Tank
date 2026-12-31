package eventsdb

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	milestoneColumns = `milestone_id, event_id, text, source_id, token_id, move_percent, due_at, status, fired_at, created_at`

	milestonesOfEvent = `SELECT ` + milestoneColumns + ` FROM tank.milestones WHERE event_id = @event
ORDER BY due_at, milestone_id COLLATE "C"`

	armedMilestones = `SELECT ` + milestoneColumns + ` FROM tank.milestones WHERE event_id = @event AND status = 'ARMED'
ORDER BY created_at DESC, milestone_id COLLATE "C" DESC`

	insertMilestone = `INSERT INTO tank.milestones (` + milestoneColumns + `)
VALUES (@id, @event, @text, @source, @token, @move, @due_at::timestamptz, @status, @fired_at::timestamptz, @created_at::timestamptz)`

	setMilestone = `UPDATE tank.milestones SET status = @to, fired_at = CASE WHEN @to = 'FIRED' THEN @now::timestamptz END
WHERE milestone_id = @id AND status = 'ARMED'`

	cancelMilestones = `UPDATE tank.milestones SET status = 'CANCELLED' WHERE milestone_id = ANY(@ids::text[])`

	dueMilestones = `SELECT ` + milestoneColumns + ` FROM tank.milestones WHERE status = 'ARMED' AND due_at <= @now::timestamptz
ORDER BY due_at, milestone_id COLLATE "C"`

	pricedMilestones = `SELECT ` + milestoneColumns + ` FROM tank.milestones
WHERE status = 'ARMED' AND move_percent IS NOT NULL AND due_at > @now::timestamptz
ORDER BY due_at, milestone_id COLLATE "C"`

	fastSources = `SELECT source_id FROM tank.milestones
WHERE status <> 'CANCELLED' AND source_id IS NOT NULL AND due_at <= @now::timestamptz + interval '5 minutes'
	AND due_at > @now::timestamptz - interval '2 hours'
GROUP BY source_id ORDER BY source_id COLLATE "C"`
)

func AddMilestone(ctx context.Context, tx store.Tx, m rows.Milestone) error {
	armed, err := store.Collect[rows.Milestone](ctx, tx, armedMilestones, pgx.NamedArgs{"event": m.EventID})
	if err != nil {
		return err
	}
	replaced := []string{}
	for _, known := range armed {
		if milestoneName(known.Text) != milestoneName(m.Text) {
			continue
		}
		if known.DueAt.Equal(m.DueAt) && same(known.TokenID, m.TokenID) && same(known.MovePercent, m.MovePercent) {
			return nil
		}
		replaced = append(replaced, known.MilestoneID)
	}
	if _, err := store.Affected(ctx, tx, cancelMilestones, pgx.NamedArgs{"ids": replaced}); err != nil {
		return err
	}
	_, err = store.Affected(ctx, tx, insertMilestone, cleaned(pgx.NamedArgs{
		"id": m.MilestoneID, "event": m.EventID, "text": m.Text, "source": m.SourceID, "token": m.TokenID,
		"move": m.MovePercent, "due_at": m.DueAt,
		"status": string(m.Status), "fired_at": m.FiredAt, "created_at": m.CreatedAt,
	}))
	return err
}

func same[T comparable](a, b *T) bool { return a == b || a != nil && b != nil && *a == *b }

func milestoneName(text string) string {
	return pytext.CaseFold(pytext.CollapseSpace(store.CleanText(text)))
}

func SetMilestone(ctx context.Context, tx store.Tx, id string, to rows.MilestoneStatus, now time.Time) (bool, error) {
	if to == rows.MilestoneArmed {
		return false, fault.Value("An armed date cannot become %s", to)
	}
	changed, err := store.Affected(ctx, tx, setMilestone, pgx.NamedArgs{"id": id, "to": string(to), "now": now})
	return changed == 1, err
}

func DueMilestones(ctx context.Context, q store.Querier, now time.Time) ([]rows.Milestone, error) {
	return store.Collect[rows.Milestone](ctx, q, dueMilestones, pgx.NamedArgs{"now": now})
}

func PricedMilestones(ctx context.Context, q store.Querier, now time.Time) ([]rows.Milestone, error) {
	return store.Collect[rows.Milestone](ctx, q, pricedMilestones, pgx.NamedArgs{"now": now})
}

func FastSources(ctx context.Context, q store.Querier, now time.Time) ([]string, error) {
	return store.Collect[string](ctx, q, fastSources, pgx.NamedArgs{"now": now})
}
