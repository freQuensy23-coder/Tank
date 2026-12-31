package review

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const decisionsSQL = `SELECT d.decision_id, d.event_id, d.session_id, d.news_key, d.item_id, d.milestone_id, d.send, d.text,
	d.source_url, d.reason, d.model, d.prompt_version, d.build, d.created_at,
	m.status AS delivery, m.attempts, m.error, m.message_id, m.sent_at
FROM tank.decisions d LEFT JOIN tank.telegram_messages m USING (decision_id)
WHERE (@since::timestamptz IS NULL OR d.created_at >= @since) AND (@until::timestamptz IS NULL OR d.created_at < @until)
	AND (@event = '' OR d.event_id = @event) AND (@sent::boolean IS NULL OR d.send = @sent)
	AND (@after_id = '' OR (d.created_at, d.decision_id COLLATE "C") > (@after_at::timestamptz, @after_id))
ORDER BY d.created_at, d.decision_id COLLATE "C" LIMIT @most`

type Cursor struct {
	At         time.Time
	DecisionID string
}

type Page struct {
	Since, Until *time.Time
	EventID      string
	Sent         *bool
	Limit        int
	After        Cursor
}

type Listed struct {
	Decisions  []Decision `json:"decisions"`
	Pagination Pagination `json:"pagination"`
}

type Pagination struct {
	Limit     int     `json:"limit"`
	Returned  int     `json:"returned"`
	HasMore   bool    `json:"has_more"`
	NextAfter *Cursor `json:"next_after"`
}

type Decision struct {
	DecisionID    string    `json:"decision_id"`
	EventID       string    `json:"event_id"`
	SessionID     string    `json:"session_id"`
	NewsKey       string    `json:"news_key"`
	ItemID        *string   `json:"item_id"`
	MilestoneID   *string   `json:"milestone_id"`
	Send          bool      `json:"send"`
	Text          *string   `json:"text"`
	SourceURL     *string   `json:"source_url"`
	Reason        string    `json:"reason"`
	Model         string    `json:"model"`
	PromptVersion string    `json:"prompt_version"`
	Build         string    `json:"build"`
	CreatedAt     string    `json:"created_at"`
	Delivery      *Delivery `json:"delivery"`
}

type Delivery struct {
	Status    rows.TelegramStatus `json:"status"`
	Attempts  int16               `json:"attempts"`
	Error     *string             `json:"error"`
	MessageID *int64              `json:"message_id"`
	SentAt    *string             `json:"sent_at"`
}

type decisionRow struct {
	rows.Decision
	Delivery  *rows.TelegramStatus
	Attempts  *int16
	Error     *string
	MessageID *int64
	SentAt    *time.Time
}

func (c Cursor) MarshalJSON() ([]byte, error) {
	return json.Marshal([]string{timeprec.ISO(c.At), c.DecisionID})
}

func ParseCursor(text string) (Cursor, error) {
	wrong := usage("expects next_after of the previous page: a JSON [time, decision_id] pair")
	var pair []string
	if err := json.Unmarshal([]byte(text), &pair); err != nil || len(pair) != 2 || pair[1] == "" {
		return Cursor{}, wrong
	}
	at, err := timeprec.ParseTime(pair[0])
	if err != nil {
		return Cursor{}, wrong
	}
	return Cursor{At: at, DecisionID: pair[1]}, nil
}

func (s *Service) List(ctx context.Context, page Page) (Listed, error) {
	if page.Limit < 1 || page.Limit > MostDecisions {
		return Listed{}, fault.Value("limit must be 1..%d", MostDecisions)
	}
	found, err := store.Collect[decisionRow](ctx, s.store, decisionsSQL, pgx.NamedArgs{
		"since": page.Since, "until": page.Until, "event": page.EventID, "sent": page.Sent,
		"after_at": page.After.At, "after_id": page.After.DecisionID, "most": page.Limit + 1,
	})
	if err != nil {
		return Listed{}, err
	}
	listed := Listed{Pagination: Pagination{Limit: page.Limit, HasMore: len(found) > page.Limit}}
	if listed.Pagination.HasMore {
		found = found[:page.Limit]
		last := found[page.Limit-1]
		listed.Pagination.NextAfter = &Cursor{At: last.CreatedAt, DecisionID: last.DecisionID}
	}
	listed.Pagination.Returned = len(found)
	listed.Decisions = make([]Decision, len(found))
	for i, row := range found {
		listed.Decisions[i] = row.shown()
	}
	return listed, nil
}

func (r decisionRow) shown() Decision {
	shown := Decision{
		DecisionID: r.DecisionID, EventID: r.EventID, SessionID: r.SessionID, NewsKey: r.NewsKey, ItemID: r.ItemID,
		MilestoneID: r.MilestoneID, Send: r.Send, Text: r.Text, SourceURL: r.SourceURL, Reason: r.Reason, Model: r.Model,
		PromptVersion: r.PromptVersion, Build: r.Build, CreatedAt: timeprec.ISO(r.CreatedAt),
	}
	if r.Delivery == nil {
		return shown
	}
	shown.Delivery = &Delivery{Status: *r.Delivery, Attempts: *r.Attempts, Error: r.Error, MessageID: r.MessageID}
	if r.SentAt != nil {
		at := timeprec.ISO(*r.SentAt)
		shown.Delivery.SentAt = &at
	}
	return shown
}
