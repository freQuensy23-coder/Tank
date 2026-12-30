package contracts

import (
	"context"
	"encoding/json"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type ToolSchema struct {
	Name        string
	Description string
	Parameters  json.RawMessage
}

type ToolCall struct {
	Tool, SessionID, EventID, ItemID, MilestoneID, NewsKey, CallID string
	Trigger                                                        InputKind
	CalledAt                                                       time.Time
	Raw                                                            json.RawMessage
}

type LockMode int

const (
	NoLock LockMode = iota
	LockSession
	LockEvent
	LockPair
)

type Tool struct {
	Name    string
	Lock    LockMode
	Fit     bool
	Prepare func(ctx context.Context, call ToolCall, args record.Record) (any, error)
	Handle  func(ctx context.Context, tx store.Tx, call ToolCall, args record.Record, prepared any) (any, error)
}

type ToolSet interface {
	Tools() []Tool
}

type Refusal struct {
	Reason string
}

func (r *Refusal) Error() string     { return r.Reason }
func (r *Refusal) ErrorKind() string { return "Refusal" }

type ImageRef = rows.ImageRef

type ToolResult struct {
	Status   rows.ToolStatus
	Text     string
	Reason   string
	Images   []ImageRef
	EndsTurn bool
}

type Ended struct{ Value any }

type ResultWriter func(ctx context.Context, tx store.Tx, r ToolResult) error

type ToolDispatcher interface {
	Has(tool string) bool
	Dispatch(ctx context.Context, call ToolCall, write ResultWriter) (ToolResult, error)
}

type ToolContract interface {
	Schemas() ([]ToolSchema, error)
	Arguments(ctx context.Context, q store.Querier, call ToolCall) (record.Record, error)
	Result(tool string, value any) (string, error)
	Project(value any) any
}

type Identity interface {
	ResolveEntity(name, entityID, context string) string
	ResolveToken(value any, context string) any
	ResolveTokens(values []any, context string) []any
	NameIdentities(name string) []string
	RegistryKeyFor(kind, value string) (string, bool)
}

type TokenSheets interface {
	Current(ctx context.Context, q store.Querier, tokenID string) (*rows.Sheet, error)
	Revisions(ctx context.Context, q store.Querier) (map[string]int32, error)
	Files(ctx context.Context, q store.Querier, revisions map[string]int32) (map[string]string, error)
	Import(ctx context.Context, tokenID, markdown string, now time.Time) (*rows.Sheet, error)
	Propose(ctx context.Context, tx store.Tx, call ToolCall, args record.Record) (record.Record, error)
	Decide(ctx context.Context, sheetID int64, chatID, messageID, userID int64) (text string, applied bool, err error)
	DiffPNG(ctx context.Context, tokenID, before, after string) ([]byte, error)
}

type SearchAttempt struct {
	Number  int
	Credits *int
	Status  int
	Error   string
	Took    time.Duration
}

type SearchResult struct {
	Title, URL, Description string
}

type SearchError struct {
	Code, Category, Text string
	Attempts             int
	CanRetry             bool
	NotBefore            time.Duration
}

func (e *SearchError) Error() string     { return e.Text }
func (e *SearchError) ErrorKind() string { return "SearchError" }

type Searcher interface {
	Search(ctx context.Context, query string, onAttempt func(ctx context.Context, a SearchAttempt)) ([]SearchResult, error)
}

type Page struct {
	URL, FinalURL string
	Status        int
	ContentType   string
	Body          []byte
	Text, Title   string
	FetchedAt     time.Time
	Truncated     bool
}

type PageFetcher interface {
	Fetch(ctx context.Context, url string, limit time.Duration) (Page, error)
}
