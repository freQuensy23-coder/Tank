package compute

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
)

const reachedAnalysis = `SELECT analysis_id FROM tank.token_analyses
WHERE event_id = @event_id AND token_id = @token_id AND cutoff <= @now::timestamptz
ORDER BY cutoff DESC, created_at DESC, analysis_id COLLATE "C" DESC LIMIT 1`

func NewestAnalysis(
	ctx context.Context, q store.Querier, eventID, token string, now time.Time,
) (*rows.Analysis, error) {
	newest, err := eventsdb.NewestAnalysis(ctx, q, eventID, token)
	if err != nil || newest == nil || !newest.Cutoff.After(now) {
		return newest, err
	}
	reached, err := store.Collect[string](ctx, q, reachedAnalysis, pgx.NamedArgs{
		"event_id": eventID, "token_id": token, "now": now,
	})
	if err != nil || len(reached) == 0 {
		return nil, err
	}
	return eventsdb.Analysis(ctx, q, reached[0])
}
