package rows

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type InputContent struct {
	Payload json.RawMessage `json:"payload"`
	Text    *string         `json:"text,omitempty"`
}

type ItemPayload struct {
	Kind              string `json:"kind"`
	ItemID            string `json:"item_id"`
	EventID           string `json:"event_id,omitempty"`
	ReanalysisAttempt int    `json:"reanalysis_attempt,omitempty"`
}

type MergePayload struct {
	Kind            string   `json:"kind"`
	EventID         string   `json:"event_id"`
	AbsorbedEventID string   `json:"absorbed_event_id"`
	ItemIDs         []string `json:"item_ids"`
	ReadingIDs      []string `json:"reading_ids"`
}

type ConditionPayload struct {
	Kind           string        `json:"kind"`
	EventID        string        `json:"event_id"`
	WatchID        string        `json:"watch_id"`
	TokenID        *string       `json:"token_id"`
	Condition      record.Record `json:"condition,omitempty"`
	ReviewAt       string        `json:"review_at,omitempty"`
	ReviewQuestion string        `json:"review_question,omitempty"`
}

type MilestonePayload struct {
	Kind                 string          `json:"kind"`
	EventID              string          `json:"event_id"`
	WatchID              string          `json:"watch_id"`
	Milestone            string          `json:"milestone"`
	DueAt                string          `json:"due_at,omitempty"`
	SourceID             string          `json:"source_id,omitempty"`
	Outcome              *string         `json:"outcome"`
	Quotes               []string        `json:"quotes"`
	Evidence             []record.Record `json:"evidence"`
	VerificationRequired bool            `json:"verification_required"`
	Instruction          string          `json:"instruction"`
}

type QuestionPayload struct {
	Kind       string `json:"kind"`
	SessionID  string `json:"session_id"`
	QuestionID int64  `json:"question_id"`
}

type ResearchPayload struct {
	Kind       string `json:"kind"`
	EventID    string `json:"event_id"`
	CardKind   string `json:"card_kind"`
	CardSentAt string `json:"card_sent_at"`
	Resumed    bool   `json:"resumed,omitempty"`

	Final         bool    `json:"final,omitempty"`
	TurnMinutes   float64 `json:"turn_minutes,omitempty"`
	SpentMinutes  float64 `json:"spent_minutes,omitempty"`
	Interruptions int     `json:"interruptions,omitempty"`
	Undisturbed   bool    `json:"undisturbed,omitempty"`
}

type WakePayload struct {
	Kind         string `json:"kind"`
	EventID      string `json:"event_id"`
	WatchID      string `json:"watch_id"`
	Question     string `json:"question"`
	EveryMinutes int32  `json:"every_minutes"`
	TickAt       string `json:"tick_at"`
	EndsAt       string `json:"ends_at"`
}

type ReminderPayload struct {
	Kind          string `json:"kind"`
	SessionID     string `json:"session_id"`
	ItemID        string `json:"item_id"`
	EventID       string `json:"event_id,omitempty"`
	RemindedKind  string `json:"reminded_kind"`
	Missing       string `json:"missing,omitempty"`
	Attempt       int    `json:"attempt"`
	Reminder      int    `json:"reminder"`
	ReminderLimit int    `json:"reminder_limit"`
	TurnSeq       int32  `json:"turn_seq"`
}

type ImageRef struct {
	Path string `json:"path"`
}

type ToolResultContent struct {
	Text   string     `json:"text"`
	Reason string     `json:"reason,omitempty"`
	Images []ImageRef `json:"images,omitempty"`
}

type SummaryContent struct {
	Text string `json:"text"`
}

type CardEvidence struct {
	Event              record.Record           `json:"event"`
	Facts              []Fact                  `json:"facts"`
	Contradictions     []Contradiction         `json:"contradictions"`
	Assessment         *Assessment             `json:"assessment"`
	Beneficiaries      *Beneficiaries          `json:"beneficiaries"`
	Shown              []record.Record         `json:"shown"`
	Decisions          map[string]CardDecision `json:"decisions"`
	Inputs             record.Record           `json:"inputs"`
	Labels             record.Record           `json:"labels"`
	MilestoneWatchIDs  []string                `json:"milestone_watch_ids"`
	ExpiredCallIDs     []string                `json:"expired_call_ids"`
	TerminalCorrection bool                    `json:"terminal_correction"`
	Gate               record.Record           `json:"gate"`
}

