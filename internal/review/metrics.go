package review

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	staleAfter  = 48 * time.Hour
	metricsNote = "Descriptive ledger report; offline tests do not establish 14 days of live shadow operation."

	metricCardsSQL = `SELECT c.event_id, c.version, c.class, c.analysis_ids, c.evidence, c.reviews,
	c.kind = 'PRELIMINARY' AS preliminary, c.version <> coalesce((
		SELECT o.version FROM tank.cards o
		LEFT JOIN tank.telegram_messages m ON m.dedup_key = 'card:' || o.event_id || ':' || o.version AND m.status = 'SENT'
		WHERE o.event_id = c.event_id AND o.kind <> 'PRELIMINARY'
		ORDER BY m.status IS NULL, o.version LIMIT 1), c.version) AS follows
FROM tank.cards c
WHERE c.created_at >= @since AND c.created_at < @until
ORDER BY c.created_at, c.event_id COLLATE "C", c.version`

	metricTruthsSQL = `SELECT analysis_id, move_class, truth->'decisive_facts' AS decisive_facts
FROM tank.token_analyses WHERE analysis_id = ANY(@ids::text[])`

	metricEventsSQL = `SELECT event_id, class, known_at, public_at, public_precision,
	ARRAY(SELECT DISTINCT i.source_id FROM tank.event_items ei JOIN tank.items i ON i.item_id = ei.item_id
		WHERE ei.event_id = e.event_id) AS sources
FROM tank.events e WHERE known_at >= @since AND known_at < @until ORDER BY known_at, event_id COLLATE "C"`
)

type ledgerCard struct {
	EventID     string
	Version     int32
	Class       string
	AnalysisIDs []string
	Evidence    json.RawMessage
	Reviews     []rows.Review
	Preliminary bool
	Follows     bool
	Delivered   bool       `db:"-"`
	SentAt      *time.Time `db:"-"`
}

type ledgerTruth struct {
	AnalysisID    string
	MoveClass     *string
	DecisiveFacts json.RawMessage
}

type ledgerEvent struct {
	EventID         string
	Class           *string
	KnownAt         time.Time
	PublicAt        *time.Time
	PublicPrecision *string
	Sources         []string
}

type ledger struct {
	cards  []ledgerCard
	truths map[string]ledgerTruth
	events []ledgerEvent
}

func (s *Service) Metrics(ctx context.Context, since, until time.Time, checks Checks) (record.Object, error) {
	if since.IsZero() || until.IsZero() || !since.Before(until) {
		return nil, fault.Value("a nonempty explicit period is required")
	}
	now := s.clock.Now()
	var found ledger
	err := s.snapshot(ctx, func(ctx context.Context, tx store.Tx) (err error) {
		found, err = readLedger(ctx, tx, since, until)
		return err
	})
	if err != nil {
		return nil, err
	}
	return metricsOf(found, checks, since, until, now)
}

func readLedger(ctx context.Context, tx store.Tx, since, until time.Time) (found ledger, err error) {
	args := pgx.NamedArgs{"since": since, "until": until}
	if found.cards, err = store.Collect[ledgerCard](ctx, tx, metricCardsSQL, args); err != nil {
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
		ids = append(ids, card.AnalysisIDs...)
		for _, decision := range evidence.decisions {
			ids = append(ids, decision.AnalysisID)
		}
	}
	deliveries, err := readDeliveries(ctx, tx, keys)
	if err != nil {
		return found, err
	}
	for i, key := range keys {
		if sent, stored := deliveries[key]; stored {
			found.cards[i].Delivered, found.cards[i].SentAt = sent.attempted(), sent.reached()
		}
	}
	truths, err := store.Collect[ledgerTruth](ctx, tx, metricTruthsSQL, pgx.NamedArgs{"ids": ids})
	if err != nil {
		return found, err
	}
	found.truths = make(map[string]ledgerTruth, len(truths))
	for _, truth := range truths {
		found.truths[truth.AnalysisID] = truth
	}
	found.events, err = store.Collect[ledgerEvent](ctx, tx, metricEventsSQL, args)
	return found, err
}

type tally struct {
	stale, low, noise, causes, reproducible, overstated, positions, accumulation []*bool
	known, sent                                                                  []*float64
	knownPrecision, stalePrecision                                               map[string]int
	majors                                                                       map[string][]record.Record
}

func newPrecisions() map[string]int {
	return map[string]int{string(rows.PrecisionExact): 0, string(rows.PrecisionHour): 0, string(rows.PrecisionDay): 0, string(rows.PrecisionUnknown): 0}
}

