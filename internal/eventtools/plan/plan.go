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
	tokens, sources map[string]bool
}

var _ contracts.ToolSet = (*Set)(nil)

func New(d Deps) (*Set, error) {
	tokens, err := listed(d.Gen, "registry", "tokens", "token_id")
	if err != nil {
		return nil, err
	}
	sources, err := listed(d.Gen, "sources", "sources", "source_id")
	if err != nil {
		return nil, err
	}
	return &Set{Deps: d, tokens: tokens, sources: sources}, nil
}

func listed(gen *config.Generation, file, section, key string) (map[string]bool, error) {
	document, err := gen.YAML(file)
	if err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	for _, value := range record.List(document, section) {
		row, _ := value.(record.Record)
		if id := record.Str(row, key); id != "" {
			ids[id] = true
		}
	}
	return ids, nil
}

func (s *Set) Tools() []contracts.Tool {
	return []contracts.Tool{
		{Name: "schedule_milestone", Lock: contracts.LockEvent, Handle: s.scheduleMilestone},
		{Name: "set_watch_condition", Lock: contracts.LockEvent, Handle: s.setWatchCondition},
		{Name: "propose_token_context_edit", Lock: contracts.LockEvent, Handle: s.proposeEdit},
	}
}

func (s *Set) proposeEdit(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	return s.TokenSheets.Propose(ctx, tx, call, args)
}
