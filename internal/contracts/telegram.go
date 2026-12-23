package contracts

import (
	"context"
	"encoding/json"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type RawUpdate struct {
	ID       int64
	Message  json.RawMessage
	Callback json.RawMessage
}

type TelegramReceipt struct {
	MessageID        int64
	Date             *int64
	ReplyToMessageID *int64
}

type MessageEntity struct {
	Type     string  `json:"type"`
	Offset   int     `json:"offset"`
	Length   int     `json:"length"`
	URL      *string `json:"url,omitempty"`
	Language *string `json:"language,omitempty"`
}

type TextMessage struct {
	ChatID              string
	Text                string
	ParseMode           string
	Entities            []MessageEntity
	ReplyTo             *int64
	AllowMissingReply   bool
	DisableNotification bool
}

type FileMessage struct {
	ChatID            string
	Filename          string
	ContentType       string
	Content           []byte
	Caption           string
	ParseMode         string
	ReplyTo           *int64
	AllowMissingReply bool
	ReplyMarkup       json.RawMessage
}

type ChatMember struct {
	Status   string
	IsMember bool
}

type TelegramClient interface {
	GetUpdates(ctx context.Context, offset int64, timeout time.Duration) ([]RawUpdate, error)
	GetMe(ctx context.Context) (int64, error)
	Member(ctx context.Context, chatID, userID string) (ChatMember, error)
	SendText(ctx context.Context, m TextMessage) (TelegramReceipt, error)
	SendRich(ctx context.Context, chatID string, rich json.RawMessage, replyTo *int64) (TelegramReceipt, error)
	EditText(ctx context.Context, chatID string, messageID int64, html string) error
	SendDocument(ctx context.Context, m FileMessage) (TelegramReceipt, error)
	SendPhoto(ctx context.Context, m FileMessage) (TelegramReceipt, error)
	AnswerCallback(ctx context.Context, id, text string, alert bool) error
	ClearButtons(ctx context.Context, chatID string, messageID int64) error
	Typing(ctx context.Context, chatID string) error
	Download(ctx context.Context, fileID string, limit int64) ([]byte, error)
}

type TelegramAPIError struct {
	Method      string
	HTTPStatus  int
	Description string
	Retry       time.Duration
}

func (e *TelegramAPIError) Error() string {
	return "Telegram " + e.Method + " rejected (HTTP " + itoa(e.HTTPStatus) + ")"
}

func (e *TelegramAPIError) ErrorKind() string { return "RuntimeError" }

func (e *TelegramAPIError) RetryAfter() time.Duration { return e.Retry }

type TelegramTransportError struct {
	Kind    string
	NotSent bool
}

func (e *TelegramTransportError) Error() string     { return "Telegram transport failed: " + e.Kind }
func (e *TelegramTransportError) ErrorKind() string { return e.Kind }

type Delivery interface {
	Deliver(ctx context.Context, payload record.Record) error
	TerminalFailure(ctx context.Context, payload record.Record, reason string, attempt *int) error
}

type Inbox interface {
	Answer(ctx context.Context, payload record.Record) error
	AnswerFailed(ctx context.Context, payload record.Record, reason string) error
	Service
}

type AnswerRecorder interface {
	RecordAnswer(ctx context.Context, db store.DB, questionID string, text *string, status string) error
	ClosedReason(session record.Record) (status, text string, closed bool)
	QuestionMessage(question record.Record) string
	SendSessionFile(ctx context.Context, questionID, callID, filename string, content []byte, caption string) (record.Record, error)
}

type Progress struct {
	Stage   Stage
	Reason  string
	EventID *string
	Key     *string
	Details record.Record
}

type ProgressReporter interface {
	Item(ctx context.Context, db store.DB, itemID string, p Progress) error
	Event(ctx context.Context, db store.DB, eventID string, p Progress) error
	Tool(ctx context.Context, db store.DB, call ToolCall, args record.Record, result any) error
	Session(ctx context.Context, db store.DB, session record.Record) error
	JobFailure(ctx context.Context, db store.DB, job record.Record, reason string) error
	EntryErrors(ctx context.Context, source record.Record, feedURL string, errs []EntryError, seenAt string) (string, error)
}

type OpsCard struct {
	Code   string
	Status string
	HTML   string
}

type OpsCards interface {
	Render(ctx context.Context, db store.DB, itemID string, now time.Time) (card OpsCard, history []record.Record, found bool, err error)
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
