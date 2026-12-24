package contracts

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type RawUpdate struct {
	ID                int64
	Message, Callback json.RawMessage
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
	ChatID              int64
	Text, ParseMode     string
	Entities            []MessageEntity
	ReplyTo             *int64
	AllowMissingReply   bool
	DisableNotification bool
}

type FileMessage struct {
	ChatID                int64
	Filename, ContentType string
	Content               []byte
	Caption, ParseMode    string
	ReplyTo               *int64
	AllowMissingReply     bool
	ReplyMarkup           json.RawMessage
}

type TelegramClient interface {
	Chat(ctx context.Context, name string) (int64, error)
	GetUpdates(ctx context.Context, offset int64, timeout time.Duration) ([]RawUpdate, error)
	GetMe(ctx context.Context) (int64, error)
	Member(ctx context.Context, chatID, userID int64) (status string, err error)
	SendText(ctx context.Context, m TextMessage) (TelegramReceipt, error)
	SendRich(ctx context.Context, chatID int64, rich json.RawMessage, replyTo *int64) (TelegramReceipt, error)
	EditText(ctx context.Context, chatID, messageID int64, html string) error
	SendDocument(ctx context.Context, m FileMessage) (TelegramReceipt, error)
	SendPhoto(ctx context.Context, m FileMessage) (TelegramReceipt, error)
	AnswerCallback(ctx context.Context, id, text string, alert bool) error
	ClearButtons(ctx context.Context, chatID, messageID int64) error
	Typing(ctx context.Context, chatID int64) error
	Download(ctx context.Context, fileID string, limit int64) ([]byte, error)
}

type TelegramAPIError struct {
	Method      string
	HTTPStatus  int
	Description string
	After       time.Duration
}

func (e *TelegramAPIError) Error() string {
	return "Telegram " + e.Method + " rejected (HTTP " + strconv.Itoa(e.HTTPStatus) + ")"
}
func (e *TelegramAPIError) ErrorKind() string         { return "RuntimeError" }
func (e *TelegramAPIError) RetryAfter() time.Duration { return e.After }

type TelegramTransportError struct {
	Kind    string
	NotSent bool
}

func (e *TelegramTransportError) Error() string     { return "Telegram transport failed: " + e.Kind }
func (e *TelegramTransportError) ErrorKind() string { return e.Kind }

type OutMessage struct {
	Kind                       rows.TelegramKind
	Key                        string
	ChatID                     int64
	ReplyTo                    *int64
	EventID, ItemID, SessionID string
	CardVersion                int32
	SheetID                    int64
	Content                    any
	NotBefore                  time.Time
}

type SendState struct {
	Status    rows.TelegramStatus
	MessageID int64
	Error     string
}

type Outbox interface {
	Enqueue(ctx context.Context, tx store.Tx, m OutMessage) (id int64, inserted bool, err error)
	SupersedeCards(ctx context.Context, tx store.Tx, eventID string, version int32) error
	Await(ctx context.Context, id int64) (SendState, error)
	Wake()
}

type OpsCards interface {
	Items(ctx context.Context, tx store.Tx, ids ...string) error
	Session(ctx context.Context, tx store.Tx, sessionID string) error
	Merged(ctx context.Context, tx store.Tx, survivorID string, sessionIDs ...string) error
	Event(ctx context.Context, tx store.Tx, eventID string) error
	Render(ctx context.Context, q store.Querier, itemID string, now time.Time) (html string, err error)
}

type Notices interface {
	EntryErrors(ctx context.Context, tx store.Tx, sourceID string, feedURL string, errs []EntryError, now time.Time) error
	DeliveryFailed(ctx context.Context, tx store.Tx, messageID int64, eventID string, version int32) error
	InputFailed(ctx context.Context, tx store.Tx, sessionID string, kind InputKind, class string) error
}
