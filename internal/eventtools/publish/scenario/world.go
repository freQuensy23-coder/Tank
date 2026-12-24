package scenario

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func (w *World) Build(start record.Record) {
	w.T.Helper()
	w.ChangeEvent(record.Map(start, "event"))
	w.SetMap(record.Map(start, "map"))
	for _, reading := range list(start, "readings") {
		w.AddReading(reading)
	}
	for _, truth := range list(start, "truths") {
		w.AddStored(truth)
	}
	for _, call := range list(start, "calls") {
		w.AddCall(call)
	}
}

func list(r record.Record, key string) []record.Record {
	var found []record.Record
	for _, value := range record.List(r, key) {
		if row, ok := value.(record.Record); ok {
			found = append(found, row)
		}
	}
	return found
}

func (w *World) at(r record.Record, key string) time.Time {
	w.T.Helper()
	at, err := timeprec.ParseTime(r[key])
	Must(w.T, err)
	return at
}

func (w *World) optionalAt(r record.Record, key string) *time.Time {
	w.T.Helper()
	if r[key] == nil {
		return nil
	}
	at := w.at(r, key)
	return &at
}

func (w *World) Event() rows.Event {
	w.T.Helper()
	event, err := eventsdb.Get(testkit.Context(w.T), w.Store, Event)
	Must(w.T, err)
	return *event
}

func (w *World) Save(event rows.Event) {
	w.T.Helper()
	w.InTx(func(ctx context.Context, tx store.Tx) error { return eventsdb.Save(ctx, tx, event) })
}

func (w *World) ChangeEvent(given record.Record) {
	w.T.Helper()
	event := w.Event()
	for key, value := range given {
		switch key {
		case "statement":
			event.Statement = record.PyStr(value)
		case "lifecycle":
			event.Lifecycle = rows.LifecycleOpen
			switch lifecycle := rows.Lifecycle(record.PyStr(value)); lifecycle {
			case rows.LifecycleClosed, rows.LifecycleInvalidated:
				event.Lifecycle = lifecycle
			case rows.LifecycleMerged:
				survivor := Survivor
				event.Lifecycle, event.MergedInto = lifecycle, &survivor
			}
		case "event_state":
			event.Stage = record.PyStr(value)
		case "state_verified":
			event.StageVerified = record.Truthy(value)
		case "negative_marker":
			event.NegativeMarker = record.StrPtr(given, key)
		case "certainty":
			event.Certainty = record.PyStr(value)
		case "certainty_reason":
			event.CertaintyReason = record.StrPtr(given, key)
		case "freshness":
			event.Freshness = record.StrPtr(given, key)
		case "event_time":
			event.EventTime = w.optionalAt(given, key)
		case "known_to_us_at":
			event.KnownAt = w.at(given, key)
		case "public_at":
			precision := rows.PrecisionUnknown
			if name := record.Str(given, "public_precision"); name != "" {
				precision = rows.Precision(name)
			}
			event.PublicAt, event.PublicPrecision = w.optionalAt(given, key), &precision
		case "tokens_mentioned":
			event.TokenIDs = record.Strings(given, key)
		case "class":
			class, now := rows.EventClass(record.PyStr(value)), w.Clock.Now()
			event.Class, event.MajorAt = &class, &now
		}
	}
	if given["class"] != nil {
		assessed := rows.Assessment{ClassReasons: []string{}, CaptureChains: []record.Record{}, AddedTokenIDs: []string{}}
		if event.Assessment != nil {
			assessed = *event.Assessment
		}
		assessed.AssessedAt = timeprec.ISO(w.Clock.Now())
		if dims := record.Map(given, "dims"); dims != nil {
			assessed.Dims = dims
		}
		if horizon := record.Map(given, "horizon"); horizon != nil {
			assessed.Horizon = horizon
		}
		event.Assessment = &assessed
	}
	w.Save(event)
}

func (w *World) SetMap(given record.Record) {
	w.T.Helper()
	if given == nil {
		return
	}
	mapped := rows.Beneficiaries{
		MappedAt: timeprec.ISO(w.Clock.Now()), Layers: map[string]rows.Layer{},
		AnalysisSet: record.Strings(given, "analysis_set"), Edges: list(given, "edges"), AddedTokenIDs: []string{},
		NoCredibleSecondaryReason: record.StrPtr(given, "no_credible_secondary_reason"),
	}
	if least := record.StrPtr(given, "least_repriced_edge"); least != nil {
		mapped.LeastRepriced = &rows.LeastRepriced{EdgeID: least}
	}
	layers := record.Map(given, "layers")
	for name := range layers {
		layer := record.Map(layers, name)
		mapped.Layers[name] = rows.Layer{
			Status: record.Str(layer, "status"), Edges: record.Strings(layer, "edges"), Note: record.StrPtr(layer, "note"),
		}
	}
	event := w.Event()
	if old := event.Beneficiaries; old != nil {
		mapped.Edges = append(mapped.Edges, former(*old, mapped)...)
	}
	event.Beneficiaries = &mapped
	w.Save(event)
}