func metricsOf(found ledger, checks Checks, since, until, now time.Time) (record.Object, error) {
	t := tally{knownPrecision: newPrecisions(), stalePrecision: newPrecisions(), majors: map[string][]record.Record{}}
	for _, card := range found.cards {
		if err := t.card(card, found.truths, checks, now); err != nil {
			return nil, err
		}
	}
	for _, event := range found.events {
		t.event(event)
	}
	total := len(found.cards)
	none := func(v float64) bool { return v == 0 }
	all := func(v float64) bool { return v == 1 }
	metrics := record.Object{
		{Key: "S1", Value: record.Object{
			{Key: "public_to_known", Value: latency(t.known, 120).Set("precision_counts", counts(t.knownPrecision))},
			{Key: "known_to_sent", Value: latency(t.sent, 480)},
		}},
		{Key: "S2", Value: rate(t.stale, total, true, none).Set("precision_counts", counts(t.stalePrecision))},
		{Key: "S3", Value: rate(t.overstated, total, true, none)},
		{Key: "S4", Value: rate(t.positions, total, true, none)},
		{Key: "S5", Value: rate(t.accumulation, total, true, none)},
		{Key: "S6", Value: rate(t.causes, len(t.causes), false, all)},
	}
	secondary := t.secondaries(checks)
	metrics = append(metrics, record.Object{
		{Key: "S7", Value: rate(secondary, len(secondary), false, func(v float64) bool { return v >= 0.7 })},
		{Key: "S8_low_material", Value: rate(t.low, len(t.low), true, none)},
		{Key: "S8_major_noise", Value: rate(t.noise, len(t.noise), false, func(v float64) bool { return v <= 0.2 })},
		{Key: "S9", Value: rate(t.reproducible, total, false, all)},
	}...)
	return record.Object{
		{Key: "period", Value: record.Object{{Key: "start", Value: timeprec.ISO(since)}, {Key: "end", Value: timeprec.ISO(until)}}},
		{Key: "computed_at", Value: timeprec.ISO(now)}, {Key: "metrics", Value: metrics}, {Key: "cards", Value: total},
		{Key: "shadow_acceptance", Value: "UNVERIFIED"}, {Key: "note", Value: metricsNote},
	}, nil
}

func (t *tally) card(card ledgerCard, truths map[string]ledgerTruth, checks Checks, now time.Time) error {
	evidence, err := openEvidence(card.Evidence)
	if err != nil {
		return err
	}
	for _, id := range card.AnalysisIDs {
		_, stored := truths[id]
		evidence.valid = evidence.valid && stored
	}
	var event record.Record
	if evidence.valid {
		payload, err := record.DecodeRecord(card.Evidence)
		if err != nil {
			return err
		}
		event = record.Map(payload, "event")
	}
	if err := t.times(card, event); err != nil {
		return err
	}
	if !card.Preliminary {
		t.low = append(t.low, ref(card.Class == string(rows.ClassLow) || card.Class == string(rows.ClassMaterial)))
	}
	check := checks.cards[cardKey{card.EventID, int64(card.Version)}]
	if major(card.Class) {
		label, err := latestLabel(card.Reviews, now)
		if err != nil {
			return err
		}
		var noise *bool
		if label != "" {
			noise = ref(label == "NOISE")
		}
		t.noise = append(t.noise, noise)
		t.majors[card.EventID] = append(t.majors[card.EventID], check)
	}
	t.overstated = append(t.overstated, verdict(check, "state_overstated"))
	t.positions = append(t.positions, verdict(check, "usd_oi_new_positions"))
	t.accumulation = append(t.accumulation, verdict(check, "accumulation_without_checks"))
	if err := t.decisions(evidence, truths); err != nil {
		return err
	}
	reproducible := verdict(check, "reproducible_verdict")
	if reproducible != nil {
		reproducible = ref(evidence.valid && card.Delivered && *reproducible)
	}
	t.reproducible = append(t.reproducible, reproducible)
	return nil
}

func (t *tally) times(card ledgerCard, event record.Record) error {
	var known, public *time.Time
	for key, target := range map[string]**time.Time{"known_to_us_at": &known, "public_at": &public} {
		if event[key] == nil {
			continue
		}
		at, err := timeprec.ParseTime(event[key])
		if err != nil {
			return err
		}
		*target = &at
	}
	lower, upper, precision := bounds(public, record.Str(event, "public_precision"))
	t.stalePrecision[precision]++
	var stale *bool
	if known != nil && lower != nil {
		switch {
		case known.Sub(*upper) > staleAfter:
			stale = ref(true)
		case known.Sub(*lower) <= staleAfter:
			stale = ref(false)
		}
	}
	t.stale = append(t.stale, stale)
	if card.Preliminary || card.Follows {
		return nil
	}
	var sent *float64
	if card.SentAt != nil && known != nil {
		sent = ref(card.SentAt.Sub(*known).Seconds())
	}
	t.sent = append(t.sent, sent)
	return nil
}

func bounds(at *time.Time, precision string) (lower, upper *time.Time, name string) {
	if at == nil {
		return nil, nil, string(rows.PrecisionUnknown)
	}
	switch precision {
	case string(rows.PrecisionExact):
		return at, at, precision
	case string(rows.PrecisionHour):
		return at, ref(at.Add(time.Hour)), precision
	case string(rows.PrecisionDay):
		return at, ref(at.Add(24 * time.Hour)), precision
	}
	return nil, nil, string(rows.PrecisionUnknown)
}

