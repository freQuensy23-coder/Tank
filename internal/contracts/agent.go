package contracts

import (
	"context"
	"encoding/json"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/queue"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Sessions interface {
	Admit(ctx context.Context, job queue.Job) error
	SendMessage(ctx context.Context, payload record.Record) (record.Record, error)
	ScoutReview(ctx context.Context, payload record.Record) (record.Record, error)
	AbandonQuestion(ctx context.Context, sessionID, questionID string) (bool, error)
	WakeWaiting(ctx context.Context) error
	Busy(ctx context.Context) (int, error)
	Service
}

type ReplaySessions interface {
	Sessions
	WaitSettled(ctx context.Context, sessionID string) (record.Record, error)
	StopRunners(ctx context.Context) error
	SetEvidence(ctx context.Context, sessionID string, e ReplayEvidence) error
	FinalizeReplayAbort(ctx context.Context, sessionID, runID string, failure record.Record) (record.Record, error)
	Archive(ctx context.Context, sessionID, reason string) error
}

type ReplayEvidence struct {
	Path   string
	SHA256 string
	Cutoff string
}

type Incomplete interface {
	FailWithSession(ctx context.Context, tx store.Tx, session record.Record, itemID string, failure record.Record) (bool, error)
	Reanalyse(ctx context.Context, itemIDs []string, limit int, apply bool) (record.Record, error)
}

type PromptRequest struct {
	Role            Role
	Session         record.Record
	SandboxReplaced bool
}

type PromptBundle struct {
	System  string
	Tools   []ToolSchema
	Label   string
	Version string
	Binding record.Record
}

type Prompts interface {
	Build(ctx context.Context, r PromptRequest) (PromptBundle, error)
	Message(ctx context.Context, db store.DB, session, payload record.Record) (string, error)
	CompletionReminder(ctx context.Context, db store.DB, session, payload record.Record) (string, error)
	AssessmentReminder(ctx context.Context, db store.DB, session, payload record.Record) (string, error)
	Provenance(b PromptBundle) record.Record
}

func BusyRuntimeStatus(status string) bool {
	return status == "PENDING" || status == "RUNNING" || status == "REQUIRES_ACTION"
}

type Turn struct {
	SessionID string
	MessageID string
	Attempt   int
	Role      Role
	Prompt    PromptBundle
	UserText  string
	Replay    bool
}

type TurnFailure struct {
	EventType    string
	Reason       string
	Type         string
	FinishReason string
	Retryable    bool
}

type TurnOutcome struct {
	Text    string
	Failure *TurnFailure
}

type ModelToolCall struct {
	CallID    string
	Tool      string
	Arguments json.RawMessage
	EmittedAt time.Time
}

type ModelToolResult struct {
	CallID  string
	Content string
	IsError bool
}

type ToolExecutor interface {
	Execute(ctx context.Context, turn Turn, call ModelToolCall) (ModelToolResult, error)
}

type TurnRunner interface {
	Run(ctx context.Context, turn Turn, tools ToolExecutor) (TurnOutcome, error)
	Forget(ctx context.Context, sessionID string) error
}

type ExecResult struct {
	Output   string
	ExitCode int
	TimedOut bool
}

type Box interface {
	Exec(ctx context.Context, command string, timeout time.Duration) (ExecResult, error)
	WriteFile(ctx context.Context, path string, content []byte, readOnly bool) error
	ReadFile(ctx context.Context, path string, limit int64) ([]byte, error)
	Exists(ctx context.Context, path string) (bool, error)
	Replaced() bool
	CloseBrowser(ctx context.Context) error
}

type BuiltinTool struct {
	Schema ToolSchema
	Run    func(ctx context.Context, box Box, args json.RawMessage) (string, error)
}

type Sandbox interface {
	Ready(ctx context.Context) error
	Open(ctx context.Context, sessionID string, o SandboxOptions) (Box, error)
	Reap(ctx context.Context, sessionID string) error
	Remove(ctx context.Context, sessionID string) error
	Builtins() []BuiltinTool
	Service
}

type SandboxOptions struct {
	Replay       bool
	EvidencePath string
}

type ModelGateway interface {
	Preflight(ctx context.Context) error
	RoundTripper() ModelTransport
	Service
}