func former(old, next rows.Beneficiaries) []record.Record {
	kept := eventdom.References{CardTokens: map[string]bool{}}
	for _, edge := range old.Edges {
		kept.CardTokens[record.Str(edge, "token_id")] = true
	}
	return eventdom.Retain(old, next, kept).Edges[len(next.Edges):]
}

func (w *World) AddReading(given record.Record) {
	w.T.Helper()
	id, item := record.Str(given, "id"), record.Str(given, "item")
	w.SQL(`INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status)
VALUES ($1, $2, $1, $3, 'EVIDENCE')`, item, record.Str(given, "source"), w.Clock.Now())
	reading := rows.Reading{
		ReadingID: id, EventID: Event, ItemID: item, Link: rows.EvidenceLink(record.Str(given, "link")),
		Freshness: record.StrPtr(given, "freshness"), Facts: []rows.Fact{}, Contradictions: []rows.Contradiction{},
		CreatedAt: w.Clock.Now(),
	}
	for i, fact := range list(given, "facts") {
		reading.Facts = append(reading.Facts, rows.Fact{
			ID: eventdom.FactID(id, i+1), Type: record.Str(fact, "type"), Quote: record.Str(fact, "quote"),
			Subject: record.Str(fact, "subject"), Predicate: record.Str(fact, "predicate"),
			Object: record.Str(fact, "object"), State: record.StrPtr(fact, "state_claim"),
			Directionality: record.Str(fact, "directionality"), EvidenceClass: record.Str(fact, "evidence_class"),
			Verified: record.Truthy(fact["verified"]), Supersedes: []string{}, MilestoneID: record.StrPtr(fact, "milestone_id"),
			Evidence: []rows.Citation{{ItemID: item, Quote: record.Str(fact, "quote")}},
		})
	}
	for _, found := range list(given, "contradictions") {
		reading.Contradictions = append(reading.Contradictions, rows.Contradiction{
			Severity: record.Str(found, "type"), TokenID: record.StrPtr(found, "token_id"),
			Text: record.Str(found, "description"), FactIDs: []string{},
		})
	}
	w.InTx(func(ctx context.Context, tx store.Tx) error { return eventsdb.AddReading(ctx, tx, reading) })
}

func (w *World) AddTruth(token string, cutoff time.Time, truth record.Record) rows.Analysis {
	w.T.Helper()
	w.truths++
	view := record.CloneRecord(truth)
	if view == nil {
		view = record.Record{}
	}
	view["cutoff"], view["token_id"] = timeprec.ISO(cutoff), token
	if _, given := view["cutoff_prec"]; !given {
		view["cutoff_prec"] = "BUCKET(1m)"
	}
	analysis := rows.Analysis{
		AnalysisID: "MTA-" + strconv.Itoa(w.truths), EventID: Event, TokenID: token, Cutoff: cutoff,
		CreatedAt: w.Clock.Now().Add(time.Duration(w.truths) * time.Microsecond), Truth: view, Build: "build",
	}
	w.InTx(func(ctx context.Context, tx store.Tx) error { return eventsdb.AddAnalysis(ctx, tx, analysis) })
	return analysis
}

func (w *World) AddStored(given record.Record) {
	w.T.Helper()
	analysis := w.AddTruth(record.Str(given, "token"), w.at(given, "cutoff"), record.Map(given, "truth"))
	decision := record.Map(given, "decision")
	if decision == nil {
		return
	}
	decision["dec_id"] = "DEC-" + strconv.Itoa(w.truths)
	w.InTx(func(ctx context.Context, tx store.Tx) error {
		return eventsdb.SaveDecision(ctx, tx, analysis.AnalysisID, record.Str(decision, "action"), decision, w.Clock.Now())
	})
}

func (w *World) AddCall(given record.Record) {
	w.T.Helper()
	w.SQL(`INSERT INTO tank.calls (call_id, event_id, token_id, card_version, opened_at, entry_price, invalidation_price)
VALUES ($1, $2, $3, 0, $4, $5::text::numeric, $6::text::numeric)`,
		record.Str(given, "call_id"), Event, record.Str(given, "token_id"), w.at(given, "opened_at"),
		record.StrPtr(given, "entry_ref_price"), record.StrPtr(given, "invalidation_price"))
}

