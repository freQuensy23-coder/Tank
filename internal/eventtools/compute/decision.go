package compute

import (
	"context"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	decisionTool = "get_decision"
	decisionID   = "DEC"
	callLife     = 7 * 24 * time.Hour
)

type preparedDecision struct {
	fired     []string
	refreshed bool
}

type subject struct {
	snapshot   eventsdb.Snapshot
	event      record.Record
	assessment record.Record
	token      string
	now        time.Time
	fired      []rows.Watch
	provenance record.Record
}

func (s *Set) prepareDecision(ctx context.Context, call contracts.ToolCall, args record.Record) (any, error) {
	snapshot, err := eventsdb.Load(ctx, s.Store, call.EventID)
	if err != nil {
		return nil, err
	}
	token := record.Str(args, "token_id")
	ready := preparedDecision{}
	fired := unusedFirings(snapshot.Watches, token)
	for _, watch := range fired {
		ready.fired = append(ready.fired, watch.WatchID)
	}
	if len(fired) == 0 {
		return ready, nil
	}
	newest, err := NewestAnalysis(ctx, s.Store, call.EventID, token, s.Clock.Now())
	if err != nil {
		return nil, err
	}
	stale, err := outdated(fired, newest)
	if err != nil || !stale {
		return ready, err
	}
	if err := s.allowTruth(ctx, snapshot.Event, []string{token}); err != nil {
		return nil, err
	}
	_, err = s.calculate(ctx, snapshot, []string{token}, timeprec.MinuteFloor(s.Clock.Now()))
	ready.refreshed = true
	return ready, err
}

func unusedFirings(watches []rows.Watch, token string) []rows.Watch {
	return slices.DeleteFunc(ofToken(watches, token), func(watch rows.Watch) bool {
		return watch.Status != rows.WatchFired || watch.ConsumedAt != nil || watch.FiredAt == nil
	})
}

func ofToken(watches []rows.Watch, token string) []rows.Watch {
	return slices.DeleteFunc(slices.Clone(watches), func(watch rows.Watch) bool {
		return watch.Kind != rows.WatchMetric || watch.TokenID == nil || *watch.TokenID != token
	})
}

func outdated(fired []rows.Watch, newest *rows.Analysis) (bool, error) {
	for _, watch := range fired {
		if newest != nil && !watch.FiredAt.After(newest.Cutoff) {
			continue
		}
		expression, err := condexpr.Parse(watch.Expr)
		if err != nil {
			return false, err
		}
		if len(expression.Requirements()) > 0 {
			return true, nil
		}
	}
	return false, nil
}

func (s *Set) decide(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, prepared any,
) (any, error) {
	ready := prepared.(preparedDecision)
	on, err := s.subject(ctx, tx, call, record.Str(args, "token_id"), ready.fired)
	if err != nil {
		return nil, err
	}
	if ready.refreshed && on.snapshot.Event.Beneficiaries != nil && !terminal(on.snapshot.Event) {
		if _, err := s.rank(ctx, tx, on.snapshot.Event, nil); err != nil {
			return nil, err
		}
	}
	edge, managedOnly, err := beneficiaryOf(ctx, tx, on.snapshot.Event, on.token)
	if err != nil {
		return nil, err
	}
	newest, err := NewestAnalysis(ctx, tx, call.EventID, on.token, on.now)
	if err != nil {
		return nil, err
	}
	if edge == nil || newest == nil {
		return nil, noBasis(on, edge)
	}
	open, err := openCall(ctx, tx, call.EventID, on.token)
	if err != nil {
		return nil, err
	}
	expired, err := s.expired(ctx, tx, on)
	if err != nil {
		return nil, err
	}
	basis, decision := *newest, record.Record(nil)
	if open == nil && len(expired) > 0 {
		basis, decision, err = s.freeze(ctx, tx, on, expired)
	} else {
		decision, err = s.evaluate(on, edge, basis, open, managedOnly)
	}
	if err != nil {
		return nil, err
	}
	if err := s.reconcile(ctx, tx, on, decision, open); err != nil {
		return nil, err
	}
	if err := eventsdb.SaveDecision(ctx, tx, basis.AnalysisID, record.Str(decision, "action"), decision, on.now); err != nil {
		return nil, err
	}
	return decision, s.OpsCards.Event(ctx, tx, call.EventID)
}

func (s *Set) subject(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, token string, prepared []string,
) (subject, error) {
	snapshot, err := eventsdb.Load(ctx, tx, call.EventID)
	if err != nil {
		return subject{}, err
	}
	assessment, err := AssessmentView(snapshot.Event, decisionTool)
	if err != nil {
		return subject{}, err
	}
	session, err := agentdb.Session(ctx, tx, call.SessionID)
	if err != nil {
		return subject{}, err
	}
	if session == nil {
		return subject{}, fault.Runtime("Agent session %s does not exist", call.SessionID)
	}
	event := eventdom.EventView(snapshot, eventdom.Derived{})
	event["contradictions"] = slices.DeleteFunc(ContradictionViews(snapshot), func(value any) bool {
		view, _ := value.(record.Record)
		return view["token_id"] != nil && view["token_id"] != token
	})
	return subject{
		snapshot: snapshot, event: event, assessment: assessment, token: token, now: s.Clock.Now(),
		fired: slices.DeleteFunc(unusedFirings(snapshot.Watches, token), func(watch rows.Watch) bool {
			return !slices.Contains(prepared, watch.WatchID)
		}),
		provenance: eventdom.Provenance(s.Gen.CodeVersion(), *session),
	}, nil
}

