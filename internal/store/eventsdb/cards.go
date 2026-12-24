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
	card, err := optional[rows.Card](ctx, q, getCard, pgx.NamedArgs{"event_id": eventID, "version": version})
	if card != nil {
		dropNullLayout(card)
	}
	return card, err
}

func Cards(ctx context.Context, q store.Querier, eventID string) ([]rows.Card, error) {
	cards, err := store.Collect[rows.Card](ctx, q, cardsOfEvent, pgx.NamedArgs{"event_id": eventID})
	for i := range cards {
		dropNullLayout(&cards[i])
	}
	return cards, err
}

func dropNullLayout(c *rows.Card) {
	if string(c.Body.RichMessage) == "null" {
		c.Body.RichMessage = nil
	}
}

func AddCardReview(ctx context.Context, tx store.Tx, eventID string, version int32, r rows.Review) error {
	args := pgx.NamedArgs{"event_id": eventID, "version": version}
	return appendReview(ctx, tx, addCardReview, args, r, "out.alerts", fmt.Sprintf("%s:%d", eventID, version))
}
