package review

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	reviewsSQL = `SELECT version, reviews FROM (
	SELECT NULL::int AS version, reviews FROM tank.events WHERE event_id = @event_id
	UNION ALL
	SELECT version, reviews FROM tank.cards WHERE event_id = @event_id) found
ORDER BY version NULLS FIRST`

	storedAnalysesSQL = `SELECT analysis_id FROM tank.token_analyses WHERE analysis_id = ANY(@ids::text[])`
)

type cardEvidence struct {
	valid   bool
	payload any
}

type subject struct {
	cards      []cardRow
	pagination record.Object
	evidence   []cardEvidence
	deliveries map[string]delivery
	reviews    []any
}

func (s *Service) Show(ctx context.Context, page Page) (record.Object, error) {
	var found subject
	err := s.snapshot(ctx, func(ctx context.Context, tx store.Tx) (err error) {
		found, err = readSubject(ctx, tx, page)
		return err
	})
	if err != nil {
		return nil, err
	}
	versions := make([]any, len(found.cards))
	for i, card := range found.cards {
		document, err := card.document()
		if err != nil {
			return nil, err
		}
		evidence := found.evidence[i]
		proof := record.Object{{Key: "valid", Value: evidence.valid}, {Key: "reason", Value: nil}, {Key: "payload", Value: evidence.payload}}
		if !evidence.valid {
			proof = proof.Set("reason", "MISSING_ANALYSIS")
		}
		var delivery any
		if sent, ok := found.deliveries[rows.TelegramKeyCard(card.EventID, card.Version)]; ok {
			delivery = sent.document()
		}
		versions[i] = record.Object{
			{Key: "card", Value: document}, {Key: "evidence", Value: proof}, {Key: "delivery", Value: delivery},
		}
	}
	return record.Object{
		{Key: "subject", Value: page.EventID}, {Key: "versions", Value: versions}, {Key: "reviews", Value: found.reviews},
		{Key: "pagination", Value: found.pagination},
	}, nil
}

func (s *Service) snapshot(ctx context.Context, read func(ctx context.Context, tx store.Tx) error) error {
	return s.store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.Exec(ctx, "SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY"); err != nil {
			return err
		}
		return read(ctx, tx)
	})
}

func readSubject(ctx context.Context, tx store.Tx, page Page) (subject, error) {
	found := subject{reviews: []any{}}
	var err error
	if found.cards, found.pagination, err = readCards(ctx, tx, page); err != nil {
		return found, err
	}
	var keys []string
	ids := []string{}
	for _, card := range found.cards {
		keys = append(keys, rows.TelegramKeyCard(card.EventID, card.Version))
		evidence, err := openEvidence(card.Evidence)
		if err != nil {
			return found, err
		}
		found.evidence = append(found.evidence, evidence)
		ids = append(ids, card.AnalysisIDs...)
	}
	if found.deliveries, err = readDeliveries(ctx, tx, keys); err != nil {
		return found, err
	}
	named := pgx.NamedArgs{"event_id": page.EventID, "ids": ids}
	stored, err := store.Collect[string](ctx, tx, storedAnalysesSQL, named)
	if err != nil {
		return found, err
	}
	for i, card := range found.cards {
		for _, id := range card.AnalysisIDs {
			if !slices.Contains(stored, id) {
				found.evidence[i] = cardEvidence{}
			}
		}
	}
	found.reviews, err = readReviews(ctx, tx, named)
	return found, err
}

func openEvidence(raw json.RawMessage) (cardEvidence, error) {
	payload, err := record.DecodeOrdered(raw)
	if err != nil {
		return cardEvidence{}, err
	}
	if _, object := payload.(record.Object); !object {
		return cardEvidence{}, nil
	}
	return cardEvidence{valid: true, payload: payload}, nil
}

func readReviews(ctx context.Context, tx store.Tx, named pgx.NamedArgs) ([]any, error) {
	groups, err := store.Collect[struct {
		Version *int32
		Reviews []rows.Review
	}](ctx, tx, reviewsSQL, named)
	if err != nil {
		return nil, err
	}
	type placed struct {
		at    time.Time
		value record.Object
	}
	var all []placed
	for _, group := range groups {
		var version any
		if group.Version != nil {
			version = int(*group.Version)
		}
		for _, review := range group.Reviews {
			at, err := timeprec.ParseTime(review.At)
			if err != nil {
				return nil, err
			}
			all = append(all, placed{at, append(record.Object{{Key: "version", Value: version}}, reviewFields(review)...)})
		}
	}
	slices.SortStableFunc(all, func(a, b placed) int { return a.at.Compare(b.at) })
	documents := make([]any, len(all))
	for i, one := range all {
		documents[i] = one.value
	}
	return documents, nil
}

func reviewFields(r rows.Review) record.Object {
	return record.Object{
		{Key: "label", Value: r.Label}, {Key: "reason", Value: optional(r.Reason)}, {Key: "at", Value: r.At},
		{Key: "miss_reason", Value: optional(r.MissReason)}, {Key: "notes", Value: r.Notes}, {Key: "reviewer", Value: r.Reviewer},
	}
}
