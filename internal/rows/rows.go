package rows

import (
	"encoding/json"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

type Feed struct {
	SourceID, Feed string
	Cursor         json.RawMessage
	ReportedErrors map[string]string
	LastPollAt     *time.Time
	NotBefore      *time.Time
	LastOkAt       *time.Time
	LastError      *string
	RecentReads    []bool
}

type Item struct {
	ItemID, SourceID, ExternalID string
	Feed, URL, Title, Body       *string
	ContentHash                  *string
	Meta                         record.Record
	PublishedAt                  *time.Time
	PublishedPrecision           *Precision
	ObservedAt                   time.Time
	Status                       ItemStatus
	Outcome, DuplicateOf         *string
	Priority, Attempts           int16
	NextAttemptAt                time.Time
	Relevance                    *float64
	Route                        *Route
	ScoringCalls                 int16
	ScoringTokensIn              int32
	ScoringTokensOut             int32
	ScoredAt                     *time.Time
	SessionID, EventID           *string
}

type Route struct {
	Decision   string             `json:"decision,omitempty"`
	Basis      string             `json:"basis,omitempty"`
	EventID    string             `json:"event_id,omitempty"`
	Candidates []string           `json:"candidates,omitempty"`
	Scores     map[string]float64 `json:"scores,omitempty"`
	Reanalysis int                `json:"reanalysis,omitempty"`
	HandedFrom string             `json:"handed_from,omitempty"`
}

type Event struct {
	EventID, Statement  string
	TokenIDs            []string
	Entities            []Entity
	Lifecycle           Lifecycle
	MergedInto          *string
	KnownAt, LastNewsAt time.Time
}

type Entity struct {
	EntityID string `json:"entity_id"`
	Name     string `json:"name,omitempty"`
	Role     string `json:"role"`
}

type Analysis struct {
	AnalysisID, EventID, TokenID string
	Cutoff, CreatedAt            time.Time
	MoveClass, DataConfidence    *string
	Truth                        record.Record
	Build                        string
}

type Decision struct {
	DecisionID, EventID, SessionID, NewsKey string
	ItemID, MilestoneID                     *string
	Send                                    bool
	Text, SourceURL                         *string
	Reason                                  string
	Model, PromptVersion, Build             string
	CreatedAt                               time.Time
}

type Milestone struct {
	MilestoneID, EventID, Text string
	SourceID, TokenID          *string
	MovePercent                *float64
	DueAt                      time.Time
	Status                     MilestoneStatus
	FiredAt                    *time.Time
	CreatedAt                  time.Time
}

type Session struct {
	SessionID, EventID      string
	Status                  SessionStatus
	StatusReason            *string
	OpenedAt, LastInputAt   time.Time
	ClosedAt, TurnStartedAt *time.Time
	TurnAttempts            int16
	NextTurnAt              *time.Time
	SheetRevisions          map[string]int32
	SandboxSpec             *string
	Model, PromptVersion    string
}

type Message struct {
	ID                  int64
	SessionID           string
	Seq                 *int32
	Kind                MessageKind
	DedupKey            *string
	Priority            int16
	CallID, Tool        *string
	ToolStatus          *ToolStatus
	Content             json.RawMessage
	ReplacesTo          *int32
	TokensIn, TokensOut *int32
	CreatedAt           time.Time
}

type Sheet struct {
	SheetID         int64
	TokenID         string
	Revision        *int32
	BaseRevision    int32
	Status          SheetStatus
	Markdown        string
	Reason, EventID *string
	EvidenceURLs    []string
	CreatedAt       time.Time
	DecidedAt       *time.Time
	DecidedBy       *int64
}

type Target struct {
	EventID, TokenID   string
	ActiveFrom         time.Time
	ExpiresAt          *time.Time
	Anchor             time.Time
	BackfillStatus     BackfillStatus
	BackfillReason     *string
	BackfillFinishedAt *time.Time
}

type SupplyObs struct {
	TokenID string
	Kind    SupplyKind
	Chain   string
	TS      time.Time
	Reason  *string
	Payload record.Record
}

type TelegramMessage struct {
	ID                  int64
	Direction           Direction
	Kind                TelegramKind
	DedupKey            string
	ChatID              int64
	MessageID, ReplyTo  *int64
	EventID, DecisionID *string
	ItemID, SessionID   *string
	SheetID             *int64
	Content             json.RawMessage
	Status              TelegramStatus
	WantedRev, SentRev  int32
	Attempts            int16
	NextAttemptAt       time.Time
	Error               *string
	CreatedAt           time.Time
	SentAt              *time.Time
}
