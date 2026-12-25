package contracts

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

type InputKind string

const (
	NewItem            InputKind = "NEW_ITEM"
	ItemAdded          InputKind = "ITEM_ADDED"
	ConditionFired     InputKind = "CONDITION_FIRED"
	Milestone          InputKind = "MILESTONE"
	CallExpired        InputKind = "CALL_EXPIRED"
	UserQuestion       InputKind = "USER_QUESTION"
	CompletionReminder InputKind = "COMPLETION_REMINDER"
	Research           InputKind = "RESEARCH"
	ScheduleWake       InputKind = "SCHEDULE_WAKE"
)

const (
	QuestionPriority   = rows.QuestionPriority
	BackgroundPriority = rows.BackgroundPriority
	WakePriority       = rows.WakePriority
	ResearchPriority   = rows.ResearchPriority
)

func Background(kind InputKind) bool { return kind == Research || kind == ScheduleWake }

type Address struct {
	NewSubject bool
	EventID    string
	SessionID  string
	Question   bool
}

type Input struct {
	To       Address
	Kind     InputKind
	Key      string
	Priority int16
	IfIdle   bool
	Payload  json.RawMessage
}

type Posted struct {
	SessionID string
	Duplicate bool
	Skipped   bool
}

type PostRefused struct {
	Text string
}

func (e *PostRefused) Error() string     { return e.Text }
func (e *PostRefused) ErrorKind() string { return "PostRefused" }

type Sessions interface {
	Post(ctx context.Context, tx store.Tx, in Input) (Posted, error)
	PostItem(ctx context.Context, tx store.Tx, to Address, item rows.Item, kind InputKind, priority int16) (Posted, error)
	EnsureOpen(ctx context.Context, tx store.Tx, eventID string) (sessionID string, err error)
	Merge(ctx context.Context, tx store.Tx, survivorID, absorbedID string, readings []string) error
	BindEvent(ctx context.Context, tx store.Tx, sessionID, eventID string) error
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
	Finding(ctx context.Context, tx store.Tx, call ToolCall, text string) (parts int, err error)
	Report(ctx context.Context, tx store.Tx, call ToolCall, report record.Record) (parts int, err error)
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
func KeyWatch(watchID string) string         { return "watch:" + watchID }
func KeyWatchMissed(watchID string) string   { return "watch:" + watchID + ":missed" }
func KeyMerge(absorbedEventID string) string { return "merge:" + absorbedEventID }
func KeyQuestion(telegramID int64) string    { return "telegram:" + strconv.FormatInt(telegramID, 10) }
func KeyCallExpired(callID string) string    { return "call-expired:" + callID }
func KeyReminder(n int) string               { return "reminder:" + strconv.Itoa(n) }
func KeyResearch(eventID string) string      { return "research:" + eventID }
func KeyResearchResumed(eventID string, interruptedSeq int32) string {
	return KeyResearch(eventID) + ":" + strconv.Itoa(int(interruptedSeq))
}
func KeyScheduleWakes(watchID string) string { return "wake:" + watchID + ":" }
func KeyScheduleWake(watchID string, tick time.Time) string {
	return KeyScheduleWakes(watchID) + tick.UTC().Format("20060102T1504")
}
