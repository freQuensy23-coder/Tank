package contracts

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

type InputKind string

const (
	NewItem      InputKind = "NEW_ITEM"
	ItemAdded    InputKind = "ITEM_ADDED"
	Milestone    InputKind = "MILESTONE"
	UserQuestion InputKind = "USER_QUESTION"
	Continue     InputKind = "CONTINUE"
)

const (
	WhyInterrupted = "INTERRUPTED"
	WhyNoDecision  = "NO_DECISION"
	WhyTimeLimit   = "TIME_LIMIT"
)

func News(kind InputKind) bool {
	return kind == NewItem || kind == ItemAdded || kind == Milestone || kind == Continue
}

type Address struct {
	EventID, SessionID string
	Question           bool
}

type Input struct {
	To       Address
	Kind     InputKind
	Key      string
	Priority int16
	Payload  json.RawMessage
}

type Posted struct {
	SessionID string
	Duplicate bool
}

type PostRefused struct {
	Text string
}

func (e *PostRefused) Error() string     { return e.Text }
func (e *PostRefused) ErrorKind() string { return "PostRefused" }

type Sessions interface {
	Post(ctx context.Context, tx store.Tx, in Input) (Posted, error)
	PostItem(ctx context.Context, tx store.Tx, eventID string, item rows.Item, kind InputKind) (Posted, error)
	HandOver(ctx context.Context, tx store.Tx, itemID, fromEventID, toEventID string, whole bool) error
	EnsureOpen(ctx context.Context, tx store.Tx, eventID string) (sessionID string, err error)
	Session(ctx context.Context, q store.Querier, sessionID string) (*rows.Session, error)
	Folder(sessionID string) string
	Wake()
	Running() int
	Steps() []workloop.Step
	Run(ctx context.Context) error
	Drain(ctx context.Context) error
}

type Answers interface {
	Record(ctx context.Context, tx store.Tx, question int64, text string, ok bool) error
	Message(ctx context.Context, question int64) (string, error)
	Attachments(ctx context.Context, question int64) ([]Attachment, error)
}

type Attachment struct {
	Filename, MIME, Path string
	Size                 int64
	Unavailable          bool
}

type FileResult struct {
	State     string
	MessageID int64
	Filename  string
	Bytes     int64
	Duplicate bool
}

type Files interface {
	Send(ctx context.Context, sessionID, callID, filename string, content []byte, caption string) (FileResult, error)
}

func KeyItem(itemID string, analysis int) string {
	if analysis > 0 {
		return "item:" + itemID + ":" + strconv.Itoa(analysis)
	}
	return "item:" + itemID
}
func KeyMilestone(milestoneID string) string { return "milestone:" + milestoneID }
func KeyQuestion(telegramID int64) string    { return "telegram:" + strconv.FormatInt(telegramID, 10) }
func KeyContinue(endedInput int64) string    { return "continue:" + strconv.FormatInt(endedInput, 10) }
