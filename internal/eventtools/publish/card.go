package publish

import (
	"context"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/compute"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	rateLimited     = "UPDATE_RATE_LIMIT"
	noChange        = "NO_MATERIAL_CHANGE"
	defaultInterval = 900.0
)

type verdict struct {
	gate      contracts.Gate
	immediate bool
	limited   bool
}

func (s *Set) publishCard(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	result, err := s.publication(ctx, tx, call, args)
	if err != nil {
		return nil, err
	}
	tx.AfterCommit(func(context.Context) { s.report(call.EventID, args, result) })
	return result, s.OpsCards.Event(ctx, tx, call.EventID)
}

func refusal(reason string) record.Record { return record.Record{"published": false, "reason": reason} }

func (s *Set) publication(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record,
) (record.Record, error) {
	snapshot, err := eventsdb.Load(ctx, tx, call.EventID)
	if err != nil {
		return nil, err
	}
	d := &draft{now: s.Clock.Now(), kind: rows.CardKind(record.Str(args, "kind")), args: args, snapshot: snapshot}
	if d.assessment, err = compute.AssessmentView(snapshot.Event, publishTool); err != nil {
		return nil, err
	}
	if lifecycle := snapshot.Event.Lifecycle; lifecycle == rows.LifecycleClosed || lifecycle == rows.LifecycleMerged {
		return refusal("TERMINAL_EVENT"), nil
	}
	preliminary := d.kind == rows.CardPreliminary
	if d.past, err = readHistory(ctx, tx, call.EventID, preliminary); err != nil {
		return nil, err
	}
	if preliminary {
		if d.past.ordinary {
			return refusal("ORDINARY_CARD_EXISTS"), nil
		}
		if !complete(args, snapshot.Event.Lifecycle == rows.LifecycleInvalidated) {
			return nil, fault.Value("PRELIMINARY requires what, why and unconfirmed")
		}
	}
	if err := s.readDraft(ctx, tx, d, call); err != nil {
		return nil, err
	}
	if d.kind == rows.CardPartial && d.past.previous != nil {
		return refusal("FIRST_CARD_ALREADY_GENERATED"), nil
	}
	ruling, err := s.rule(d)
	if err != nil {
		return nil, err
	}
	if !ruling.gate.OK && !ruling.limited {
		return refusal(ruling.gate.Reason), nil
	}
	if err := checkKind(d); err != nil {
		return nil, err
	}
	if d.kind == rows.CardFull {
		if refused := d.incomplete(); refused != nil {
			return refused, nil
		}
	}
	if !preliminary && d.kind != rows.CardPartial && !slices.Contains([]int{2, 3}, len(record.List(args, "why"))) {
		return nil, fault.Value("FULL/UPDATE require 2–3 WHY bullets")
	}
	return s.write(ctx, tx, call, d, ruling)
}

func filled(value any) bool { return record.Truthy(value) && pytext.Strip(record.PyStr(value)) != "" }

func complete(args record.Record, invalidated bool) bool {
	return filled(args["what"]) && (invalidated || filled(args["unconfirmed"])) &&
		slices.ContainsFunc(record.List(args, "why"), filled)
}

func checkKind(d *draft) error {
	switch d.kind {
	case rows.CardFull, rows.CardPreliminary:
	case rows.CardUpdate:
		if d.past.previous == nil {
			return fault.Value("UPDATE requires a published original")
		}
	case rows.CardPartial:
		if d.assessment["class"] != string(rows.ClassShock) {
			return fault.Value("PARTIAL requires STRUCTURAL_SHOCK")
		}
	default:
		return fault.Value("Invalid alert kind")
	}
	return nil
}

func (d *draft) incomplete() record.Record {
	refused := refusal("ANALYSIS_INCOMPLETE")
	truths, decisions := []string{}, []string{}
	if d.snapshot.Event.Beneficiaries != nil {
		truths, decisions = d.missing()
		if len(truths) == 0 && len(decisions) == 0 {
			return nil
		}
	}
	refused["missing_market_truth"], refused["missing_decisions"] = truths, decisions
	return refused
}

