package contracts

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type PromptBundle struct {
	System  string
	Tools   []ToolSchema
	Version string
}

type Prompts interface {
	Build(ctx context.Context) (PromptBundle, error)
	Message(ctx context.Context, q store.Querier, s rows.Session, kind InputKind, payload json.RawMessage) (string, error)
}

type Turn struct {
	Session                      rows.Session
	Input                        rows.Message
	Kind                         InputKind
	ItemID, MilestoneID, NewsKey string
	Prompt                       PromptBundle
	Box                          Box
	Notice                       string
	Effort                       string
}

type TurnFailure struct {
	EventType, Reason, Type, FinishReason string

	Unavailable bool
	Lost        time.Duration
}

func (f *TurnFailure) Error() string     { return f.Reason }
func (f *TurnFailure) ErrorKind() string { return "TurnFailure" }

type TurnRunner interface {
	Run(ctx context.Context, turn Turn) (text string, err error)
}

type ExecResult struct {
	Output   string
	ExitCode int
	TimedOut bool
}

type SessionFiles struct {
	Sheets      map[string]string
	Attachments []Attachment
}

type Box interface {
	Exec(ctx context.Context, command string, timeout time.Duration) (ExecResult, error)
	WriteFile(ctx context.Context, path string, content []byte, readOnly bool) error
	ReadFile(ctx context.Context, path string, limit int64) ([]byte, error)
	Exists(ctx context.Context, path string) (bool, error)
	Replaced() bool
	Spec() string
	CloseBrowser(ctx context.Context) error
}

type BuiltinTool struct {
	Schema ToolSchema
	Run    func(ctx context.Context, box Box, args json.RawMessage) (text string, images []ImageRef, err error)
}

type Sandbox interface {
	Ready(ctx context.Context) error
	Open(ctx context.Context, sessionID string, files SessionFiles) (Box, error)
	Remove(ctx context.Context, sessionID string) error
	Sweep(ctx context.Context, keep func(ctx context.Context, sessionID string) (bool, error)) error
	Builtins() []BuiltinTool
	Close(ctx context.Context) error
}

type ModelGateway interface {
	Preflight(ctx context.Context) error
	RoundTripper() http.RoundTripper
	Run(ctx context.Context) error
}
