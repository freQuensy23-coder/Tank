package contracts

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

type TokenPriority struct {
	TokenID  string
	Priority int16
}

type Moment struct {
	Cutoff    time.Time
	Assembled time.Time
}

type Anchor struct {
	At    time.Time
	Kind  string
	Exact bool
}

type Market interface {
	Escalate(ctx context.Context, eventID string, tokens []TokenPriority, anchor Anchor, now time.Time) error
	Wait(ctx context.Context, eventID, tokenID string, anchor time.Time, most time.Duration) (record.Record, error)
	Snapshot(ctx context.Context, eventID, tokenID string, m Moment, anchor *Anchor) (record.Record, error)
	ConditionSnapshot(ctx context.Context, eventID, tokenID string, m Moment, anchor *Anchor, reqs []condexpr.Requirement) (record.Record, error)
	Repair(ctx context.Context, tokenID string, start, end time.Time, budget time.Duration) error
	Hot(ctx context.Context) (tokens int, err error)
	Coverage(ctx context.Context) (record.Record, error)
	Steps() []workloop.Step
}

type Truth interface {
	Compute(ctx context.Context, eventID, tokenID string, cutoff time.Time) (*rows.Analysis, error)
	Refresh(ctx context.Context, eventID, tokenID string, cutoff time.Time) error
	Conditions(ctx context.Context, eventID, tokenID string, m Moment, reqs []condexpr.Requirement) (record.Record, error)
	Benchmark(ctx context.Context, instruments []string, start, end, knownBy time.Time) (record.Record, error)
}

type RateLimitedError struct {
	Text  string
	After time.Duration
}

func (e *RateLimitedError) Error() string             { return e.Text }
func (e *RateLimitedError) ErrorKind() string         { return "CaptureRateLimited" }
func (e *RateLimitedError) RetryAfter() time.Duration { return e.After }

type Capture interface {
	Fetch(ctx context.Context, r captureapi.FetchRequest) (captureapi.FetchResponse, error)
	Repair(ctx context.Context, tokenID string, start, end time.Time, budget time.Duration) (map[string]captureapi.Repaired, error)
	Streams(ctx context.Context) (streams []captureapi.StreamState, answered bool)
}
