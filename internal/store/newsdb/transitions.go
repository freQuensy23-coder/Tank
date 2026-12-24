package newsdb

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Score struct {
	Relevance           *float64
	Calls               int16
	TokensIn, TokensOut int32
	Now                 time.Time
}

const (
	OutcomeBelowCutoff          = "BELOW_CUTOFF"
	OutcomeAgentIncomplete      = "AGENT_INCOMPLETE"
	OutcomeSessionFailed        = "SESSION_FAILED"
	OutcomeAssessmentIncomplete = "ASSESSMENT_INCOMPLETE"
	OutcomeNoEventPrefix        = "NO_EVENT: "

	fetchTries  = 200
	fetchTime   = 48 * time.Hour
	decideTries = 30
	longestWait = 24 * time.Hour
)

func SetDuplicate(ctx context.Context, tx store.Tx, itemID, originalID string) (bool, error) {
	return changed(ctx, tx, `UPDATE tank.items SET status = 'DUPLICATE', duplicate_of = @original, outcome = NULL
		WHERE item_id = @id AND status = 'NEW'`, pgx.NamedArgs{"id": itemID, "original": originalID})
}

func AddScore(ctx context.Context, q store.Querier, itemID string, s Score) error {
	const first = `status = 'NEW' AND relevance IS NULL AND @score::float8 IS NOT NULL`
	_, err := store.Affected(ctx, q, `UPDATE tank.items SET
			scoring_calls = scoring_calls + @calls::smallint,
			scoring_tokens_in = scoring_tokens_in + @tokens_in::int,
			scoring_tokens_out = scoring_tokens_out + @tokens_out::int,
			scored_at = CASE WHEN @calls::smallint > 0 OR `+first+` THEN @now::timestamptz ELSE scored_at END,
			relevance = CASE WHEN `+first+` THEN @score::float8 ELSE relevance END,
			outcome = CASE WHEN `+first+` THEN NULL ELSE outcome END,
			attempts = CASE WHEN `+first+` THEN 0 ELSE attempts END,
			next_attempt_at = CASE WHEN `+first+` THEN @now::timestamptz ELSE next_attempt_at END
		WHERE item_id = @id`,
		pgx.NamedArgs{
			"id": itemID, "score": s.Relevance, "calls": s.Calls, "tokens_in": s.TokensIn, "tokens_out": s.TokensOut,
			"now": s.Now,
		})
	return err
}

func FilterOut(ctx context.Context, tx store.Tx, itemID string) (bool, error) {
	return changed(ctx, tx, `UPDATE tank.items SET status = 'FILTERED_OUT', outcome = @outcome
		WHERE item_id = @id AND status = 'NEW' AND relevance IS NOT NULL`,
		pgx.NamedArgs{"id": itemID, "outcome": OutcomeBelowCutoff})
}

func GiveToAgent(ctx context.Context, tx store.Tx, itemID, sessionID string, r rows.Route) (bool, error) {
	return changed(ctx, tx, `UPDATE tank.items SET status = 'WITH_AGENT', session_id = @session, outcome = NULL, attempts = 0,
			route = CASE WHEN route ? 'reanalysis' THEN jsonb_build_object('reanalysis', route->'reanalysis')
				ELSE '{}'::jsonb END || @route::jsonb
		WHERE item_id = @id AND status = 'NEW'`,
		pgx.NamedArgs{"id": itemID, "session": sessionID, "route": r})
}

func Finish(ctx context.Context, tx store.Tx, itemID string, to rows.ItemStatus, outcome string) (bool, error) {
	if to != rows.ItemDone && to != rows.ItemFailed {
		return false, fault.Value("An item with the agent cannot become %s", to)
	}
	return changed(ctx, tx, `UPDATE tank.items SET status = @to, outcome = nullif(@outcome::text, '')
		WHERE item_id = @id AND status = 'WITH_AGENT'`,
		pgx.NamedArgs{"id": itemID, "to": string(to), "outcome": store.CleanText(outcome)})
}

func Accept(ctx context.Context, tx store.Tx, itemID string) error {
	_, err := store.Affected(ctx, tx, `UPDATE tank.items SET status = 'DONE', outcome = NULL WHERE item_id = @id
			AND (status IN ('WITH_AGENT', 'FAILED') OR status = 'DONE' AND starts_with(outcome, @rejected))`,
		pgx.NamedArgs{"id": itemID, "rejected": OutcomeNoEventPrefix})
	return err
}

func Reject(ctx context.Context, tx store.Tx, itemID, outcome string) error {
	finished, err := Finish(ctx, tx, itemID, rows.ItemDone, outcome)
	if err != nil || finished {
		return err
	}
	_, err = store.Affected(ctx, tx, `UPDATE tank.items SET outcome = @outcome WHERE item_id = @id AND status = 'DONE'
			AND NOT EXISTS (SELECT 1 FROM tank.event_items r WHERE r.item_id = items.item_id)`,
		pgx.NamedArgs{"id": itemID, "outcome": store.CleanText(outcome)})
	return err
}

