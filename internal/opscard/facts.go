package opscard

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Facts struct {
	ItemID, SourceID, SourceName string
	Title, Body, URL             string
	Quoted                       any
	Status                       rows.ItemStatus
	Outcome                      string
	Fetched                      bool
	Relevance                    *float64
	Bypassed                     bool
	HandedTo                     string
	Session                      *Session
	Decision                     *Decision
}

type Session struct {
	Reason   string
	Accepted bool
}

type Decision struct {
	Send     bool
	Reason   string
	Delivery Delivery
}

type Delivery struct {
	Status   rows.TelegramStatus
	Attempts int
	Error    string
	Sent     MessageRef
}

type MessageRef struct {
	ChatID, MessageID int64
}

const factsSQL = `SELECT i.source_id, i.title, i.body, i.url, i.meta, i.status, i.outcome,
	i.content_hash IS NOT NULL AS fetched, i.relevance, i.scored_at, i.session_id, s.status_reason,
	coalesce((SELECT m.seq IS NOT NULL FROM tank.agent_messages m
		WHERE m.session_id = i.session_id AND m.kind = 'INPUT'
			AND (m.dedup_key = 'item:' || i.item_id OR starts_with(m.dedup_key, 'item:' || i.item_id || ':'))
		ORDER BY m.id DESC LIMIT 1), false) AS accepted,
	CASE WHEN i.route ? 'handed_from' THEN e.statement END AS handed_to,
	d.send, d.reason, m.status AS delivery, m.attempts, m.error, m.chat_id, m.message_id
FROM tank.items i
LEFT JOIN tank.agent_sessions s ON s.session_id = i.session_id
LEFT JOIN tank.events e ON e.event_id = i.event_id
LEFT JOIN LATERAL (
	SELECT decision_id, send, reason FROM tank.decisions WHERE item_id = i.item_id
	ORDER BY created_at DESC, decision_id COLLATE "C" DESC LIMIT 1) d ON true
LEFT JOIN tank.telegram_messages m ON m.decision_id = d.decision_id
WHERE i.item_id = @item`

type factRow struct {
	SourceID         string
	Title, Body, URL *string
	Meta             record.Record
	Status           string
	Outcome          *string
	Fetched          bool
	Relevance        *float64
	ScoredAt         *time.Time
	SessionID        *string
	StatusReason     *string
	Accepted         bool
	HandedTo         *string
	Send             *bool
	Reason           *string
	Delivery         *string
	Attempts         *int
	Error            *string
	ChatID           *int64
	MessageID        *int64
}

func load(ctx context.Context, q store.Querier, policy PolicyPort, itemID string) (Facts, error) {
	row, found, err := store.One[factRow](ctx, q, factsSQL, pgx.NamedArgs{"item": itemID})
	if err != nil {
		return Facts{}, err
	}
	if !found {
		return Facts{}, fault.Runtime("Item %s does not exist", itemID)
	}
	f := Facts{
		ItemID: itemID, SourceID: row.SourceID, SourceName: record.Str(row.Meta, "source_name"),
		Title: value(row.Title), Body: value(row.Body), URL: value(row.URL), Quoted: row.Meta["quoted"],
		Status: rows.ItemStatus(row.Status), Outcome: value(row.Outcome), Fetched: row.Fetched,
		Relevance: row.Relevance, Bypassed: row.bypassed(policy), HandedTo: value(row.HandedTo),
	}
	if row.SessionID != nil {
		f.Session = &Session{Reason: value(row.StatusReason), Accepted: row.Accepted}
	}
	if row.Send != nil {
		f.Decision = &Decision{
			Send: *row.Send, Reason: value(row.Reason),
			Delivery: Delivery{
				Status: rows.TelegramStatus(value(row.Delivery)), Attempts: value(row.Attempts), Error: value(row.Error),
				Sent: MessageRef{ChatID: value(row.ChatID), MessageID: value(row.MessageID)},
			},
		}
	}
	return f, nil
}

func (r factRow) bypassed(policy PolicyPort) bool {
	filtered := policy.IsFiltered(r.SourceID, record.Str(r.Meta, "subtype"), record.Str(r.Meta, "author_role"))
	return r.Relevance != nil && (r.ScoredAt == nil || !filtered)
}

func value[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}