type CardDecision struct {
	AnalysisID        string        `json:"analysis_id"`
	Action            string        `json:"action"`
	EntryPrice        *pydec.Dec    `json:"entry_price"`
	InvalidationPrice *pydec.Dec    `json:"invalidation_price"`
	TrackingEnded     bool          `json:"tracking_ended"`
	Actionable        bool          `json:"actionable"`
	Decision          record.Record `json:"decision"`
}

type AnswerContent struct {
	Text     string          `json:"text"`
	Entities json.RawMessage `json:"entities,omitempty"`
	Question int64           `json:"question"`
	Part     int             `json:"part"`
	Parts    int             `json:"parts"`
	Class    EventClass      `json:"class,omitempty"`
}

type FileContent struct {
	Path     string `json:"path"`
	Filename string `json:"filename"`
	MIME     string `json:"mime"`
	Bytes    int64  `json:"bytes"`
	SHA256   string `json:"sha256"`
	Caption  string `json:"caption,omitempty"`
}

type NoticeContent struct {
	Text        string     `json:"text"`
	ParseMode   string     `json:"parse_mode,omitempty"`
	Document    *string    `json:"document,omitempty"`
	Filename    string     `json:"filename,omitempty"`
	Reasons     []string   `json:"reasons,omitempty"`
	RecoveredAt *time.Time `json:"recovered_at,omitempty"`
}

type SheetProposalContent struct {
	Caption string `json:"caption"`
}

type QuestionContent struct {
	Message json.RawMessage `json:"message"`
	Files   []QuestionFile  `json:"files,omitempty"`
}

type QuestionFile struct {
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id"`
	Filename     string `json:"filename"`
	MIME         string `json:"mime"`
	Size         int64  `json:"size"`
	Path         string `json:"path,omitempty"`
}

func TelegramKeyCard(eventID string, version int32) string {
	return "card:" + eventID + ":" + strconv.FormatInt(int64(version), 10)
}
func TelegramKeyAnswer(questionID int64, part int) string {
	return "answer:" + strconv.FormatInt(questionID, 10) + ":" + strconv.Itoa(part)
}
func TelegramKeyFinding(sessionID, callID string, part int) string {
	return "finding:" + sessionID + ":" + callID + ":" + strconv.Itoa(part)
}
func TelegramKeyReport(eventID string, part int) string {
	return "report:" + eventID + ":" + strconv.Itoa(part)
}
func TelegramKeyFullReport(eventID string) string     { return "report-full:" + eventID }
func TelegramKeyFile(sessionID, callID string) string { return "file:" + sessionID + ":" + callID }
func TelegramKeySheet(sheetID int64) string           { return "sheet:" + strconv.FormatInt(sheetID, 10) }
func TelegramKeyIncoming(chatID, messageID int64) string {
	return "in:" + strconv.FormatInt(chatID, 10) + ":" + strconv.FormatInt(messageID, 10)
}
func TelegramKeyStall(at time.Time) string { return "stall:" + at.UTC().Format("20060102T1504") }
func TelegramKeyHeartbeat(day time.Time) string {
	return "heartbeat:" + day.UTC().Format(time.DateOnly)
}
func TelegramKeyTurnFailed(messageID int64) string {
	return "turn-failed:" + strconv.FormatInt(messageID, 10)
}
func TelegramKeyDeliveryFailed(messageRow int64) string {
	return "delivery-failed:" + strconv.FormatInt(messageRow, 10)
}

const (
	QuestionPriority   int16 = 0
	BackgroundPriority int16 = 3
	WakePriority             = BackgroundPriority
	ResearchPriority         = BackgroundPriority + 1
)