func SetOutcome(ctx context.Context, tx store.Tx, itemID, outcome string) (bool, error) {
	if outcome != OutcomeSessionFailed && outcome != OutcomeAssessmentIncomplete {
		return false, fault.Value("A finished item cannot get the outcome %s", outcome)
	}
	return changed(ctx, tx, `UPDATE tank.items SET outcome = @outcome WHERE item_id = @id AND status = 'DONE'`,
		pgx.NamedArgs{"id": itemID, "outcome": outcome})
}

func ClearOutcome(ctx context.Context, tx store.Tx, itemIDs []string) error {
	return updateMany(ctx, tx, `outcome = NULL`,
		`status = 'DONE' AND outcome = ANY(@outcomes::text[])
			AND EXISTS (SELECT 1 FROM tank.event_items r WHERE r.item_id = items.item_id)`,
		pgx.NamedArgs{"ids": list(itemIDs), "outcomes": []string{OutcomeSessionFailed, OutcomeAssessmentIncomplete}})
}

func Recapture(ctx context.Context, tx store.Tx, itemID string, now time.Time) (bool, error) {
	return changed(ctx, tx, `UPDATE tank.items SET status = 'NEW', duplicate_of = NULL, outcome = NULL, route = NULL,
			attempts = 0, next_attempt_at = @now::timestamptz, meta = meta || '{"recaptured": true}'
		WHERE item_id = @id AND status = 'DUPLICATE'`, pgx.NamedArgs{"id": itemID, "now": now})
}

func Reopen(ctx context.Context, tx store.Tx, itemID string, analysis int, now time.Time) (bool, error) {
	return changed(ctx, tx, `UPDATE tank.items SET status = 'NEW', outcome = NULL, session_id = NULL, route = @route::jsonb,
			relevance = CASE WHEN content_hash IS NULL THEN relevance ELSE coalesce(relevance, 1) END,
			attempts = 0, next_attempt_at = @now::timestamptz
		WHERE item_id = @id AND status = 'FAILED'`,
		pgx.NamedArgs{"id": itemID, "route": rows.Route{Reanalysis: analysis}, "now": now})
}

func Later(ctx context.Context, q store.Querier, itemID string, at time.Time) error {
	_, err := store.Affected(ctx, q, `UPDATE tank.items SET next_attempt_at = @at::timestamptz
		WHERE item_id = @id AND status = 'NEW'`, pgx.NamedArgs{"id": itemID, "at": at})
	return err
}

func Fail(ctx context.Context, tx store.Tx, itemID, class string, stage Stage, retryAfter time.Duration, now time.Time) (rows.ItemStatus, error) {
	condition, err := stage.condition()
	if err != nil {
		return "", err
	}
	tries, spent, final := decideTries, time.Duration(0), rows.ItemExpired
	if stage == StageFetch {
		tries, spent, final = fetchTries, fetchTime, rows.ItemFailed
	}
	status, _, err := store.One[string](ctx, tx, `UPDATE tank.items SET attempts = attempts + 1, outcome = @class,
			status = CASE WHEN attempts + 1 >= @tries::int AND observed_at <= @since::timestamptz THEN @final::text ELSE status END,
			next_attempt_at = @now::timestamptz
				+ make_interval(secs => greatest(least(900, 15 * 2 ^ least(attempts, 10)), @wait::float8))
		WHERE item_id = @id AND `+condition+` RETURNING status`,
		pgx.NamedArgs{
			"id": itemID, "class": store.CleanText(class), "tries": tries, "final": string(final), "now": now,
			"since": now.Add(-spent),
			"wait":  min(retryAfter, longestWait).Seconds(),
		})
	return rows.ItemStatus(status), err
}

func MoveToSession(ctx context.Context, tx store.Tx, itemIDs []string, sessionID string) error {
	return updateMany(ctx, tx, `session_id = @session`, `true`,
		pgx.NamedArgs{"ids": list(itemIDs), "session": sessionID})
}

func BackToNew(ctx context.Context, tx store.Tx, itemIDs []string, now time.Time) error {
	return updateMany(ctx, tx, `status = 'NEW', session_id = NULL, outcome = NULL, attempts = 0,
		next_attempt_at = @now::timestamptz`, `status = 'WITH_AGENT'`,
		pgx.NamedArgs{"ids": list(itemIDs), "now": now})
}

func updateMany(ctx context.Context, tx store.Tx, set, where string, args pgx.NamedArgs) error {
	_, err := store.Affected(ctx, tx, `WITH locked AS MATERIALIZED (
			SELECT item_id FROM tank.items WHERE item_id = ANY(@ids::text[]) AND `+where+`
			ORDER BY item_id COLLATE "C" FOR NO KEY UPDATE)
		UPDATE tank.items i SET `+set+` FROM locked l WHERE i.item_id = l.item_id`, args)
	return err
}
