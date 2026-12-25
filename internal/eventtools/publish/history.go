package publish

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
)

const storyOf = `WITH RECURSIVE story AS (
	SELECT @event::text AS event_id
	UNION
	SELECT e.event_id FROM tank.events e JOIN story s ON e.merged_into = s.event_id)
SELECT event_id FROM story ORDER BY event_id = @event DESC, event_id COLLATE "C"`

type history struct {
	highest int32
	sent    *rows.Card
	sentAt  time.Time
	waiting []rows.Card
	report  *reportedClass
}

type reportedClass struct {
	class rows.EventClass
	at    time.Time
}

func readHistory(ctx context.Context, q store.Querier, eventID string) (past history, err error) {
	story, err := store.Collect[string](ctx, q, storyOf, pgx.NamedArgs{"event": eventID})
	if err != nil {
		return past, err
	}
	for _, id := range story {
		cards, err := eventsdb.Cards(ctx, q, id)
		if err != nil {
			return past, err
		}
		messages, err := telegramdb.CardMessages(ctx, q, id)
		if err != nil {
			return past, err
		}
		if id == eventID && len(cards) > 0 {
			past.highest = cards[len(cards)-1].Version
		}
		past.read(cards, messages)
		report, err := telegramdb.ByKey(ctx, q, rows.TelegramKeyReport(id, 0))
		if err != nil {
			return past, err
		}
		if err := past.readReport(report); err != nil {
			return past, err
		}
	}
	return past, nil
}

func (h *history) readReport(message *rows.TelegramMessage) error {
	if message == nil || message.Status != rows.TelegramPending && message.Status != rows.TelegramSent ||
		h.report != nil && message.CreatedAt.Before(h.report.at) {
		return nil
	}
	var content rows.AnswerContent
	if err := json.Unmarshal(message.Content, &content); err != nil {
		return err
	}
	if content.Class != "" {
		h.report = &reportedClass{content.Class, message.CreatedAt}
	}
	return nil
}

func (h *history) read(cards []rows.Card, messages []rows.TelegramMessage) {
	for _, message := range messages {
		at := slices.IndexFunc(cards, func(card rows.Card) bool {
			return message.CardVersion != nil && card.Version == *message.CardVersion
		})
		if at < 0 {
			continue
		}
		switch {
		case message.Status == rows.TelegramPending:
			h.waiting = append(h.waiting, cards[at])
		case message.Status == rows.TelegramSent && message.SentAt != nil && !message.SentAt.Before(h.sentAt):
			h.sent, h.sentAt = &cards[at], *message.SentAt
		}
	}
}

func (h history) heard() []rows.Card {
	if h.sent == nil {
		return h.waiting
	}
	return append([]rows.Card{*h.sent}, h.waiting...)
}

type told struct {
	class    rows.EventClass
	stage    string
	verified bool
	marker   any
	denied   bool
	fatal    map[string]bool
	resolved map[string]bool
}

func (h history) told(cards []rows.Card) told {
	known := readTold(cards)
	if h.report != nil && !h.report.at.Before(cards[len(cards)-1].CreatedAt) {
		known.class = h.report.class
	}
	return known
}

func readTold(cards []rows.Card) told {
	newest := cards[len(cards)-1]
	event := record.Map(newest.Evidence, "event")
	known := told{
		class: newest.Class, stage: record.Str(event, "event_state"), verified: record.Truthy(event["state_verified"]),
		marker: event["negative_marker"], fatal: map[string]bool{}, resolved: map[string]bool{},
	}
	for _, card := range cards {
		known.denied = known.denied || record.Truthy(card.Evidence["terminal_correction"])
		for _, found := range records(card.Evidence, "contradictions") {
			if record.Str(found, "severity") == eventdom.SeverityFatal {
				known.fatal[fatalKey(record.Str(found, "text"), record.Strings(found, "fact_ids"))] = true
			}
		}
		for _, id := range record.Strings(card.Evidence, "milestone_watch_ids") {
			known.resolved[id] = true
		}
	}
	return known
}

func fatalKey(text string, facts []string) string {
	key := text
	for _, id := range facts {
		key += "\n" + id
	}
	return key
}