func beneficiaryOf(
	ctx context.Context, q store.Querier, event rows.Event, token string,
) (edge record.Record, managedOnly bool, err error) {
	if event.Beneficiaries == nil {
		return nil, false, nil
	}
	var former record.Record
	for _, candidate := range event.Beneficiaries.Edges {
		switch {
		case record.Str(candidate, "token_id") != token:
		case !eventdom.IsCurrent(candidate):
			if former == nil {
				former = candidate
			}
		case edge == nil || stronger(candidate, edge):
			edge = candidate
		}
	}
	if edge == nil && former != nil {
		managed, err := ManagedTokens(ctx, q, event.EventID)
		if err != nil {
			return nil, false, err
		}
		if managed[token] {
			edge, managedOnly = former, true
		}
	}
	if edge == nil {
		return nil, false, nil
	}
	return EdgeView(event.EventID, edge), managedOnly, nil
}

func stronger(a, b record.Record) bool {
	for _, better := range []func(edge record.Record) float64{
		func(edge record.Record) float64 { return weight(edge["role"] == "PRIMARY") },
		func(edge record.Record) float64 { return weight(record.Truthy(edge["credible"])) },
		func(edge record.Record) float64 { score, _ := record.Float(edge, "exposure_score"); return score },
	} {
		if left, right := better(a), better(b); left != right {
			return left > right
		}
	}
	return false
}

func weight(holds bool) float64 {
	if holds {
		return 1
	}
	return 0
}

func noBasis(on subject, edge record.Record) error {
	missing, analysed := "no Market Truth", []string{}
	if edge == nil {
		missing = "no edge"
	}
	if mapped := on.snapshot.Event.Beneficiaries; mapped != nil {
		analysed = append(analysed, mapped.AnalysisSet...)
	}
	return fault.Value("Decision for %s requires a current-map beneficiary edge and Market Truth (%s); "+
		"use a registry token_id from the analysis set: %s", pytext.Repr(on.token), missing, pytext.Repr(analysed))
}

func openCall(ctx context.Context, q store.Querier, eventID, token string) (*rows.Call, error) {
	calls, err := eventsdb.OpenCalls(ctx, q, eventID)
	var latest *rows.Call
	for i, call := range calls {
		if call.TokenID == token && (latest == nil || call.OpenedAt.After(latest.OpenedAt)) {
			latest = &calls[i]
		}
	}
	return latest, err
}

func callView(call *rows.Call) record.Record {
	if call == nil {
		return nil
	}
	view := record.Record{
		"call_id": call.CallID, "event_id": call.EventID, "token_id": call.TokenID, "status": "OPEN",
		"opened_at": timeprec.ISO(call.OpenedAt), "entry_ref_price": nil, "invalidation_price": nil,
	}
	if call.EntryPrice != nil {
		view["entry_ref_price"] = call.EntryPrice.String()
	}
	if call.InvalidationPrice != nil {
		view["invalidation_price"] = call.InvalidationPrice.String()
	}
	return view
}

func (s *Set) evaluate(
	on subject, edge record.Record, analysis rows.Analysis, open *rows.Call, managedOnly bool,
) (record.Record, error) {
	truth := TruthView(analysis)
	fired := make([]record.Record, len(on.fired))
	for i, watch := range on.fired {
		fired[i] = eventdom.WatchView(watch)
	}
	decision, err := s.Engine.Evaluate(contracts.DecisionInput{
		Event: on.event, Assessment: on.assessment, Beneficiary: edge, MarketTruth: truth, OpenCall: callView(open),
		Conditions: fired,
	})
	if err != nil {
		return nil, err
	}
	if managedOnly {
		decision["management_only"] = true
		if open == nil {
			decision["actionable"], decision["removed_from_analysis"] = false, true
		}
	}
	if decision["dec_id"] == nil {
		decision["dec_id"] = s.IDs.NewID(decisionID)
	}
	if _, given := decision["trade_reasons"]; !given {
		decision["trade_reasons"] = []any{}
		if record.Truthy(decision["trade_rule"]) {
			decision["trade_reasons"] = []any{decision["trade_rule"]}
		}
	}
	unresolved := []any{}
	for _, value := range record.List(on.event, "contradictions") {
		if view, ok := value.(record.Record); ok {
			unresolved = append(unresolved, view["contradiction_id"])
		}
	}
	decision["event_id"], decision["token_id"] = on.snapshot.Event.EventID, on.token
	decision["market_truth_id"], decision["mta_id"] = analysis.AnalysisID, analysis.AnalysisID
	decision["contradictions"] = unresolved
	cutoff, err := timeprec.Propagate(truth, "cutoff", timeprec.PropagateOptions{})
	if err != nil {
		return nil, err
	}
	cutoff.Into(decision, "cutoff")
	timeprec.CollectionClock(on.now).Into(decision, "calculated_at")
	addProvenance(decision, on.provenance)
	return decision, setPrices(decision, truth)
}

func addProvenance(decision, provenance record.Record) {
	merged := record.CloneRecord(record.Map(decision, "provenance"))
	if merged == nil {
		merged = record.Record{}
	}
	for key, value := range provenance {
		merged[key] = value
	}
	decision["provenance"] = merged
}

func setPrices(decision, truth record.Record) error {
	relative := record.Map(truth, "relative")
	anchor := record.Path(relative, "anchor", "ref_price")
	entry, given := relative["entry_ref_price"]
	if !given {
		entry = anchor
	}
	if entry == nil || anchor == nil {
		return nil
	}
	from, err := pydec.Parse(record.PyStr(anchor))
	if err != nil {
		return err
	}
	at, err := pydec.Parse(record.PyStr(entry))
	if err != nil {
		return err
	}
	decision["entry_ref_price"], decision["invalidation_price"] = record.PyStr(entry), pydec.Min(from, at).String()
	return nil
}
