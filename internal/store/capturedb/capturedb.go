package capturedb

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const hotSet = "market-hot-set"

type TargetKey struct {
	EventID, TokenID string
	Anchor           time.Time
}

func LockHotSet(ctx context.Context, tx store.Tx) error {
	return store.AdvisoryLock(ctx, tx, hotSet)
}

func SaveTarget(ctx context.Context, tx store.Tx, t rows.Target, now time.Time) error {
	_, err := tx.Exec(ctx, `INSERT INTO tank.capture_targets AS t (event_id, token_id, priority, active_from, expires_at, anchor, backfill_status)
VALUES (@event, @token, @priority, @now::timestamptz, @expires::timestamptz, @anchor::timestamptz, 'PENDING')
ON CONFLICT (event_id, token_id) DO UPDATE SET
  priority = EXCLUDED.priority,
  expires_at = EXCLUDED.expires_at,
  anchor = EXCLUDED.anchor,
  active_from = CASE WHEN t.expires_at <= @now::timestamptz THEN EXCLUDED.active_from ELSE t.active_from END,
  backfill_status = CASE WHEN t.anchor <> EXCLUDED.anchor OR t.backfill_status = 'FAILED' THEN 'PENDING' ELSE t.backfill_status END,
  backfill_reason = CASE WHEN t.anchor <> EXCLUDED.anchor OR t.backfill_status = 'FAILED' THEN NULL ELSE t.backfill_reason END,
  backfill_finished_at = CASE WHEN t.anchor <> EXCLUDED.anchor OR t.backfill_status = 'FAILED' THEN NULL ELSE t.backfill_finished_at END`,
		pgx.NamedArgs{"event": t.EventID, "token": t.TokenID, "priority": t.Priority, "now": now, "expires": t.ExpiresAt, "anchor": t.Anchor})
	return err
}

func ApplyCap(ctx context.Context, tx store.Tx, most int, now time.Time) (dropped []string, err error) {
	dropped, err = store.Collect[string](ctx, tx, `UPDATE tank.capture_targets t SET expires_at = @now::timestamptz
FROM (
  SELECT token_id, row_number() OVER (ORDER BY top DESC, max(anchor) FILTER (WHERE priority = top) DESC, token_id) AS place
  FROM (
    SELECT token_id, priority, anchor, max(priority) OVER (PARTITION BY token_id) AS top
    FROM tank.capture_targets WHERE expires_at IS NULL OR expires_at > @now::timestamptz
  ) a
  GROUP BY token_id, top
) r
WHERE t.token_id = r.token_id AND r.place > @most::bigint AND (t.expires_at IS NULL OR t.expires_at > @now::timestamptz)
RETURNING t.token_id`, pgx.NamedArgs{"now": now, "most": most})
	slices.Sort(dropped)
	return slices.Compact(dropped), err
}

func Active(ctx context.Context, q store.Querier, now time.Time) ([]rows.Target, error) {
	return store.Collect[rows.Target](ctx, q, `SELECT * FROM tank.capture_targets
WHERE expires_at IS NULL OR expires_at > @now::timestamptz
ORDER BY priority DESC, anchor DESC, token_id, event_id`, pgx.NamedArgs{"now": now})
}

func Target(ctx context.Context, q store.Querier, eventID, tokenID string) (*rows.Target, error) {
	target, found, err := store.One[rows.Target](ctx, q, `SELECT * FROM tank.capture_targets WHERE event_id = @event AND token_id = @token`,
		pgx.NamedArgs{"event": eventID, "token": tokenID})
	if err != nil || !found {
		return nil, err
	}
	return &target, nil
}

func RefreshExpiry(ctx context.Context, tx store.Tx, now time.Time) (changed int64, err error) {
	return tx.Exec(ctx, `UPDATE tank.capture_targets t SET expires_at = n.expires_at
FROM (
  SELECT o.event_id, o.token_id,
    CASE WHEN EXISTS (SELECT 1 FROM tank.calls c WHERE c.event_id = o.event_id AND c.token_id = o.token_id AND c.closed_at IS NULL)
      OR EXISTS (SELECT 1 FROM tank.watches w WHERE w.event_id = o.event_id AND w.token_id = o.token_id AND w.status = 'ARMED' AND w.expires_at > @now::timestamptz)
    THEN NULL
    ELSE greatest(@now::timestamptz, coalesce(CASE WHEN e.stage_verified THEN e.event_time END, e.public_at, e.known_at) + interval '72 hours')
    END AS expires_at
  FROM tank.capture_targets o JOIN tank.events e USING (event_id)
  WHERE o.expires_at IS NULL OR o.expires_at > @now::timestamptz
) n
WHERE t.event_id = n.event_id AND t.token_id = n.token_id AND t.expires_at IS DISTINCT FROM n.expires_at
  AND (t.expires_at IS NULL OR t.expires_at > @now::timestamptz)`, pgx.NamedArgs{"now": now})
}

func AskAgain(ctx context.Context, tx store.Tx, eventID, tokenID string) (changed bool, err error) {
	return one(tx.Exec(ctx, `UPDATE tank.capture_targets
SET anchor = anchor, backfill_status = 'PENDING', backfill_reason = NULL, backfill_finished_at = NULL
WHERE event_id = @event AND token_id = @token AND backfill_status = 'FAILED'`, pgx.NamedArgs{"event": eventID, "token": tokenID}))
}

func DeleteTargets(ctx context.Context, q store.Querier, expiredBefore time.Time) (int64, error) {
	return q.Exec(ctx, `DELETE FROM tank.capture_targets WHERE expires_at < @before::timestamptz`, pgx.NamedArgs{"before": expiredBefore})
}

func DueBackfills(ctx context.Context, q store.Querier, now time.Time) ([]rows.Target, error) {
	return store.Collect[rows.Target](ctx, q, `SELECT * FROM tank.capture_targets
WHERE backfill_status IN ('PENDING', 'RUNNING')
ORDER BY (expires_at IS NULL OR expires_at > @now::timestamptz) DESC, priority DESC, anchor DESC, token_id, event_id`, pgx.NamedArgs{"now": now})
}

func ClaimBackfill(ctx context.Context, q store.Querier, k TargetKey) (claimed bool, err error) {
	return one(q.Exec(ctx, `UPDATE tank.capture_targets SET backfill_status = 'RUNNING'
WHERE event_id = @event AND token_id = @token AND anchor = @anchor::timestamptz AND backfill_status IN ('PENDING', 'RUNNING')`, k.args()))
}

func FinishBackfill(ctx context.Context, q store.Querier, k TargetKey, status rows.BackfillStatus, reason string) (recorded bool, err error) {
	args := k.args()
	args["status"], args["reason"] = string(status), store.CleanText(reason)
	return one(q.Exec(ctx, `UPDATE tank.capture_targets
SET backfill_status = @status, backfill_reason = nullif(@reason, ''), backfill_finished_at = clock_timestamp()
WHERE event_id = @event AND token_id = @token AND anchor = @anchor::timestamptz AND backfill_status = 'RUNNING'`, args))
}

func (k TargetKey) args() pgx.NamedArgs {
	return pgx.NamedArgs{"event": k.EventID, "token": k.TokenID, "anchor": k.Anchor}
}

func one(changed int64, err error) (bool, error) { return changed > 0, err }
