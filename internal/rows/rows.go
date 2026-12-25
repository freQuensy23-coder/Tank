package rows

import (
	"encoding/json"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type Feed struct {
	SourceID, Feed string
	Cursor         json.RawMessage
	ReportedErrors map[string]string
	LastPollAt     *time.Time
	NotBefore      *time.Time
	FastUntil      *time.Time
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
	SessionID                    *string
}

type Route struct {
	Decision   string             `json:"decision,omitempty"`
	Basis      string             `json:"basis,omitempty"`
	EventID    string             `json:"event_id,omitempty"`
	Candidates []string           `json:"candidates,omitempty"`
	Scores     map[string]float64 `json:"scores,omitempty"`
	Reanalysis int                `json:"reanalysis,omitempty"`
}

type Event struct {
	EventID, Statement         string
	TokenIDs                   []string
	Entities                   []Entity
	Lifecycle                  Lifecycle
	MergedInto                 *string
	Stage                      string
	StageVerified              bool
	NegativeMarker             *string
	Certainty                  string
	CertaintyReason, Freshness *string
	EventTime                  *time.Time
	PublicAt                   *time.Time
	PublicPrecision            *Precision
	KnownAt, LastNewsAt        time.Time
	Class                      *EventClass
	MajorAt                    *time.Time
	Assessment                 *Assessment
	Beneficiaries              *Beneficiaries
	Reviews                    []Review
}

type Entity struct {
	EntityID string `json:"entity_id"`
	Name     string `json:"name,omitempty"`
	Role     string `json:"role"`
}

type Assessment struct {
	Dims          record.Record   `json:"dims"`
	ClassReasons  []string        `json:"class_reasons"`
	Magnitude     record.Record   `json:"magnitude_basis"`
	Horizon       record.Record   `json:"horizon"`
	CaptureChains []record.Record `json:"capture_chains"`
	AssessedAt    string          `json:"assessed_at"`
	AddedTokenIDs []string        `json:"added_token_ids"`
}

type Beneficiaries struct {
	MappedAt                  string           `json:"mapped_at"`
	Layers                    map[string]Layer `json:"layers"`
	AnalysisSet               []string         `json:"analysis_set"`
	NoCredibleSecondaryReason *string          `json:"no_credible_secondary_reason"`
	LeastRepriced             *LeastRepriced   `json:"least_repriced"`
	Edges                     []record.Record  `json:"edges"`
	AddedTokenIDs             []string         `json:"added_token_ids"`
}

type Layer struct {
	Status string   `json:"status"`
	Edges  []string `json:"edges"`
	Note   *string  `json:"note"`
}

type LeastRepriced struct {
	EdgeID *string `json:"edge_id"`
	Reason string  `json:"reason"`
}

type Review struct {
	Label      string  `json:"label"`
	Reason     *string `json:"reason"`
	At         string  `json:"at"`
	MissReason *string `json:"miss_reason"`
	Notes      string  `json:"notes"`
	Reviewer   string  `json:"reviewer"`
}

type Reading struct {
	ReadingID, EventID, ItemID string
	Link                       EvidenceLink
	PublicAt                   *time.Time
	PublicPrecision            *Precision
	PublicBasis                *string
	Freshness, StageAfter      *string
	Facts                      []Fact
	Contradictions             []Contradiction
	CreatedAt                  time.Time
}

type Fact struct {
	ID                  string              `json:"fact_id"`
	Type                string              `json:"type"`
	Quote               string              `json:"quote"`
	Subject             string              `json:"subject"`
	Predicate           string              `json:"predicate"`
	Object              string              `json:"object"`
	State               *string             `json:"state_claim"`
	Directionality      string              `json:"directionality"`
	EvidenceClass       string              `json:"evidence_class"`
	Verified            bool                `json:"verified"`
	VerificationMissing *string             `json:"verification_missing"`
	Evidence            []Citation          `json:"evidence"`
	Supersedes          []string            `json:"supersedes"`
	ApprovalDependency  *ApprovalDependency `json:"approval_dependency"`
	MilestoneID         *string             `json:"milestone_id"`
}

type Citation struct {
	ItemID string `json:"item_id"`
	Quote  string `json:"quote"`
	URL    string `json:"url,omitempty"`
}

type ApprovalDependency struct {
	Scope    string   `json:"scope"`
	TokenIDs []string `json:"token_ids"`
	ClaimIDs []string `json:"claim_ids"`
}

type Contradiction struct {
	Severity string   `json:"severity"`
	TokenID  *string  `json:"token_id"`
	Text     string   `json:"text"`
	FactIDs  []string `json:"fact_ids"`
}

type Analysis struct {
	AnalysisID, EventID, TokenID string
	Cutoff, CreatedAt            time.Time
	MoveClass, DataConfidence    *string
	Truth                        record.Record
	Action                       *string
	Decision                     record.Record
	DecidedAt                    *time.Time
	Build                        string
}

type Card struct {
	EventID              string
	Version              int32
	Kind                 CardKind
	Class                EventClass
	TokenIDs             []string
	Body                 CardBody
	AnalysisIDs          []string
	Evidence             record.Record
	Immediate            bool
	SessionID            *string
	Model, PromptVersion *string
	Build                string
	CreatedAt            time.Time
	Reviews              []Review
}

type CardBody struct {
	Text        string          `json:"text"`
	RichMessage json.RawMessage `json:"rich_message"`
	Source      *CardLink       `json:"source,omitempty"`
}

type CardLink struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

type Call struct {
	CallID, EventID, TokenID      string
	CardVersion                   int32
	OpenedAt                      time.Time
	EntryPrice, InvalidationPrice *pydec.Dec
	ClosedAt                      *time.Time
	ClosedBy                      *string
}

type Watch struct {
	WatchID, EventID    string
	TokenID             *string
	Kind                WatchKind
	Origin              string
	Role                *string
	Text                string
	Expr                record.Record
	SourceID            *string
	DueAt               *time.Time
	ExpiresAt           time.Time
	Status              WatchStatus
	NeedsClear          bool
	FiredAt, ConsumedAt *time.Time
	CreatedAt           time.Time
	EveryMin            *int32
}

type Session struct {
	SessionID               string
	EventID                 *string
	Status                  SessionStatus
	StatusReason            *string
	OpenedAt, LastInputAt   time.Time
	ClosedAt, TurnStartedAt *time.Time
	TurnAttempts            int16
	NextTurnAt              *time.Time
	RemindersSent           int16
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
	FactIDs         []string
	CreatedAt       time.Time
	DecidedAt       *time.Time
	DecidedBy       *int64
}

type Target struct {
	EventID, TokenID   string
	Priority           int16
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
	ID                 int64
	Direction          Direction
	Kind               TelegramKind
	DedupKey           string
	ChatID             int64
	MessageID, ReplyTo *int64
	EventID            *string
	CardVersion        *int32
	ItemID, SessionID  *string
	SheetID            *int64
	Content            json.RawMessage
	Status             TelegramStatus
	WantedRev, SentRev int32
	Attempts           int16
	NextAttemptAt      time.Time
	Error              *string
	CreatedAt          time.Time
	SentAt             *time.Time
}
