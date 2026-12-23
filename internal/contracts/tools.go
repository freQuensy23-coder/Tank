package contracts

import (
	"context"
	"encoding/json"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type Role string

const (
	Analyst Role = "analyst"
	Scout   Role = "scout"
	System  Role = "system"
)

type ToolCall struct {
	Tool          string
	SessionID     string
	EventID       string
	ItemID        string
	ProposalID    string
	CallID        string
	Role          Role
	TriggerKind   string
	TriggerItemID string
	CalledAt      time.Time
	Provenance    record.Record
	Prepared      any
}

type ToolMode int

const (
	ToolRead ToolMode = iota
	ToolWrite
	ToolSlow
)

type ToolHandler func(ctx context.Context, db store.DB, call ToolCall, args record.Record) (any, error)

type ToolPreparer func(ctx context.Context, call ToolCall, args record.Record) (any, error)

type LockPlanner func(ctx context.Context, call ToolCall, args record.Record) ([]string, error)

type Tool struct {
	Name        string
	Mode        ToolMode
	SessionLock bool
	EventLock   bool
	FitResult   bool
	ExtraLocks  LockPlanner
	Prepare     ToolPreparer
	Handler     ToolHandler
}

type ToolSet interface {
	Tools() []Tool
}

type ToolDispatcher interface {
	Mode(tool string) (ToolMode, bool)
	SessionLocked(tool string) bool
	Prepare(ctx context.Context, call ToolCall, args record.Record) (any, error)
	Dispatch(ctx context.Context, db store.DB, call ToolCall, args record.Record) (any, error)
}

type ToolSchema struct {
	Name        string
	Description string
	Parameters  json.RawMessage
}

type ToolContract interface {
	Schemas(role Role) ([]ToolSchema, error)
	Arguments(ctx context.Context, db store.DB, session record.Record, call ToolCall, raw json.RawMessage) (record.Record, error)
	Result(ctx context.Context, db store.DB, session record.Record, tool string, result any) (any, error)
	Project(ctx context.Context, db store.DB, session record.Record, value any) (any, error)
	Skeleton(role Role, tool string, fixed record.Record) (any, error)
}

type Identity interface {
	ResolveEntity(name, entityID, context string) string
	ResolveToken(value any, context string) any
	ResolveTokens(values []any, context string) []any
	NameIdentities(name string) []string
	RegistryKeyFor(kind, value string) (string, bool)
}

type CapturedResult struct {
	Status  string
	Result  any
	IsError bool
}

type ReferenceClock interface {
	KnownAt(item record.Record) (timeprec.Timestamp, error)
	Provenance(item record.Record) (record.Record, error)
	ItemIDs() []string
}

type SearchAttempt struct {
	Number  int
	Credits *int
	Status  int
	Error   string
	Took    time.Duration
}

type SearchResult struct {
	Title       string
	URL         string
	Description string
}

type SearchError struct {
	Code      string
	Category  string
	Text      string
	Attempts  int
	CanRetry  bool
	NotBefore time.Duration
}

func (e *SearchError) Error() string     { return e.Text }
func (e *SearchError) ErrorKind() string { return "SearchError" }

type Searcher interface {
	Search(ctx context.Context, query string, onAttempt func(ctx context.Context, a SearchAttempt) error) ([]SearchResult, error)
}

type Page struct {
	URL         string
	FinalURL    string
	Status      int
	ContentType string
	Body        []byte
	Text        string
	Title       string
	FetchedAt   time.Time
	Truncated   bool
}

type PageFetcher interface {
	Fetch(ctx context.Context, url string, limit time.Duration) (Page, error)
}

type TokenContexts interface {
	Read(ctx context.Context, db store.DB, tokenID string) (record.Record, error)
	Snapshot(ctx context.Context, db store.DB) (map[string]string, error)
	Import(ctx context.Context, tokenID, markdown string) (record.Record, error)
	Propose(ctx context.Context, db store.DB, call ToolCall, args record.Record) (record.Record, error)
	Decide(ctx context.Context, proposalID, action, chatID, messageID, userID string) (record.Record, error)
	DiffPNG(ctx context.Context, tokenID, before, after string) ([]byte, error)
}
