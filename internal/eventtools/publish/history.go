package publish

import (
	"context"
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type history struct {
	highest       int32
	firstFull     *rows.Card
	ordinary      bool
	previous      *rows.Card
	waiting       *rows.TelegramMessage
	failed        bool
	sent          *rows.Card
	sentMessage   *rows.TelegramMessage
	preliminaries bool
}

func readHistory(ctx context.Context, q store.Querier, eventID string, preliminary bool) (history, error) {
	cards, err := eventsdb.Cards(ctx, q, eventID)
	if err != nil || len(cards) == 0 {
		return history{}, err
	}
	past := history{highest: cards[len(cards)-1].Version, preliminaries: preliminary}
	for i, card := range cards {
		past.ordinary = past.ordinary || card.Kind != rows.CardPreliminary
		if card.Kind == rows.CardFull && past.firstFull == nil {
			past.firstFull = &cards[i]
		}
		if (card.Kind == rows.CardPreliminary) == preliminary {
			past.previous = &cards[i]
		}
	}
	if past.previous == nil {
		return past, nil
	}
	messages, err := telegramdb.CardMessages(ctx, q, eventID)
	if err != nil {
		return history{}, err
	}
	past.read(cards, messages)
	return past, nil
}

func (h *history) read(cards []rows.Card, messages []rows.TelegramMessage) {
	for i, message := range messages {
		if message.CardVersion == nil {
			continue
		}
		if *message.CardVersion == h.previous.Version {
			h.failed = message.Status == rows.TelegramFailed
			if message.Status == rows.TelegramPending {
				h.waiting = &messages[i]
			}
		}
		if message.Status == rows.TelegramSent && message.SentAt != nil &&
			(h.sentMessage == nil || !message.SentAt.Before(*h.sentMessage.SentAt)) {
			h.sentMessage = &messages[i]
		}
	}
	if h.sentMessage == nil {
		return
	}
	at := slices.IndexFunc(cards, func(card rows.Card) bool { return card.Version == *h.sentMessage.CardVersion })
	if at < 0 || (cards[at].Kind == rows.CardPreliminary) != h.preliminaries {
		h.sentMessage = nil
		return
	}
	h.sent = &cards[at]
}

func (h *history) baseline() *rows.Card {
	if h.sent != nil {
		return h.sent
	}
	return h.previous
}

func (h *history) comparison() record.Record {
	card := h.baseline()
	if card == nil {
		return nil
	}
	view := cardView(*card)
	view["published_at"] = nil
	if h.sentMessage != nil {
		view["published_at"] = timeprec.ISO(*h.sentMessage.SentAt)
	}
	return view
}

func cardView(card rows.Card) record.Record {
	event := record.CloneRecord(record.Map(card.Evidence, "event"))
	if event == nil {
		event = record.Record{}
	}
	contradictions := []any{}
	for _, entry := range records(card.Evidence, "contradictions") {
		contradictions = append(contradictions, contradiction(entry))
	}
	event["contradictions"] = contradictions
	decisions := []any{}
	for _, token := range sortedKeys(record.Map(card.Evidence, "decisions")) {
		if frozen := record.Map(record.Map(card.Evidence, "decisions"), token); frozen != nil {
			decision := record.CloneRecord(record.Map(frozen, "decision"))
			if decision == nil {
				decision = record.Record{}
			}
			decision["token_id"], decision["action"] = token, frozen["action"]
			decisions = append(decisions, decision)
		}
	}
	return record.Record{
		"card_struct": record.Record{"event": event, "assessment": record.Record{"class": string(card.Class)}},
		"decisions":   decisions, "ems_class": string(card.Class), "event_state": event["event_state"],
		"state_verified": event["state_verified"], "negative_marker": event["negative_marker"],
		"terminal_correction": card.Evidence["terminal_correction"],
	}
}
