package write

import (
	"context"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	reportTool   = "report_event"
	mergeTool    = "merge_into"
	researchTool = "publish_research"
)

type SessionsPort interface {
	BindEvent(ctx context.Context, tx store.Tx, sessionID, eventID string) error
	Merge(ctx context.Context, tx store.Tx, survivorID, absorbedID string, readings []string) error
	PublishReport(ctx context.Context, tx store.Tx, call contracts.ToolCall, report record.Record) (parts int, err error)
}

type OpsCardsPort interface {
	Items(ctx context.Context, tx store.Tx, ids ...string) error
	Event(ctx context.Context, tx store.Tx, eventID string) error
}

type IdentityPort interface {
	EntityIdentity(entityID, name *string, context string) (string, error)
	TokenIdentities(tokenIDs, names []string, context string) ([]string, error)
	ResolveTokens(values []any, context string) []any
}

type Deps struct {
	Gen      *config.Generation
	Identity IdentityPort
	Sessions SessionsPort
	Cards    contracts.NewsCards
	OpsCards OpsCardsPort
	Clock    clock.Clock
	IDs      clock.IDGen
}

type Set struct {
	Deps
	registry registry
	caps     map[string]int
}

var _ contracts.ToolSet = (*Set)(nil)

func New(d Deps) (*Set, error) {
	known, err := readRegistry(d.Gen)
	if err != nil {
		return nil, err
	}
	caps, err := reportCaps(d.Gen)
	if err != nil {
		return nil, err
	}
	return &Set{Deps: d, registry: known, caps: caps}, nil
}

func (s *Set) Tools() []contracts.Tool {
	return []contracts.Tool{
		{Name: reportTool, Lock: contracts.LockReport, Handle: s.reportEvent},
		{Name: mergeTool, Lock: contracts.LockPair, Handle: s.mergeInto},
		{Name: researchTool, Lock: contracts.LockEvent, Handle: s.publishResearch},
	}
}
