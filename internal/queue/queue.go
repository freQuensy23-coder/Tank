package queue

import (
	"context"
	"log/slog"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type Kind string

const (
	FilterItem      Kind = "FILTER_ITEM"
	RouteItem       Kind = "ROUTE_ITEM"
	AgentMessage    Kind = "AGENT_MESSAGE"
	EscalateTokens  Kind = "ESCALATE_TOKENS"
	RunMarketTruth  Kind = "RUN_MARKET_TRUTH"
	Deliver         Kind = "DELIVER"
	EvalConditions  Kind = "EVAL_CONDITIONS"
	MilestoneCheck  Kind = "MILESTONE_CHECK"
	ReactionCapture Kind = "REACTION_CAPTURE"
	ScoutReview     Kind = "SCOUT_REVIEW"
	TelegramAnswer  Kind = "TELEGRAM_ANSWER"
)

type Status string

const (
	Queued  Status = "QUEUED"
	Running Status = "RUNNING"
	Done    Status = "DONE"
	Failed  Status = "FAILED"
	Expired Status = "EXPIRED"
)

type Job struct{ Doc record.Record }

func (j Job) ID() string
func (j Job) Kind() Kind
func (j Job) IdemKey() string
func (j Job) Status() Status
func (j Job) Payload() record.Record
func (j Job) Attempts() int
func (j Job) MaxAttempts() int
func (j Job) Priority() int
func (j Job) LastError() string
func (j Job) RunAfter() (time.Time, bool)
func (j Job) ExpiresAt() (time.Time, bool)
func (j Job) DependsOn() []string
func (j Job) Result() (value any, present bool)

type Request struct {
	Kind        Kind
	Payload     record.Record
	IdemKey     string
	Priority    int
	MaxAttempts int
	RunAfter    *timeprec.Timestamp
	ExpiresAt   *timeprec.Timestamp
}

type Queue struct{ store *store.Store }

func New(s *store.Store, c clock.Clock, ids clock.IDGen, log *slog.Logger) *Queue
func (q *Queue) Enqueue(ctx context.Context, db store.DB, r Request) (job Job, created bool, err error)
func (q *Queue) EnqueueAgentMessage(ctx context.Context, db store.DB, eventID, kind, key string, fields record.Record) error
func (q *Queue) Claim(ctx context.Context) (job Job, ok bool, err error)
func (q *Queue) Complete(ctx context.Context, claimed Job, result any) error
func (q *Queue) Fail(ctx context.Context, claimed Job, errorKind string, retryAfter time.Duration) (Job, error)
func (q *Queue) Defer(ctx context.Context, claimed Job, d *Deferred) error
func (q *Queue) Expire(ctx context.Context, claimed Job) (Job, error)
func (q *Queue) RequeueInterrupted(ctx context.Context, jobID string) error
func (q *Queue) RecoverAll(ctx context.Context) (int64, error)
func (q *Queue) Get(ctx context.Context, db store.DB, jobID string) (Job, error)
func (q *Queue) Mark(ctx context.Context, db store.DB, jobID string, set record.Record) error
func (q *Queue) Wait(ctx context.Context, jobID string, timeout time.Duration) (Job, error)

func RetryDelay(kind Kind, attempt int) time.Duration
func DefaultExpiry(kind Kind) (d time.Duration, ok bool)
func HandlerTimeout(kind Kind) time.Duration
func Admitted(kind Kind) bool

type Deferred struct {
	NotBefore timeprec.Timestamp
	Text      string
	Set       record.Record
}

func (d *Deferred) Error() string

type Handler func(ctx context.Context, job Job) (result any, err error)
