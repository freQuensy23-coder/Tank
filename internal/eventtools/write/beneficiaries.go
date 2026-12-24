package write

import (
	"context"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	noSecondary = "No SECONDARY edge satisfies the credibility requirements in §4.7."

	mostSecondary = 4
	mostLosers    = 2
)

func layers() []string {
	return []string{
		"ISSUER_PRODUCT", "VENUE_DEX", "SETTLEMENT_L1_L2", "LIQUIDITY_EXECUTION", "LENDING_COLLATERAL", "ORACLE_DATA",
		"INTEROPERABILITY", "CUSTODY_COMPLIANCE",
	}
}

func (s *Set) setBeneficiaries(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	snapshot, err := eventsdb.Load(ctx, tx, call.EventID)
	if err != nil {
		return nil, err
	}
	event, now := snapshot.Event, s.Clock.Now()
	mapped, err := s.mapped(event, eventdom.Claims(snapshot), args, now)
	if err != nil {
		return nil, err
	}
	shown := shownMap(event.EventID, mapped)
	before := rows.Beneficiaries{}
	if event.Beneficiaries != nil {
		before = *event.Beneficiaries
	}
	refs, err := references(ctx, tx, snapshot)
	if err != nil {
		return nil, err
	}
	mapped = eventdom.Retain(before, mapped, refs)
	mentioned := eventdom.Mentioned(event)
	event.Beneficiaries = &mapped
	if err := eventsdb.Save(ctx, tx, eventdom.WithTokens(event, mentioned)); err != nil {
		return nil, err
	}
	return shown, s.OpsCards.Event(ctx, tx, event.EventID)
}

func (s *Set) mapped(
	event rows.Event, claims []rows.Fact, args record.Record, now time.Time,
) (rows.Beneficiaries, error) {
	chains := map[string]record.Record{}
	if event.Assessment != nil {
		for _, chain := range event.Assessment.CaptureChains {
			chains[record.Str(chain, "token_id")] = chain
		}
	}
	known := factsByID(claims)
	edges := []record.Record{}
	for _, given := range records(args, "edges") {
		edge, err := s.edge(given, event.Stage, known, chains)
		if err != nil {
			return rows.Beneficiaries{}, err
		}
		edges = append(edges, edge)
	}
	analysed, secondary := analysisSet(edges)
	edges = append(edges, s.compatible(event, edges)...)
	described, err := describeLayers(edges, args)
	if err != nil {
		return rows.Beneficiaries{}, err
	}
	found := rows.Beneficiaries{
		MappedAt: timeprec.ISO(now), Layers: described, AnalysisSet: analysed, Edges: edges,
	}
	if !secondary {
		found.NoCredibleSecondaryReason = pointer(noSecondary)
		if reason := record.Str(args, "no_credible_secondary_reason"); reason != "" {
			found.NoCredibleSecondaryReason = &reason
		}
	}
	return found, nil
}

func analysisSet(edges []record.Record) (tokens []string, secondary bool) {
	pick := func(role, flag string, weight func(edge record.Record) float64, most int) []record.Record {
		chosen := slices.DeleteFunc(slices.Clone(edges), func(edge record.Record) bool {
			return edge["role"] != role || edge[flag] != true
		})
		if weight == nil {
			return chosen
		}
		slices.SortStableFunc(chosen, func(a, b record.Record) int {
			switch left, right := weight(a), weight(b); {
			case left > right:
				return -1
			case left < right:
				return 1
			}
			return 0
		})
		return chosen[:min(most, len(chosen))]
	}
	exposure := func(edge record.Record) float64 {
		value, _ := number(edge["exposure_score"])
		return value
	}
	captured := func(edge record.Record) float64 {
		score, _ := number(edge["capture_score"])
		return exposure(edge) * score
	}
	chosen := pick("PRIMARY", "tradable", nil, 0)
	supported := pick("SECONDARY", "credible", captured, mostSecondary)
	chosen = append(append(chosen, supported...), pick("LOSER", "tradable", exposure, mostLosers)...)
	tokens = []string{}
	for _, edge := range chosen {
		if token := record.Str(edge, "token_id"); !slices.Contains(tokens, token) {
			tokens = append(tokens, token)
		}
	}
	return tokens, len(supported) > 0
}

