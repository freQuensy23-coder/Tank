package review

import (
	"context"
	"encoding/json"
	"maps"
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

	deliveriesSQL = `SELECT card_version AS version, status, attempts, error, message_id, created_at, sent_at
FROM tank.telegram_messages WHERE event_id = @event_id AND kind = 'CARD' AND card_version = ANY(@versions::int[])`

	analysesSQL = `SELECT analysis_id, cutoff, truth FROM tank.token_analyses WHERE analysis_id = ANY(@ids::text[])`

	firedSQL = `SELECT watch_id, token_id, fired_at FROM tank.watches
WHERE event_id = @event_id AND fired_at IS NOT NULL ORDER BY fired_at, watch_id COLLATE "C"`
)

type deliveryRow struct {
	Version   int32
	Status    string
	Attempts  int16
	Error     *string
	MessageID *int64
	CreatedAt time.Time
	SentAt    *time.Time
}

type analysisRow struct {
	AnalysisID string
	Cutoff     time.Time
	Truth      record.Record
}

type cardEvidence struct {
	valid     bool
	payload   any
	decisions map[string]rows.CardDecision
}

type subject struct {
	cards      []cardRow
	pagination record.Object
	evidence   []cardEvidence
	deliveries map[int32]deliveryRow
	analyses   map[string]analysisRow
	fired      []Fired
	reviews    []any
}

func (s *Service) Show(ctx context.Context, page Page) (record.Object, error) {
	now := s.clock.Now()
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
		outcomes, err := s.outcomes(ctx, found, i, now)
		if err != nil {
			return nil, err
		}
		evidence := found.evidence[i]
		proof := record.Object{{Key: "valid", Value: evidence.valid}, {Key: "reason", Value: nil}, {Key: "payload", Value: evidence.payload}}
		if !evidence.valid {
			proof = proof.Set("reason", "MISSING_ANALYSIS")
		}
		var delivery any
		if sent, ok := found.deliveries[card.Version]; ok {
			delivery = sent.document()
		}
		versions[i] = record.Object{
			{Key: "card", Value: document}, {Key: "evidence", Value: proof}, {Key: "delivery", Value: delivery},
			{Key: "outcomes", Value: outcomes},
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

func (d deliveryRow) document() record.Object {
	return record.Object{
		{Key: "status", Value: d.Status}, {Key: "attempts", Value: int(d.Attempts)}, {Key: "error", Value: optional(d.Error)},
		{Key: "message_id", Value: optional(d.MessageID)}, {Key: "created_at", Value: timeprec.ISO(d.CreatedAt)},
		{Key: "sent_at", Value: moment(d.SentAt)},
	}
}

func readSubject(ctx context.Context, tx store.Tx, page Page) (subject, error) {
	found := subject{deliveries: map[int32]deliveryRow{}, analyses: map[string]analysisRow{}, reviews: []any{}}
	var err error
	if found.cards, found.pagination, err = readCards(ctx, tx, page); err != nil {
		return found, err
	}
	named := pgx.NamedArgs{"event_id": page.EventID, "versions": []int32{}, "ids": []string{}}
	var versions []int32
	var ids []string
	for _, card := range found.cards {
		versions = append(versions, card.Version)
		evidence, err := openEvidence(card.Evidence)
		if err != nil {
			return found, err
		}
		found.evidence = append(found.evidence, evidence)
		ids = append(ids, card.AnalysisIDs...)
		for _, decision := range evidence.decisions {
			ids = append(ids, decision.AnalysisID)
		}
	}
	named["versions"], named["ids"] = append([]int32{}, versions...), append([]string{}, ids...)
	deliveries, err := store.Collect[deliveryRow](ctx, tx, deliveriesSQL, named)
	if err != nil {
		return found, err
	}
	for _, delivery := range deliveries {
		found.deliveries[delivery.Version] = delivery
	}
	analyses, err := store.Collect[analysisRow](ctx, tx, analysesSQL, named)
	if err != nil {
		return found, err
	}
	for _, analysis := range analyses {
		found.analyses[analysis.AnalysisID] = analysis
	}
	for i, card := range found.cards {
		for _, id := range card.AnalysisIDs {
			if _, stored := found.analyses[id]; !stored {
				found.evidence[i] = cardEvidence{}
			}
		}
	}
	if found.fired, err = store.Collect[Fired](ctx, tx, firedSQL, named); err != nil {
		return found, err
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
	var stored struct {
		Decisions map[string]rows.CardDecision `json:"decisions"`
	}
	if err := json.Unmarshal(raw, &stored); err != nil {
		return cardEvidence{}, err
	}
	return cardEvidence{valid: true, payload: payload, decisions: stored.Decisions}, nil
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

func (s *Service) outcomes(ctx context.Context, found subject, index int, now time.Time) ([]any, error) {
	card, evidence := found.cards[index], found.evidence[index]
	documents := []any{}
	for _, token := range decidedTokens(card.TokenIDs, evidence.decisions) {
		decided := evidence.decisions[token]
		start := card.CreatedAt
		var truth record.Record
		if analysis, stored := found.analyses[decided.AnalysisID]; stored {
			start, truth = analysis.Cutoff, analysis.Truth
		}
		outcome, err := Outcome(ctx, Decision{
			AnalysisID: decided.AnalysisID, TokenID: token, Start: start, Outlook: record.Map(decided.Decision, "outlook"), Truth: truth,
		}, found.fired, s.series, now)
		if err != nil {
			return nil, err
		}
		documents = append(documents, outcome)
	}
	return documents, nil
}

func decidedTokens(order []string, decisions map[string]rows.CardDecision) []string {
	var tokens []string
	for _, token := range order {
		if _, decided := decisions[token]; decided && !slices.Contains(tokens, token) {
			tokens = append(tokens, token)
		}
	}
	for _, token := range slices.Sorted(maps.Keys(decisions)) {
		if !slices.Contains(tokens, token) {
			tokens = append(tokens, token)
		}
	}
	return tokens
}
