package compute

import (
	"context"
	"errors"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type MarketPort interface {
	Escalate(ctx context.Context, eventID string, tokens []contracts.TokenPriority, anchor contracts.Anchor, now time.Time) error
}

type TruthPort interface {
	Compute(ctx context.Context, eventID, tokenID string, cutoff time.Time) (*rows.Analysis, error)
}

type EnginePort interface {
	Evaluate(in contracts.DecisionInput) (record.Record, error)
}

type OpsCardsPort interface {
	Event(ctx context.Context, tx store.Tx, eventID string) error
}

type FoldersPort interface {
	Folder(sessionID string) string
}

type ProjectionPort interface {
	Describe(ctx context.Context, q store.Querier, value any) (any, error)
	Project(value any) any
}

type Deps struct {
	Store      store.Querier
	Gen        *config.Generation
	Clock      clock.Clock
	IDs        clock.IDGen
	Market     MarketPort
	Truth      TruthPort
	Engine     EnginePort
	OpsCards   OpsCardsPort
	Folders    FoldersPort
	Projection ProjectionPort
}

type Set struct{ Deps }

var _ contracts.ToolSet = (*Set)(nil)

func New(d Deps) (*Set, error) {
	if d.Store == nil || d.Gen == nil || d.Clock == nil || d.IDs == nil || d.Market == nil || d.Truth == nil ||
		d.Engine == nil || d.OpsCards == nil || d.Folders == nil || d.Projection == nil {
		return nil, errors.New("compute: every dependency is required")
	}
	return &Set{d}, nil
}

func (s *Set) Tools() []contracts.Tool {
	return []contracts.Tool{
		{Name: marketTruthTool, Lock: contracts.LockEvent, Prepare: s.prepareTruth, Handle: s.showTruth},
		{Name: decisionTool, Lock: contracts.LockEvent, Prepare: s.prepareDecision, Handle: s.decide},
	}
}
