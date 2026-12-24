package eventsdb

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	cardColumns = `event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, session_id, model,
	prompt_version, build, created_at, reviews`

	insertCard = `INSERT INTO tank.cards (` + cardColumns + `)
VALUES (@event_id, @version, @kind, @class, @token_ids::text[], @body::jsonb, @analysis_ids::text[],
	@evidence::jsonb, @immediate, @session_id, @model, @prompt_version, @build, @created_at::timestamptz,
	@reviews::jsonb)`

	getCard = `SELECT ` + cardColumns + ` FROM tank.cards WHERE event_id = @event_id AND version = @version`

	cardsOfEvent = `SELECT ` + cardColumns + ` FROM tank.cards WHERE event_id = @event_id ORDER BY version`

	addCardReview = `UPDATE tank.cards SET reviews = reviews || jsonb_build_array(@review::jsonb)
WHERE event_id = @event_id AND version = @version`
)

func AddCard(ctx context.Context, tx store.Tx, c rows.Card) error {
	if c.Evidence == nil {
		c.Evidence = map[string]any{}
	}
	var docs documents
	args := cleaned(pgx.NamedArgs{
		"event_id": c.EventID, "version": c.Version, "kind": string(c.Kind), "class": string(c.Class),
		"token_ids": c.TokenIDs, "body": docs.add(c.Body), "analysis_ids": c.AnalysisIDs,
		"evidence": docs.add(c.Evidence), "immediate": c.Immediate, "session_id": c.SessionID, "model": c.Model,
		"prompt_version": c.PromptVersion, "build": c.Build, "created_at": c.CreatedAt, "reviews": docs.add(c.Reviews),
	})
	if docs.err != nil {
		return docs.err
	}
	_, err := store.Affected(ctx, tx, insertCard, args)
	return err
}

func Card(ctx context.Context, q store.Querier, eventID string, version int32) (*rows.Card, error) {
	return optional[rows.Card](ctx, q, getCard, pgx.NamedArgs{"event_id": eventID, "version": version})
}

func Cards(ctx context.Context, q store.Querier, eventID string) ([]rows.Card, error) {
	return store.Collect[rows.Card](ctx, q, cardsOfEvent, pgx.NamedArgs{"event_id": eventID})
}

func AddCardReview(ctx context.Context, tx store.Tx, eventID string, version int32, r rows.Review) error {
	args := pgx.NamedArgs{"event_id": eventID, "version": version}
	return appendReview(ctx, tx, addCardReview, args, r, "out.alerts", fmt.Sprintf("%s:%d", eventID, version))
}
