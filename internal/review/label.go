package review

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const subjectSQL = `SELECT (SELECT max(version) FROM tank.cards c WHERE c.event_id = e.event_id) AS latest,
	EXISTS (SELECT FROM tank.cards c WHERE c.event_id = e.event_id AND c.version = @version::int) AS named
FROM tank.events e WHERE e.event_id = @event_id`

var (
	CardLabels  = []string{"CATCH", "LATE", "FALSE_ALARM", "NOISE"}
	EventLabels = []string{"CORRECT_SILENCE", "MISS"}
	MissReasons = []string{
		"LATE", "WRONG_BENEFICIARY", "BAD_DATA", "OLD_NEWS", "STATE_ERROR", "MARKET_TRUTH_ERROR", "DELIVERY_FAILURE",
		"SOURCE_NOT_COVERED",
	}
)

type Label struct {
	EventID, Label, Reviewer string
	Version                  *int32
	MissReason               *string
	Notes                    string
}

func (l Label) check() error {
	switch {
	case !slices.Contains(CardLabels, l.Label) && !slices.Contains(EventLabels, l.Label):
		return usage("unknown label %s", l.Label)
	case l.Reviewer == "":
		return usage("--reviewer is required")
	case l.MissReason != nil && !slices.Contains(MissReasons, *l.MissReason):
		return usage("unknown miss reason %s", *l.MissReason)
	case l.Label == "MISS" && l.MissReason == nil:
		return usage("MISS requires --miss-reason")
	case l.Version != nil && slices.Contains(EventLabels, l.Label):
		return usage("--version applies to a card label")
	}
	return nil
}

func (s *Service) Label(ctx context.Context, l Label) (record.Object, error) {
	if err := l.check(); err != nil {
		return nil, err
	}
	review := rows.Review{
		Label: l.Label, Reason: l.MissReason, At: timeprec.ISO(s.clock.Now()), MissReason: l.MissReason, Notes: l.Notes,
		Reviewer: l.Reviewer,
	}
	if review.Reason == nil && l.Notes != "" {
		review.Reason = &l.Notes
	}
	var version any
	err := s.store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		version = nil
		subject, found, err := store.One[struct {
			Latest *int32
			Named  bool
		}](ctx, tx, subjectSQL, pgx.NamedArgs{"event_id": l.EventID, "version": l.Version})
		switch {
		case err != nil:
			return err
		case !found:
			return fault.Value("Unknown review subject")
		case slices.Contains(EventLabels, l.Label):
			return eventsdb.AddReview(ctx, tx, l.EventID, review)
		case subject.Latest == nil:
			return usage("%s applies to a card; the event has none", l.Label)
		case l.Version != nil && !subject.Named:
			return fault.Value("Unknown alert version for review label")
		}
		chosen := *subject.Latest
		if l.Version != nil {
			chosen = *l.Version
		}
		version = int(chosen)
		return eventsdb.AddCardReview(ctx, tx, l.EventID, chosen, review)
	})
	if err != nil {
		return nil, err
	}
	return append(record.Object{{Key: "event_id", Value: l.EventID}, {Key: "version", Value: version}}, reviewFields(review)...), nil
}

func reviewFields(r rows.Review) record.Object {
	return record.Object{
		{Key: "label", Value: r.Label}, {Key: "reason", Value: optional(r.Reason)}, {Key: "at", Value: r.At},
		{Key: "miss_reason", Value: optional(r.MissReason)}, {Key: "notes", Value: r.Notes}, {Key: "reviewer", Value: r.Reviewer},
	}
}
