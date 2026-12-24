package market

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type order struct {
	EventID    string     `json:"event_id"`
	TokenID    string     `json:"token_id"`
	ActiveFrom time.Time  `json:"active_from"`
	ExpiresAt  *time.Time `json:"expires_at"`
}

func knownOrders(orders []order, tokenID string, cutoff time.Time) []rows.Target {
	var found []rows.Target
	for _, o := range orders {
		if o.TokenID == tokenID && !o.ActiveFrom.After(cutoff) {
			found = append(found, rows.Target{EventID: o.EventID, TokenID: o.TokenID, ActiveFrom: o.ActiveFrom, ExpiresAt: o.ExpiresAt})
		}
	}
	slices.SortFunc(found, func(a, b rows.Target) int { return b.ActiveFrom.Compare(a.ActiveFrom) })
	return found
}

func TestParity(t *testing.T) {
	golden.Run(t, "testdata/golden/registry.jsonl.gz", map[string]func(golden.Case) (any, error){
		"registry_views": func(c golden.Case) (any, error) { return registryViews(t, c.Args) },
		"capture_views":  func(c golden.Case) (any, error) { return captureViews(t, c.Args) },
	}, golden.CompareOptions{Ignore: []string{"tier_basis", "hot_events"}, IntEqFloat: true})
}

func registryViews(t *testing.T, raw []byte) (any, error) {
	var args struct {
		Documents record.Record `json:"documents"`
		Tokens    []string      `json:"tokens"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	r, err := loadRegistry(generationOf(t, settings(false), args.Documents))
	if err != nil {
		return nil, err
	}
	views := record.Record{}
	for _, token := range args.Tokens {
		own, peers := []any{}, []any{}
		for _, i := range r.own(token) {
			own = append(own, []any{i.id, i.key})
		}
		for _, i := range r.peers(token) {
			peers = append(peers, i.id)
		}
		semantics := r.semanticsOf(slices.Concat(r.own(token), r.peers(token)))
		if len(args.Tokens) > 5 {
			for n, row := range semantics {
				semantics[n] = []any{row.(record.Record)["instrument_id"], row.(record.Record)["metric_key"]}
			}
		}
		views[token] = record.Record{"own": own, "peers": peers, "semantics": semantics}
	}
	return views, nil
}

func captureViews(t *testing.T, raw []byte) (any, error) {
	var args struct {
		Documents record.Record            `json:"documents"`
		Orders    []order                  `json:"orders"`
		Streams   []captureapi.StreamState `json:"streams"`
		Asked     [][2]string              `json:"asked"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	h := newHarness(t, offlineStore(), offlineSeries(t), generationOf(t, settings(false), args.Documents))
	h.server.streams = args.Streams
	live, answered := h.streams(testkit.Context(t))
	if !answered {
		t.Fatal("the capture service did not answer")
	}
	views := []any{}
	for _, asked := range args.Asked {
		cutoff, err := time.Parse(time.RFC3339, asked[1])
		if err != nil {
			return nil, err
		}
		at := tierAt(knownOrders(args.Orders, asked[0], cutoff), cutoff)
		views = append(views, h.registry.captureMetadata(h.gen, asked[0], cutoff, at, live))
	}
	return views, nil
}
