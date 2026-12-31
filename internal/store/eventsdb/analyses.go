package eventsdb

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	analysisColumns = `analysis_id, event_id, token_id, cutoff, created_at, move_class, data_confidence, truth, build`

	insertAnalysis = `INSERT INTO tank.token_analyses (` + analysisColumns + `)
VALUES (@id, @event_id, @token_id, @cutoff::timestamptz, @created_at::timestamptz, @move_class, @data_confidence,
	@truth::jsonb, @build)`

	getAnalysis = `SELECT ` + analysisColumns + ` FROM tank.token_analyses WHERE analysis_id = @id`
)

func AddAnalysis(ctx context.Context, tx store.Tx, a rows.Analysis) error {
	_, err := store.Affected(ctx, tx, insertAnalysis, cleaned(pgx.NamedArgs{
		"id": a.AnalysisID, "event_id": a.EventID, "token_id": a.TokenID, "cutoff": a.Cutoff,
		"created_at": a.CreatedAt, "move_class": a.MoveClass, "data_confidence": a.DataConfidence,
		"truth": a.Truth, "build": a.Build,
	}))
	return err
}

func Analysis(ctx context.Context, q store.Querier, analysisID string) (*rows.Analysis, error) {
	return optional[rows.Analysis](ctx, q, getAnalysis, pgx.NamedArgs{"id": analysisID})
}