func (s *Set) compatible(event rows.Event, edges []record.Record) []record.Record {
	entities := map[string]bool{}
	for _, entity := range event.Entities {
		entities[entity.EntityID] = true
	}
	mentioned := eventdom.Mentioned(event)
	covered := func(list []record.Record, entityID, layer string) bool {
		return slices.ContainsFunc(list, func(edge record.Record) bool {
			return edge["entity_id"] == entityID && edge["layer"] == layer
		})
	}
	added := []record.Record{}
	for _, known := range s.registry.dependencies {
		var token any
		tradable, named := false, false
		if known.tokenID != nil {
			token = *known.tokenID
			tradable, named = s.registry.tradable(*known.tokenID), slices.Contains(mentioned, *known.tokenID)
		}
		if !entities[known.entityID] && !named {
			continue
		}
		for _, layer := range known.layers {
			if !slices.Contains(layers(), layer) || covered(edges, known.entityID, layer) ||
				covered(added, known.entityID, layer) {
				continue
			}
			added = append(added, record.Record{
				"edge_id": s.IDs.NewID(rows.PrefixEdge), "entity_id": known.entityID, "token_id": token, "layer": layer,
				"role": "SECONDARY", "direction": "POSITIVE", "causal_chain": known.description,
				"integration_state": integrationStates()[0], "directionality": "SOURCE_SIDE_SUPPORT",
				"exposure_score": compatibleExposure, "capture_score": nil, "capture_class": unknownCapture, "tradable": tradable,
				"edge_certainty": "LOW", "credible": false,
				"credibility_reasons": []any{"Dependency-map compatibility alone does not establish adoption or capture"},
				"evidence":            []any{},
			})
		}
	}
	return added
}

func describeLayers(edges []record.Record, args record.Record) (map[string]rows.Layer, error) {
	notes, statuses := record.Map(args, "layer_reasons"), record.Map(args, "layer_statuses")
	described := map[string]rows.Layer{}
	for _, layer := range layers() {
		ids, credible, secondary := []string{}, false, false
		for _, edge := range edges {
			if edge["layer"] != layer {
				continue
			}
			ids = append(ids, record.Str(edge, "edge_id"))
			if edge["credible"] == true {
				credible = true
				secondary = secondary || edge["role"] == "SECONDARY"
			}
		}
		note := record.Str(notes, layer)
		if !secondary && pytext.Strip(note) == "" {
			return nil, fault.Value("Layer %s requires NONE/UNKNOWN reason for no credible SECONDARY", layer)
		}
		status := "UNKNOWN"
		if credible {
			status = "FOUND"
		} else if given := record.Str(statuses, layer); given != "" {
			status = given
		}
		described[layer] = rows.Layer{Status: status, Edges: ids, Note: &note}
	}
	return described, nil
}

func shownMap(eventID string, b rows.Beneficiaries) record.Record {
	shown := record.Record{}
	for _, name := range layers() {
		layer := b.Layers[name]
		shown[name] = record.Record{"status": layer.Status, "edges": layer.Edges, "note": *layer.Note}
	}
	var reason any
	if b.NoCredibleSecondaryReason != nil {
		reason = *b.NoCredibleSecondaryReason
	}
	return record.Record{
		"event_id": eventID, "cutoff": b.MappedAt, "layers": shown, "no_credible_secondary_reason": reason,
		"analysis_set": b.AnalysisSet,
	}
}

func references(ctx context.Context, q store.Querier, s eventsdb.Snapshot) (eventdom.References, error) {
	refs := eventdom.References{
		OpenCallTokens: map[string]bool{}, LiveWatchTokens: map[string]bool{}, CardTokens: map[string]bool{},
	}
	calls, err := eventsdb.OpenCalls(ctx, q, s.Event.EventID)
	if err != nil {
		return refs, err
	}
	for _, call := range calls {
		refs.OpenCallTokens[call.TokenID] = true
	}
	for _, watch := range s.Watches {
		if watch.TokenID != nil &&
			(watch.Status == rows.WatchArmed || watch.Status == rows.WatchFired && watch.ConsumedAt == nil) {
			refs.LiveWatchTokens[*watch.TokenID] = true
		}
	}
	cards, err := eventsdb.Cards(ctx, q, s.Event.EventID)
	if err != nil {
		return refs, err
	}
	for _, card := range cards {
		for _, token := range card.TokenIDs {
			refs.CardTokens[token] = true
		}
	}
	return refs, nil
}