func (w *World) Wait(seconds float64) { w.Clock.Advance(time.Duration(seconds * float64(time.Second))) }

func (w *World) Fire(token, role string) {
	w.T.Helper()
	w.SQL(`UPDATE tank.watches SET status = 'FIRED', fired_at = $3
WHERE status = 'ARMED' AND token_id = $1 AND role = $2`, token, role, w.Clock.Now())
}

func (w *World) Expire(token string) {
	w.T.Helper()
	w.InTx(func(ctx context.Context, tx store.Tx) error {
		_, err := eventsdb.CloseCall(ctx, tx, Event, token, "EXPIRED", w.Clock.Now())
		return err
	})
}

func (w *World) ConfirmMilestone() {
	w.T.Helper()
	now := w.Clock.Now()
	w.InTx(func(ctx context.Context, tx store.Tx) error {
		return eventsdb.AddWatch(ctx, tx, rows.Watch{
			WatchID: w.IDs.NewID(rows.PrefixWatch), EventID: Event, Kind: rows.WatchMilestone,
			Origin: eventdom.OriginAnalyst, Text: "Vote", DueAt: &now, ExpiresAt: now.Add(2 * time.Hour),
			Status: rows.WatchConfirmed, CreatedAt: now,
		})
	})
}

func (w *World) Cards() []rows.Card {
	w.T.Helper()
	cards, err := eventsdb.Cards(testkit.Context(w.T), w.Store, Event)
	Must(w.T, err)
	return cards
}

func (w *World) Messages() []rows.TelegramMessage {
	w.T.Helper()
	messages, err := telegramdb.CardMessages(testkit.Context(w.T), w.Store, Event)
	Must(w.T, err)
	slices.SortFunc(messages, func(a, b rows.TelegramMessage) int { return int(*a.CardVersion - *b.CardVersion) })
	return messages
}

func (w *World) latest() (card rows.Card, message rows.TelegramMessage, pending bool) {
	cards, messages := w.Cards(), w.Messages()
	if len(cards) == 0 {
		return card, message, false
	}
	card, message = cards[len(cards)-1], messages[len(messages)-1]
	return card, message, message.Status == rows.TelegramPending
}

func (w *World) Fail() {
	w.T.Helper()
	_, message, pending := w.latest()
	if !pending {
		return
	}
	w.InTx(func(ctx context.Context, tx store.Tx) error {
		_, err := telegramdb.SetFailed(ctx, tx, message.ID, 0, "HTTP 400", true, 0, w.Clock.Now())
		return err
	})
}

func (w *World) Send() {
	w.T.Helper()
	card, message, pending := w.latest()
	if !pending {
		return
	}
	now := w.Clock.Now()
	w.InTx(func(ctx context.Context, tx store.Tx) error {
		if _, _, err := telegramdb.SetSent(ctx, tx, message.ID, 1000+message.ID, 1, now); err != nil {
			return err
		}
		if err := eventsdb.ConsumeWatches(ctx, tx, record.Strings(card.Evidence, "milestone_watch_ids"), now); err != nil {
			return err
		}
		decisions := record.Map(card.Evidence, "decisions")
		for token := range decisions {
			if err := w.follow(ctx, tx, card.Version, token, record.Map(decisions, token)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (w *World) follow(ctx context.Context, tx store.Tx, version int32, token string, frozen record.Record) error {
	if record.Truthy(frozen["tracking_ended"]) || frozen["actionable"] == false {
		return nil
	}
	var err error
	switch frozen["action"] {
	case "EXIT":
		_, err = eventsdb.CloseCall(ctx, tx, Event, token, "EXIT", w.Clock.Now())
	case "START":
		if frozen["invalidation_price"] == nil {
			return nil
		}
		entry, invalidation := price(frozen["entry_price"]), price(frozen["invalidation_price"])
		_, err = eventsdb.OpenCall(ctx, tx, rows.Call{
			CallID: w.IDs.NewID(rows.PrefixCall), EventID: Event, TokenID: token, CardVersion: version,
			OpenedAt: w.Clock.Now(), EntryPrice: entry, InvalidationPrice: invalidation,
		})
	}
	return err
}

func price(value any) *pydec.Dec {
	parsed, err := pydec.Parse(record.PyStr(value))
	if err != nil {
		return nil
	}
	return &parsed
}
