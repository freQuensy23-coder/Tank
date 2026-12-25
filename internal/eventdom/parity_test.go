package eventdom_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
)

const vectors = "testdata/golden/events.jsonl.gz"

func now() time.Time { return time.Date(2026, time.December, 24, 0, 0, 0, 0, time.UTC) }

func ptr[T any](v T) *T { return &v }

func arguments(c golden.Case, targets ...any) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(c.Args, &raw); err != nil {
		return err
	}
	for i, target := range targets {
		if err := json.Unmarshal(raw[i], target); err != nil {
			return err
		}
	}
	return nil
}

func TestParity_EventRules(t *testing.T) {
	golden.Run(t, vectors, map[string]func(golden.Case) (any, error){
		"apply_reading":  applyReading,
		"recorded_event": recordedEvent,
	}, golden.CompareOptions{})
}

type claimInput struct {
	ID         string          `json:"claim_id"`
	Type       string          `json:"type"`
	State      *string         `json:"state_claim"`
	Verified   bool            `json:"verified"`
	Evidence   []rows.Citation `json:"evidence"`
	Dependency *struct {
		Scope    string   `json:"scope"`
		TokenIDs []string `json:"token_ids"`
		ClaimIDs []string `json:"claim_ids"`
	} `json:"approval_dependency"`
}

func (c claimInput) fact() rows.Fact {
	return rows.Fact{ID: c.ID, Type: c.Type, State: c.State, Verified: c.Verified, Evidence: c.Evidence, Object: "Vote"}
}

func applyReading(c golden.Case) (any, error) {
	var event struct {
		Stage     string         `json:"stage"`
		Verified  bool           `json:"verified"`
		Lifecycle rows.Lifecycle `json:"lifecycle"`
	}
	var link rows.EvidenceLink
	var claims, known []claimInput
	if err := arguments(c, &event, &link, &claims, &known); err != nil {
		return nil, err
	}
	thesis := eventdom.Thesis{
		Approvals:  map[string]eventdom.Approval{},
		Registered: map[string]bool{"world:WLD": true, "aave:AAVE": true},
	}
	for _, claim := range known {
		thesis.Known = append(thesis.Known, claim.fact())
	}
	reading := rows.Reading{ReadingID: "OBS-NEW", Link: link, CreatedAt: now()}
	for i, claim := range claims {
		reading.Facts = append(reading.Facts, claim.fact())
		if d := claim.Dependency; d != nil {
			thesis.Approvals[eventdom.FactID("OBS-NEW", i+1)] = eventdom.Approval{
				Scope: d.Scope, TokenIDs: d.TokenIDs, FactIDs: d.ClaimIDs,
			}
		}
	}
	after, err := eventdom.ApplyReadingWith(rows.Event{
		Stage: event.Stage, StageVerified: event.Verified, Lifecycle: event.Lifecycle,
	}, &reading, thesis)
	if err != nil {
		return nil, err
	}
	written := []any{}
	for _, c := range reading.Contradictions {
		written = append(written, record.Record{
			"type": c.Severity, "description": c.Text, "evidence": c.FactIDs, "token_id": c.TokenID,
		})
	}
	return record.Record{
		"stage": after.Stage, "verified": after.StageVerified, "marker": after.NegativeMarker,
		"lifecycle": string(after.Lifecycle), "changed": reading.StageAfter != nil, "contradictions": written,
	}, nil
}

func recordedEvent(c golden.Case) (any, error) {
	var x struct {
		Statement string        `json:"statement"`
		Certainty string        `json:"certainty"`
		Reason    string        `json:"certainty_reason"`
		Entities  []rows.Entity `json:"entities"`
		TokenIDs  []string      `json:"token_ids"`
		EventTime struct {
			Value *time.Time `json:"value"`
		} `json:"event_time"`
		PublicAt struct {
			Value *time.Time `json:"value"`
			Basis string     `json:"basis"`
		} `json:"public_at"`
		Freshness string       `json:"freshness"`
		Claims    []claimInput `json:"claims"`
		Milestone *struct {
			Kind     string    `json:"kind"`
			DueAt    time.Time `json:"due_at"`
			SourceID string    `json:"source_id"`
		} `json:"next_milestone"`
	}
	if err := arguments(c, &x); err != nil {
		return nil, err
	}
	reading := rows.Reading{ReadingID: "OBS-1", Link: rows.LinkOrigin, PublicBasis: &x.PublicAt.Basis, CreatedAt: now()}
	for _, claim := range x.Claims {
		reading.Facts = append(reading.Facts, claim.fact())
	}
	event, err := eventdom.ApplyReading(rows.Event{
		Statement: x.Statement, TokenIDs: x.TokenIDs, Entities: x.Entities, Lifecycle: rows.LifecycleOpen,
		Stage: "RUMOR", Certainty: x.Certainty, CertaintyReason: &x.Reason, Freshness: &x.Freshness,
		EventTime: x.EventTime.Value, PublicAt: x.PublicAt.Value, KnownAt: now().Add(-12 * time.Hour),
	}, &reading)
	if err != nil {
		return nil, err
	}
	snapshot := eventsdb.Snapshot{Event: event, Readings: []rows.Reading{reading}}
	if x.Milestone != nil {
		snapshot.Watches = []rows.Watch{{
			Kind: rows.WatchMilestone, Status: rows.WatchArmed, Text: x.Milestone.Kind,
			DueAt: &x.Milestone.DueAt, SourceID: &x.Milestone.SourceID,
		}}
	}
	view := eventdom.EventView(snapshot, eventdom.Derived{})
	proven := []int{}
	for _, id := range record.Strings(view, "certainty_evidence_claims") {
		_, n, _ := eventdom.ParseFactID(id)
		proven = append(proven, n)
	}
	view["certainty_evidence"] = proven
	if _, shown := view["negative_marker"]; !shown {
		view["negative_marker"] = nil
	}
	delete(view, "certainty_evidence_claims")
	delete(view, "event_id")
	delete(view, "lifecycle")
	return view, nil
}
