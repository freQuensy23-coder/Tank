package eventsdb

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type StoryDecision struct {
	rows.Decision
	Delivery    *rows.TelegramStatus
	DeliveredAt *time.Time
}

const (
	decisionColumns = `d.decision_id, d.event_id, d.session_id, d.news_key, d.item_id, d.milestone_id, d.send, d.text,
	d.source_url, d.reason, d.model, d.prompt_version, d.build, d.created_at`

	insertDecision = `INSERT INTO tank.decisions (decision_id, event_id, session_id, news_key, item_id, milestone_id, send,
	text, source_url, reason, model, prompt_version, build, created_at)
VALUES (@id, @event, @session, @news_key, @item, @milestone, @send, @text, @source_url, @reason, @model,
	@prompt_version, @build, @created_at::timestamptz)`

	decisionOn = `SELECT ` + decisionColumns + ` FROM tank.decisions d
WHERE d.session_id = @session AND d.news_key = @news_key`
)

var decisionsOfStory = store.StoryOf("@event::text") + `SELECT ` + decisionColumns + `,
	m.status AS delivery, m.sent_at AS delivered_at
FROM story s JOIN tank.decisions d USING (event_id)
LEFT JOIN tank.telegram_messages m ON m.decision_id = d.decision_id
ORDER BY d.created_at, d.decision_id COLLATE "C"`

func AddDecision(ctx context.Context, tx store.Tx, d rows.Decision) error {
	_, err := store.Affected(ctx, tx, insertDecision, cleaned(pgx.NamedArgs{
		"id": d.DecisionID, "event": d.EventID, "session": d.SessionID, "news_key": d.NewsKey, "item": d.ItemID,
		"milestone": d.MilestoneID, "send": d.Send, "text": d.Text, "source_url": d.SourceURL, "reason": d.Reason,
		"model": d.Model, "prompt_version": d.PromptVersion, "build": d.Build, "created_at": d.CreatedAt,
	}))
	return err
}

func DecisionOn(ctx context.Context, q store.Querier, sessionID, newsKey string) (*rows.Decision, error) {
	return optional[rows.Decision](ctx, q, decisionOn, pgx.NamedArgs{"session": sessionID, "news_key": newsKey})
}

func Decisions(ctx context.Context, q store.Querier, eventID string) ([]StoryDecision, error) {
	return store.Collect[StoryDecision](ctx, q, decisionsOfStory, pgx.NamedArgs{"event": eventID})
}
