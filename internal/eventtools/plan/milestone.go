package plan

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	undeclared = "CALLER_DID_NOT_DECLARE_DUE_PRECISION"

	smallestMove = 3
	largestMove  = 90
	longestWatch = 7 * 24 * time.Hour
)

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
	now := s.Clock.Now()
	milestone := rows.Milestone{
		MilestoneID: s.IDs.NewID(rows.PrefixMilestone), EventID: call.EventID, Text: name, DueAt: due.Time(),
		Status: rows.MilestoneArmed, CreatedAt: now,
	}
	if sourceID != "" {
		milestone.SourceID = &sourceID
	}
	if milestone.TokenID, milestone.MovePercent, err = priceOf(args, milestone.DueAt.Sub(now)); err != nil {
		return nil, err
	}
	return record.Record{}, eventsdb.AddMilestone(ctx, tx, milestone)
}

func priceOf(args record.Record, ahead time.Duration) (*string, *float64, error) {
	token := record.Str(args, "token_id")
	move, given := record.Float(args, "move_percent")
	switch {
	case token == "" && !given:
		return nil, nil, nil
	case token == "" || !given:
		return nil, nil, fault.Value("token_id and move_percent go together")
	case math.Abs(move) < smallestMove || math.Abs(move) > largestMove:
		return nil, nil, fault.Value("move_percent must be from %d to %d, or from -%d to -%d",
			smallestMove, largestMove, largestMove, smallestMove)
	case ahead > longestWatch:
		return nil, nil, fault.Value("A price is watched for at most 7 days: give an earlier due_at")
	}
	return &token, &move, nil
}