func (s *Set) rule(d *draft) (verdict, error) {
	if d.kind == rows.CardPreliminary {
		return s.rulePreliminary(d)
	}
	previous := d.past.comparison()
	completing := (d.kind == rows.CardFull || d.kind == rows.CardUpdate) && d.past.previous != nil &&
		d.past.previous.Kind == rows.CardPartial
	var decisions []record.Record
	if d.kind == rows.CardUpdate {
		decisions = d.documents(d.pinned())
	} else {
		decisions = d.documents(nil)
	}
	in := contracts.AlertGateInput{
		Event: d.event, Assessment: d.assessment, Previous: previous, Decisions: decisions, Now: d.now,
		CompletingPartial: completing,
	}
	if completing && d.kind == rows.CardFull {
		in.Previous = nil
	}
	gate, err := s.Cards.AlertGate(in)
	if err != nil {
		return verdict{}, err
	}
	ruling := verdict{gate: gate, limited: !gate.OK && gate.Reason == rateLimited, immediate: completing}
	if completing || !gate.OK && !ruling.limited {
		return ruling, nil
	}
	ruling.immediate, err = s.Cards.PublicationImmediate(d.event, d.assessment, previous, decisions)
	return ruling, err
}

func (s *Set) rulePreliminary(d *draft) (verdict, error) {
	var previous record.Record
	if d.past.previous != nil {
		previous = cardView(*d.past.previous)
	}
	gate, err := s.Cards.PreliminaryGate(d.event, d.assessment, previous, d.past.failed)
	if err != nil {
		return verdict{}, err
	}
	if gate.OK && previous != nil && gate.Reason == string(rows.CardPreliminary) {
		same, err := d.repeats(*d.past.previous)
		if err != nil {
			return verdict{}, err
		}
		if same && !d.past.failed {
			gate = contracts.Gate{Reason: noChange}
		} else if d.past.sentMessage != nil && d.now.Sub(*d.past.sentMessage.SentAt) < s.interval() {
			gate = contracts.Gate{Reason: rateLimited}
		}
	}
	return verdict{
		gate: gate, immediate: gate.Reason == "PRELIMINARY_CORRECTION", limited: !gate.OK && gate.Reason == rateLimited,
	}, nil
}

func (d *draft) repeats(previous rows.Card) (bool, error) {
	current, err := stored(rows.CardEvidence{Event: d.frozen, Facts: d.facts, Inputs: cardInputs(d.args)})
	if err != nil {
		return false, err
	}
	then, now := record.Map(previous.Evidence, "event"), record.Map(current, "event")
	for _, key := range []string{"event_state", "certainty", "negative_marker"} {
		if !record.Equal(then[key], now[key]) {
			return false, nil
		}
	}
	return record.Equal(previous.Evidence["facts"], current["facts"]) &&
		record.Equal(previous.Evidence["inputs"], current["inputs"]), nil
}

func (s *Set) interval() time.Duration {
	return time.Duration(s.Gen.ThresholdFloat("update_rate_limit_s", defaultInterval) * float64(time.Second))
}

func (s *Set) write(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, d *draft, ruling verdict,
) (record.Record, error) {
	d.addMap()
	evidenceLabels, err := s.labels.evidence(ctx, tx, d.claims)
	if err != nil {
		return nil, err
	}
	d.event["evidence_labels"], d.event["token_labels"] = evidenceLabels, s.labels.tokens
	shown := d.shownEdges()
	text, err := s.Cards.Compose(d.input(shown))
	if err != nil {
		return nil, err
	}
	layout, err := s.Cards.RichMessage(text, d.assessment)
	if err != nil {
		return nil, err
	}
	card, err := s.card(d, ruling, shown, text, layout)
	if err != nil {
		return nil, err
	}
	if d.waitsAlready(card) {
		return record.Record{
			"published": true, "reason": "IDENTICAL_PENDING", "version": d.past.previous.Version,
			"delivery_not_before": timeprec.ISO(d.past.waiting.NextAttemptAt),
		}, nil
	}
	due, reason := d.now, "GENERATED"
	if ruling.limited {
		due, reason = d.past.sentMessage.SentAt.Add(s.interval()), "QUEUED_RATE_LIMIT"
	}
	if err := s.save(ctx, tx, call, card, due); err != nil {
		return nil, err
	}
	return record.Record{
		"published": true, "reason": reason, "version": card.Version, "delivery_status": "QUEUED",
		"delivery_not_before": timeprec.ISO(due),
	}, nil
}

