package write

import (
	"context"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type SessionsPort interface {
	BindEvent(ctx context.Context, tx store.Tx, sessionID, eventID string) error
	Merge(ctx context.Context, tx store.Tx, survivorID, absorbedID string, readings []string) error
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
	OpsCards OpsCardsPort
	Clock    clock.Clock
	IDs      clock.IDGen
}

type Set struct {
	Deps
	registry registry
}

var _ contracts.ToolSet = (*Set)(nil)

func New(d Deps) (*Set, error) {
	known, err := readRegistry(d.Gen)
	if err != nil {
		return nil, err
	}
	return &Set{Deps: d, registry: known}, nil
}

func (s *Set) Tools() []contracts.Tool {
	return []contracts.Tool{
		{Name: "record_event", Lock: contracts.LockSession, Handle: s.recordEvent},
		{Name: "add_observation", Lock: contracts.LockEvent, Handle: s.addObservation},
		{Name: "merge_into", Lock: contracts.LockPair, Handle: s.mergeInto},
		{Name: "set_assessment", Lock: contracts.LockEvent, Handle: s.setAssessment},
		{Name: "set_beneficiaries", Lock: contracts.LockEvent, Handle: s.setBeneficiaries},
	}
}
