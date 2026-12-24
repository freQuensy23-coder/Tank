package eventsdb

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	analysisColumns = `analysis_id, event_id, token_id, cutoff, created_at, move_class, data_confidence, truth, action,
	decision, decided_at, build`

	insertAnalysis = `INSERT INTO tank.token_analyses (` + analysisColumns + `)
VALUES (@id, @event_id, @token_id, @cutoff::timestamptz, @created_at::timestamptz, @move_class, @data_confidence,
	@truth::jsonb, @action, @decision::jsonb, @decided_at::timestamptz, @build)`

	getAnalysis = `SELECT ` + analysisColumns + ` FROM tank.token_analyses WHERE analysis_id = @id`

	newestAnalysis = `SELECT ` + analysisColumns + ` FROM tank.token_analyses
WHERE event_id = @event_id AND token_id = @token_id
ORDER BY cutoff DESC, created_at DESC, analysis_id COLLATE "C" DESC LIMIT 1`

	newestDecision = `SELECT ` + analysisColumns + ` FROM tank.token_analyses
WHERE event_id = @event_id AND token_id = @token_id AND decided_at IS NOT NULL
ORDER BY decided_at DESC, analysis_id COLLATE "C" DESC LIMIT 1`

	saveDecision = `UPDATE tank.token_analyses
SET action = @action, decision = @decision::jsonb, decided_at = @now::timestamptz WHERE analysis_id = @id`

	dueRefreshes = `SELECT t.event_id, t.token_id, a.cutoff FROM tank.capture_targets t
CROSS JOIN LATERAL (SELECT cutoff, created_at FROM tank.token_analyses
	WHERE event_id = t.event_id AND token_id = t.token_id
	ORDER BY created_at DESC, analysis_id COLLATE "C" DESC LIMIT 1) a
WHERE t.backfill_finished_at > a.created_at AND t.backfill_finished_at >= @now::timestamptz - interval '30 minutes'
ORDER BY t.backfill_finished_at, t.event_id COLLATE "C", t.token_id COLLATE "C"`
)

func AddAnalysis(ctx context.Context, tx store.Tx, a rows.Analysis) error {
	var docs documents
	args := cleaned(pgx.NamedArgs{
		"id": a.AnalysisID, "event_id": a.EventID, "token_id": a.TokenID, "cutoff": a.Cutoff,
		"created_at": a.CreatedAt, "move_class": a.MoveClass, "data_confidence": a.DataConfidence,
		"truth": docs.add(a.Truth), "action": a.Action, "decision": docs.add(a.Decision), "decided_at": a.DecidedAt,
		"build": a.Build,
	})
	if docs.err != nil {
		return docs.err
	}
	_, err := store.Affected(ctx, tx, insertAnalysis, args)
	return err
}

func Analysis(ctx context.Context, q store.Querier, analysisID string) (*rows.Analysis, error) {
	return optional[rows.Analysis](ctx, q, getAnalysis, pgx.NamedArgs{"id": analysisID})
}

func NewestAnalysis(ctx context.Context, q store.Querier, eventID, tokenID string) (*rows.Analysis, error) {
	return optional[rows.Analysis](ctx, q, newestAnalysis, pgx.NamedArgs{"event_id": eventID, "token_id": tokenID})
}

func NewestDecision(ctx context.Context, q store.Querier, eventID, tokenID string) (*rows.Analysis, error) {
	return optional[rows.Analysis](ctx, q, newestDecision, pgx.NamedArgs{"event_id": eventID, "token_id": tokenID})
}

func SaveDecision(ctx context.Context, tx store.Tx, analysisID, action string, decision any, now time.Time) error {
	var docs documents
	args := cleaned(pgx.NamedArgs{"id": analysisID, "action": action, "decision": docs.add(decision), "now": now})
	if docs.err != nil {
		return docs.err
	}
	return changedOne(ctx, tx, saveDecision, args, "ana.market_truth", analysisID)
}

func DueRefreshes(ctx context.Context, q store.Querier, now time.Time) ([]Refresh, error) {
	return store.Collect[Refresh](ctx, q, dueRefreshes, pgx.NamedArgs{"now": now})
}