func (s *Set) card(
	d *draft, ruling verdict, shown []record.Record, text string, layout record.Object,
) (rows.Card, error) {
	event := d.snapshot.Event
	rich, err := record.Dumps(layout, record.CanonicalStyle)
	if err != nil {
		return rows.Card{}, err
	}
	card := rows.Card{
		EventID: event.EventID, Version: d.past.highest + 1, Kind: d.kind, Class: *event.Class, TokenIDs: []string{},
		Body: rows.CardBody{Text: text, RichMessage: rich}, AnalysisIDs: []string{}, Immediate: ruling.immediate,
		Build: s.Gen.CodeVersion(), CreatedAt: d.now, Reviews: []rows.Review{},
	}
	for _, analysis := range d.truths {
		card.AnalysisIDs = append(card.AnalysisIDs, analysis.AnalysisID)
	}
	evidence := rows.CardEvidence{
		Event: d.frozen, Facts: d.facts, Contradictions: append([]rows.Contradiction{}, d.found...),
		Assessment: event.Assessment, Beneficiaries: event.Beneficiaries, Shown: shown,
		Decisions: map[string]rows.CardDecision{}, Inputs: cardInputs(d.args),
		Labels: record.Record{"evidence_labels": d.event["evidence_labels"], "token_labels": d.event["token_labels"]},
		TerminalCorrection: (d.kind == rows.CardUpdate || d.kind == rows.CardPreliminary) &&
			event.Lifecycle == rows.LifecycleInvalidated && hasFatal(d.found),
		MilestoneWatchIDs: []string{}, ExpiredCallIDs: []string{}, Gate: s.gateRecord(d, ruling),
	}
	for _, edge := range shown {
		token := record.Str(edge, "token_id")
		card.TokenIDs = append(card.TokenIDs, token)
		if decision := d.decided(token); decision != nil {
			if evidence.Decisions[token], err = frozenDecision(*decision); err != nil {
				return card, err
			}
		}
	}
	for _, watch := range d.derived.UntoldMilestones {
		evidence.MilestoneWatchIDs = append(evidence.MilestoneWatchIDs, watch.WatchID)
	}
	for _, expired := range d.derived.UntoldCalls {
		evidence.ExpiredCallIDs = append(evidence.ExpiredCallIDs, expired.CallID)
	}
	slices.Sort(evidence.ExpiredCallIDs)
	card.Evidence, err = stored(evidence)
	return card, err
}

func (s *Set) gateRecord(d *draft, ruling verdict) record.Record {
	gate := record.Record{
		"reason": ruling.gate.Reason, "trigger_item_id": nil, "trigger_freshness": nil, "compared_version": nil,
		"thresholds": record.Record{"update_rate_limit_s": s.interval().Seconds()},
	}
	if d.trigger != nil {
		gate["trigger_item_id"], gate["trigger_freshness"] = d.trigger.ItemID, d.event["publication_trigger_freshness"]
	}
	if compared := d.past.baseline(); compared != nil {
		gate["compared_version"] = compared.Version
	}
	return gate
}

func (d *draft) waitsAlready(card rows.Card) bool {
	previous := d.past.previous
	return previous != nil && d.past.waiting != nil && d.past.sent != nil && previous.Version > d.past.sent.Version &&
		previous.Body.Text == card.Body.Text && slices.Equal(previous.AnalysisIDs, card.AnalysisIDs) &&
		record.Equal(withoutGate(previous.Evidence), withoutGate(card.Evidence))
}

func (s *Set) save(ctx context.Context, tx store.Tx, call contracts.ToolCall, card rows.Card, due time.Time) error {
	session, err := agentdb.Session(ctx, tx, call.SessionID)
	if err != nil {
		return err
	}
	if session == nil {
		return fault.Runtime("Agent session %s does not exist", call.SessionID)
	}
	card.SessionID, card.Model, card.PromptVersion = &session.SessionID, &session.Model, &session.PromptVersion
	if err := eventsdb.AddCard(ctx, tx, card); err != nil {
		return err
	}
	if err := s.Outbox.SupersedeCards(ctx, tx, card.EventID, card.Version); err != nil {
		return err
	}
	_, inserted, err := s.Outbox.Enqueue(ctx, tx, contracts.OutMessage{
		Kind: rows.TelegramCard, Key: rows.TelegramKeyCard(card.EventID, card.Version), ChatID: s.AlertsChat,
		EventID: card.EventID, SessionID: call.SessionID, CardVersion: card.Version, NotBefore: due,
	})
	if err != nil {
		return err
	}
	if !inserted {
		return fault.Runtime("Card %s was queued before", rows.TelegramKeyCard(card.EventID, card.Version))
	}
	tx.AfterCommit(func(context.Context) { s.Outbox.Wake() })
	return nil
}
