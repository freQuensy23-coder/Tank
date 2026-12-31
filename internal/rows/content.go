package rows

import (
	"encoding/json"
	"strconv"
	"time"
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

type MilestonePayload struct {
	Kind        string   `json:"kind"`
	EventID     string   `json:"event_id"`
	MilestoneID string   `json:"milestone_id"`
	Text        string   `json:"text"`
	DueAt       string   `json:"due_at"`
	SourceID    string   `json:"source_id,omitempty"`
	TokenID     string   `json:"token_id,omitempty"`
	Moved       *float64 `json:"moved_percent,omitempty"`
}

type ContinuePayload struct {
	Kind         string   `json:"kind"`
	Why          string   `json:"why"`
	NewsKind     string   `json:"news_kind"`
	NewsKey      string   `json:"news_key"`
	ItemID       string   `json:"item_id,omitempty"`
	MilestoneID  string   `json:"milestone_id,omitempty"`
	Moved        *float64 `json:"moved_percent,omitempty"`
	SpentSeconds float64  `json:"spent_seconds"`
	Used         []string `json:"used,omitempty"`
}

type QuestionPayload struct {
	Kind       string `json:"kind"`
	SessionID  string `json:"session_id"`
	QuestionID int64  `json:"question_id"`
}

type ImageRef struct {
	Path string `json:"path"`
}

type ToolResultContent struct {
	Text     string     `json:"text"`
	Reason   string     `json:"reason,omitempty"`
	Images   []ImageRef `json:"images,omitempty"`
	EndsTurn bool       `json:"ends_turn,omitempty"`
}

type SummaryContent struct {
	Text string `json:"text"`
}

type AnswerContent struct {
	Text     string          `json:"text"`
	Entities json.RawMessage `json:"entities,omitempty"`
	Question int64           `json:"question"`
	Part     int             `json:"part"`
	Parts    int             `json:"parts"`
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

func TelegramKeyAlert(decisionID string) string { return "alert:" + decisionID }
func TelegramKeyAnswer(questionID int64, part int) string {
	return "answer:" + strconv.FormatInt(questionID, 10) + ":" + strconv.Itoa(part)
}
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
	QuestionPriority int16 = 0
	ContinuePriority int16 = 1
	NewsPriority     int16 = 2
)
