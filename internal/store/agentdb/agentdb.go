package agentdb

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Refusal struct {
	Tool    string
	Status  rows.ToolStatus
	Content json.RawMessage
	At      time.Time
}

type MoveReason int

const (
	MoveMerge MoveReason = iota
	MoveFailure
)

type StallFacts struct {
	Waiting          int
	OldestWaiting    *time.Time
	Running          int
	RunningSince     *time.Time
	ModelCallsWithin int
}

func clean(text *string) *string {
	if text == nil {
		return nil
	}
	cleaned := store.CleanText(*text)
	return &cleaned
}

func single[T any](ctx context.Context, q store.Querier, sql string, args pgx.NamedArgs) (*T, error) {
	row, found, err := store.One[T](ctx, q, sql, args)
	if err != nil || !found {
		return nil, err
	}
	return &row, nil
}
