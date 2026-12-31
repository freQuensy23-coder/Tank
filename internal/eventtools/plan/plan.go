package plan

import (
	"context"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Deps struct {
	Gen         *config.Generation
	Clock       clock.Clock
	IDs         clock.IDGen
	TokenSheets contracts.TokenSheets
}

type Set struct {
	Deps
	sources map[string]bool
}

var _ contracts.ToolSet = (*Set)(nil)

func New(d Deps) (*Set, error) {
	document, err := d.Gen.YAML("sources")
	if err != nil {
		return nil, err
	}
	sources := map[string]bool{}
	for _, value := range record.List(document, "sources") {
		row, _ := value.(record.Record)
		if id := record.Str(row, "source_id"); id != "" {
			sources[id] = true
		}
	}
	return &Set{Deps: d, sources: sources}, nil
}

func (s *Set) Tools() []contracts.Tool {
	return []contracts.Tool{
		{Name: "schedule_milestone", Lock: contracts.LockEvent, Handle: s.scheduleMilestone},
		{Name: "propose_token_context_edit", Lock: contracts.LockEvent, Handle: s.proposeEdit},
	}
}

func (s *Set) proposeEdit(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	return s.TokenSheets.Propose(ctx, tx, call, args)
}
