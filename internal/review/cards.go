package review

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const cardsSQL = `SELECT event_id, version, kind, class, token_ids, body, immediate, session_id, model, prompt_version, build,
	created_at, reviews, analysis_ids, evidence
FROM tank.cards
WHERE (@since::timestamptz IS NULL OR created_at >= @since) AND (@until::timestamptz IS NULL OR created_at < @until)
	AND (@event_id::text IS NULL OR event_id = @event_id)
	AND (@versions::int[] IS NULL OR version = ANY(@versions))
	AND (@after_at::timestamptz IS NULL OR (created_at, event_id COLLATE "C", version) > (@after_at, @after_event, @after_version::int))
ORDER BY created_at, event_id COLLATE "C", version LIMIT @most`

type Cursor struct {
	At      time.Time
	EventID string
	Version int32
}

type Page struct {
	EventID      string
	Since, Until *time.Time
	Versions     []int32
	Limit        int
	After        *Cursor
}

type cardRow struct {
	EventID                         string
	Version                         int32
	Kind, Class                     string
	TokenIDs                        []string
	Body                            json.RawMessage
	Immediate                       bool
	SessionID, Model, PromptVersion *string
	Build                           string
	CreatedAt                       time.Time
	Reviews                         json.RawMessage
	AnalysisIDs                     []string
	Evidence                        json.RawMessage
}

func ParseCursor(text string) (*Cursor, error) {
	wrong := usage("expects next_after of the previous page: a JSON [time, key] pair")
	decoded, err := record.Decode([]byte(text))
	if err != nil {
		return nil, wrong
	}
	pair, _ := decoded.([]any)
	if len(pair) != 2 {
		return nil, wrong
	}
	moment, timed := pair[0].(string)
	key, keyed := pair[1].(string)
	colon := strings.LastIndex(key, ":")
	if !timed || !keyed || colon < 1 {
		return nil, wrong
	}
	at, err := timeprec.ParseTime(moment)
	if err != nil {
		return nil, wrong
	}
	version, err := strconv.ParseInt(key[colon+1:], 10, 32)
	if err != nil {
		return nil, wrong
	}
	return &Cursor{At: at, EventID: key[:colon], Version: int32(version)}, nil
}

func (s *Service) List(ctx context.Context, page Page) (record.Object, error) {
	cards, pagination, err := readCards(ctx, s.store, page)
	if err != nil {
		return nil, err
	}
	documents := make([]any, len(cards))
	for i, card := range cards {
		if documents[i], err = card.document(); err != nil {
			return nil, err
		}
	}
	return record.Object{{Key: "cards", Value: documents}, {Key: "pagination", Value: pagination}}, nil
}

func readCards(ctx context.Context, q store.Querier, page Page) ([]cardRow, record.Object, error) {
	if page.Limit < 1 || page.Limit > MostCards {
		return nil, nil, fault.Value("limit must be 1..%d", MostCards)
	}
	args := pgx.NamedArgs{
		"since": page.Since, "until": page.Until, "event_id": nil, "versions": page.Versions,
		"after_at": nil, "after_event": nil, "after_version": nil, "most": page.Limit + 1,
	}
	if page.EventID != "" {
		args["event_id"] = page.EventID
	}
	if page.After != nil {
		args["after_at"], args["after_event"], args["after_version"] = page.After.At, page.After.EventID, page.After.Version
	}
	cards, err := store.Collect[cardRow](ctx, q, cardsSQL, args)
	if err != nil {
		return nil, nil, err
	}
	more := len(cards) > page.Limit
	var next any
	if more {
		cards = cards[:page.Limit]
		last := cards[page.Limit-1]
		next = []any{timeprec.ISO(last.CreatedAt), fmt.Sprintf("%s:%d", last.EventID, last.Version)}
	}
	return cards, record.Object{
		{Key: "limit", Value: page.Limit}, {Key: "returned", Value: len(cards)}, {Key: "has_more", Value: more},
		{Key: "next_after", Value: next},
	}, nil
}

func (c cardRow) document() (record.Object, error) {
	body, err := record.DecodeOrdered(c.Body)
	if err != nil {
		return nil, err
	}
	reviews, err := record.DecodeOrdered(c.Reviews)
	if err != nil {
		return nil, err
	}
	return record.Object{
		{Key: "event_id", Value: c.EventID}, {Key: "version", Value: int(c.Version)}, {Key: "kind", Value: c.Kind},
		{Key: "class", Value: c.Class}, {Key: "token_ids", Value: list(c.TokenIDs)}, {Key: "body", Value: body},
		{Key: "immediate", Value: c.Immediate}, {Key: "session_id", Value: optional(c.SessionID)},
		{Key: "model", Value: optional(c.Model)}, {Key: "prompt_version", Value: optional(c.PromptVersion)},
		{Key: "build", Value: c.Build}, {Key: "created_at", Value: timeprec.ISO(c.CreatedAt)}, {Key: "reviews", Value: reviews},
	}, nil
}

func list(texts []string) []any {
	values := make([]any, len(texts))
	for i, text := range texts {
		values[i] = text
	}
	return values
}

func optional[T any](value *T) any {
	if value == nil {
		return nil
	}
	return *value
}

func moment(at *time.Time) any {
	if at == nil {
		return nil
	}
	return timeprec.ISO(*at)
}
