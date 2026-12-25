package publish

import (
	"context"
	"encoding/json"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
)

const (
	defaultInterval = 900.0
	defaultMinutes  = 30
	mostCarried     = 2
)

func (c *Cards) ShownClass(ctx context.Context, q store.Querier, eventID string) (*rows.EventClass, error) {
	past, err := readHistory(ctx, q, eventID)
	if err != nil || past.sent == nil {
		return nil, err
	}
	return &past.sent.Class, nil
}

func (c *Cards) Announce(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, news contracts.CardNews,
) (contracts.CardVerdict, error) {
	snapshot, err := eventsdb.Load(ctx, tx, call.EventID)
	if err != nil {
		return contracts.CardVerdict{}, err
	}
	past, err := readHistory(ctx, tx, call.EventID)
	if err != nil {
		return contracts.CardVerdict{}, err
	}
	if heard := past.heard(); snapshot.Event.Class == nil && len(heard) > 0 {
		snapshot.Event.Class = &heard[len(heard)-1].Class
	}
	milestones, err := eventsdb.UntoldMilestones(ctx, tx, call.EventID)
	if err != nil {
		return contracts.CardVerdict{}, err
	}
	found := rule(past, snapshot, milestones, news)
	verdict := contracts.CardVerdict{Reason: found.reason}
	if found.kind != "" {
		card, err := c.card(snapshot, past, milestones, news, found)
		if err != nil {
			return verdict, err
		}
		now := c.Clock.Now()
		verdict.Published, verdict.Version, verdict.NotBefore = true, card.Version, now
		if free := past.sentAt.Add(c.interval()); past.sent != nil && !found.immediate && now.Before(free) {
			verdict.Reason, verdict.NotBefore = rateLimited, free
		}
		if err := c.save(ctx, tx, call, card, verdict.NotBefore); err != nil {
			return verdict, err
		}
	}
	tx.AfterCommit(func(context.Context) {
		c.Log.Info("Card publication decided", "event_id", call.EventID, "kind", string(found.kind),
			"published", verdict.Published, "reason", verdict.Reason, "version", verdict.Version)
	})
	return verdict, nil
}

func (c *Cards) interval() time.Duration {
	return time.Duration(c.Gen.ThresholdFloat("update_rate_limit_s", defaultInterval) * float64(time.Second))
}

func (c *Cards) card(
	snapshot eventsdb.Snapshot, past history, milestones []rows.Watch, news contracts.CardNews, found ruling,
) (rows.Card, error) {
	event, now := snapshot.Event, c.Clock.Now()
	short := shortCard{
		kind: found.kind, event: event, news: news, carried: unsent(past.waiting),
		minutes: c.Gen.ThresholdInt("research_turn_limit_min", defaultMinutes), now: now,
	}
	if news.Link == rows.LinkDenial {
		short.carried = nil
	}
	text, link := c.labels.compose(short)
	card := rows.Card{
		EventID: event.EventID, Version: past.highest + 1, Kind: found.kind, Class: *event.Class,
		TokenIDs: append([]string{}, event.TokenIDs...), Body: rows.CardBody{Text: text, Source: link},
		AnalysisIDs: []string{}, Immediate: found.immediate, Build: c.Gen.CodeVersion(), CreatedAt: now,
		Reviews: []rows.Review{},
	}
	evidence := rows.CardEvidence{
		Event: eventdom.EventView(snapshot, eventdom.Derived{UntoldMilestones: milestones}),
		Facts: append([]rows.Fact{}, eventdom.Claims(snapshot)...), Shown: []record.Record{},
		Contradictions: append([]rows.Contradiction{}, eventdom.Contradictions(snapshot)...),
		Decisions:      map[string]rows.CardDecision{}, Labels: record.Record{}, ExpiredCallIDs: []string{},
		Inputs: record.Record{
			"what": news.What, "why": news.Why, "unconfirmed": news.NotConfirmed, "lead": news.Lead,
			"carried": append([]string{}, short.carried...),
		},
		MilestoneWatchIDs: []string{}, TerminalCorrection: event.Lifecycle == rows.LifecycleInvalidated,
		Gate: record.Record{
			"reason": found.reason, "trigger_item_id": news.Source.ItemID, "trigger_freshness": event.Freshness,
			"thresholds": record.Record{"update_rate_limit_s": c.interval().Seconds()},
		},
	}
	if past.sent != nil {
		evidence.Gate["compared_version"] = past.sent.Version
	}
	for _, watch := range milestones {
		evidence.MilestoneWatchIDs = append(evidence.MilestoneWatchIDs, watch.WatchID)
	}
	raw, err := json.Marshal(evidence)
	if err != nil {
		return card, err
	}
	card.Evidence, err = record.DecodeRecord(store.CleanJSON(raw))
	return card, err
}

func unsent(waiting []rows.Card) []string {
	carried := []string{}
	for _, card := range waiting {
		if card.Kind != rows.CardUpdate || card.Immediate {
			continue
		}
		inputs := record.Map(card.Evidence, "inputs")
		carried = append(carried, record.Strings(inputs, "carried")...)
		if what := record.Str(inputs, "what"); what != "" {
			carried = append(carried, what)
		}
	}
	return carried[max(0, len(carried)-mostCarried):]
}

func (c *Cards) save(ctx context.Context, tx store.Tx, call contracts.ToolCall, card rows.Card, due time.Time) error {
	session, err := agentdb.Session(ctx, tx, call.SessionID)
	if err != nil {
		return err
	}
	if session == nil {
		return fault.Runtime("Agent session %s does not exist", call.SessionID)
	}
	card.SessionID, card.Model, card.PromptVersion = &session.SessionID, &session.Model, &session.PromptVersion
	if err := eventsdb.AddCard(ctx, tx, card); err != nil {
		return err
	}
	if err := c.Outbox.SupersedeCards(ctx, tx, card.EventID, card.Version); err != nil {
		return err
	}
	message := contracts.OutMessage{
		Kind: rows.TelegramCard, Key: rows.TelegramKeyCard(card.EventID, card.Version), ChatID: c.AlertsChat,
		EventID: card.EventID, SessionID: call.SessionID, CardVersion: card.Version, NotBefore: due,
	}
	thread, err := telegramdb.ThreadCard(ctx, tx, card.EventID)
	if err != nil {
		return err
	}
	if thread != nil && thread.EventID != nil && *thread.EventID != card.EventID && thread.ChatID == c.AlertsChat {
		message.ReplyTo = thread.MessageID
	}
	_, inserted, err := c.Outbox.Enqueue(ctx, tx, message)
	if err != nil {
		return err
	}
	if !inserted {
		return fault.Runtime("Card %s was queued before", message.Key)
	}
	tx.AfterCommit(func(context.Context) { c.Outbox.Wake() })
	return nil
}
