package plan

import (
	"context"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const undeclared = "CALLER_DID_NOT_DECLARE_DUE_PRECISION"

func (s *Set) scheduleMilestone(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	due, err := timeprec.Propagate(args, "due_at", timeprec.PropagateOptions{MissingReason: undeclared})
	if err != nil {
		return nil, err
	}
	name, sourceID := record.Str(args, "milestone"), record.Str(args, "source_id")
	if strings.TrimSpace(store.CleanText(name)) == "" {
		return nil, fault.Value("milestone is empty")
	}
	if sourceID != "" && !s.sources[sourceID] {
		return nil, fault.Value("Milestone source_id must be a registered source")
	}
	milestone := rows.Milestone{
		MilestoneID: s.IDs.NewID(rows.PrefixMilestone), EventID: call.EventID, Text: name, DueAt: due.Time(),
		Status: rows.MilestoneArmed, CreatedAt: s.Clock.Now(),
	}
	if sourceID != "" {
		milestone.SourceID = &sourceID
	}
	return record.Record{}, eventsdb.AddMilestone(ctx, tx, milestone)
}