func (t *tally) decisions(evidence cardEvidence, truths map[string]ledgerTruth) error {
	for _, decision := range evidence.decisions {
		truth, stored := truths[decision.AnalysisID]
		if !evidence.valid || !stored {
			t.causes = append(t.causes, nil)
			continue
		}
		var facts any
		if truth.DecisiveFacts != nil {
			var err error
			if facts, err = record.Decode(truth.DecisiveFacts); err != nil {
				return err
			}
		}
		explained := truth.MoveClass != nil && *truth.MoveClass != "" && *truth.MoveClass != "UNKNOWN" && record.Truthy(facts)
		t.causes = append(t.causes, &explained)
	}
	return nil
}

func (t *tally) event(event ledgerEvent) {
	if event.Class != nil && major(*event.Class) {
		t.majors[event.EventID] = append(t.majors[event.EventID], nil)
	}
	if len(event.Sources) > 0 && !slices.ContainsFunc(event.Sources, fast) {
		return
	}
	var stored string
	if event.PublicPrecision != nil {
		stored = *event.PublicPrecision
	}
	lower, _, precision := bounds(event.PublicAt, stored)
	t.knownPrecision[precision]++
	var delay *float64
	if len(event.Sources) > 0 && precision == string(rows.PrecisionExact) {
		delay = ref(event.KnownAt.Sub(*lower).Seconds())
	}
	t.known = append(t.known, delay)
}

func ref[T any](value T) *T { return &value }

func fast(source string) bool {
	return len(source) == 3 && source >= "S01" && source <= "S24" && source[2] >= '0' && source[2] <= '9'
}

func major(class string) bool {
	return class == string(rows.ClassMajor) || class == string(rows.ClassShock)
}

func latestLabel(reviews []rows.Review, now time.Time) (string, error) {
	var label string
	var latest time.Time
	for _, review := range reviews {
		at, err := timeprec.ParseTime(review.At)
		if err != nil {
			return "", err
		}
		if at.Before(now) && !at.Before(latest) {
			label, latest = review.Label, at
		}
	}
	return label, nil
}

func verdict(check record.Record, key string) *bool {
	if value, checked := check[key].(bool); checked {
		return &value
	}
	return nil
}

func (t *tally) secondaries(checks Checks) []*bool {
	var values []*bool
	for _, eventID := range slices.Sorted(maps.Keys(t.majors)) {
		reviews := t.majors[eventID]
		if own, checked := checks.events[eventID]; checked {
			reviews = []record.Record{own}
		}
		audited, exists, open, accepted := false, false, false, false
		for _, review := range reviews {
			exist := verdict(review, "secondary_exists")
			audited = audited || exist != nil
			if exist == nil || !*exist {
				continue
			}
			exists = true
			taken := verdict(review, "secondary_accepted")
			open = open || taken == nil
			accepted = accepted || taken != nil && *taken
		}
		switch {
		case !audited || exists && open:
			values = append(values, nil)
		case exists:
			values = append(values, &accepted)
		}
	}
	return values
}

func rate(values []*bool, total int, count bool, target func(float64) bool) record.Object {
	known, hits := 0, 0
	for _, value := range values {
		if value != nil {
			known++
			if *value {
				hits++
			}
		}
	}
	var value, numerator any
	measured := float64(hits)
	if known > 0 {
		value, numerator = hits, hits
		if !count {
			measured /= float64(known)
			value = measured
		}
	}
	return record.Object{
		{Key: "value", Value: value}, {Key: "numerator", Value: numerator}, {Key: "denominator", Value: known},
		{Key: "eligible", Value: total}, {Key: "coverage", Value: share(known, total)},
		{Key: "status", Value: status(total > 0 && known == total, func() bool { return target(measured) })},
	}
}

func latency(values []*float64, target float64) record.Object {
	var known []float64
	for _, value := range values {
		if value != nil && *value >= 0 {
			known = append(known, *value)
		}
	}
	slices.Sort(known)
	var seconds any
	var median float64
	if n := len(known); n > 0 {
		median = known[n/2]
		if n%2 == 0 {
			median = (known[n/2-1] + known[n/2]) / 2
		}
		seconds = median
	}
	return record.Object{
		{Key: "seconds", Value: seconds}, {Key: "denominator", Value: len(known)}, {Key: "eligible", Value: len(values)},
		{Key: "coverage", Value: share(len(known), len(values))},
		{Key: "status", Value: status(len(values) > 0 && len(known) == len(values), func() bool { return median <= target })},
	}
}

func share(known, total int) any {
	if total == 0 {
		return nil
	}
	return float64(known) / float64(total)
}

func status(verified bool, reached func() bool) string {
	switch {
	case !verified:
		return "UNVERIFIED"
	case reached():
		return "PASS"
	}
	return "FAIL"
}

func counts(precisions map[string]int) record.Object {
	document := record.Object{}
	for _, name := range []string{string(rows.PrecisionExact), string(rows.PrecisionHour), string(rows.PrecisionDay), string(rows.PrecisionUnknown)} {
		document = append(document, record.Field{Key: name, Value: precisions[name]})
	}
	return document
}
