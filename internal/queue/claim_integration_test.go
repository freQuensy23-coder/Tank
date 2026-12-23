//go:build integration

package queue_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/queue"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func (b *bench) series(kind queue.Kind, count, priority int) []queue.Job {
	b.Helper()
	jobs := make([]queue.Job, count)
	for n := range jobs {
		jobs[n] = b.add(queue.Request{Kind: kind, IdemKey: fmt.Sprintf("%s-%d", kind, n), Priority: priority})
	}
	return jobs
}

func TestPort_one_market_truth_is_admitted_before_snapshot_loading(t *testing.T) {
	b := setup(t)
	truths := b.series(queue.RunMarketTruth, 3, 0)
	delivery := b.add(queue.Request{Kind: queue.Deliver, IdemKey: "d", Priority: 3})
	first := b.claims(truths[0])
	b.claims(delivery)
	b.nothing()
	for _, job := range truths[1:] {
		if pending := b.status(job, queue.Queued); pending.Attempts() != 0 {
			t.Fatalf("%d attempts", pending.Attempts())
		}
	}
	b.finish(first)
	b.claims(truths[1])
}

func TestPort_concurrent_claims_respect_the_caps(t *testing.T) {
	for _, kind := range []queue.Kind{queue.RunMarketTruth, queue.ReactionCapture} {
		t.Run(string(kind), func(t *testing.T) {
			b := setup(t)
			b.series(kind, 6, 0)
			b.series(queue.Deliver, 3, 3)
			if claimed := b.together(8); claimed[kind] != 1 || claimed[queue.Deliver] != 3 || len(claimed) != 2 {
				t.Fatalf("claimed %v", claimed)
			}
		})
	}
}

func TestPort_restart_reclaims_market_truths_without_readmitting_all_snapshots(t *testing.T) {
	b := setup(t)
	jobs := b.series(queue.RunMarketTruth, 3, 0)
	for _, job := range jobs {
		b.must(b.queue.Mark(b.ctx, b.store, job.ID(), record.Record{"status": "RUNNING", "attempts": 1}))
	}
	recovered, err := b.queue.RecoverAll(b.ctx)
	b.must(err)
	if recovered != 3 {
		t.Fatalf("%d recovered", recovered)
	}
	for _, job := range jobs[:2] {
		claimed := b.claims(job)
		if claimed.Attempts() != 1 {
			t.Fatalf("%d attempts", claimed.Attempts())
		}
		b.nothing()
		b.finish(claimed)
	}
}

func TestPort_one_reaction_capture_runs_at_a_time_and_other_jobs_do_not_wait(t *testing.T) {
	b := setup(t)
	captures := b.series(queue.ReactionCapture, 3, 0)
	other := b.add(queue.Request{Kind: queue.Deliver, IdemKey: "d", Priority: 3})
	first := b.claims(captures[0])
	b.claims(other)
	b.nothing()
	b.finish(first)
	b.claims(captures[1])
}

func TestPort_due_captures_are_claimed_earliest_expiry_first(t *testing.T) {
	b := setup(t)
	slack := b.add(queue.Request{Kind: queue.ReactionCapture, IdemKey: "slack", Priority: 2, RunAfter: after(-30 * time.Minute), ExpiresAt: after(5 * time.Hour)})
	urgent := b.add(queue.Request{Kind: queue.ReactionCapture, IdemKey: "urgent", Priority: 2, RunAfter: after(-5 * time.Minute), ExpiresAt: after(20 * time.Minute)})
	b.finish(b.claims(urgent))
	b.claims(slack)
}

func TestPort_due_checkpoint_captures_are_claimed_before_automatic_revisions(t *testing.T) {
	b := setup(t)
	revision := b.add(queue.Request{
		Kind: queue.ReactionCapture, IdemKey: "revision", Payload: record.Record{"automatic_revision": true, "change_id": "c1"},
		Priority: 2, RunAfter: after(-3 * time.Hour), ExpiresAt: after(30 * time.Minute),
	})
	checkpoint := b.add(queue.Request{
		Kind: queue.ReactionCapture, IdemKey: "checkpoint", Payload: record.Record{"checkpoint": "POST_15M"},
		Priority: 2, RunAfter: after(-time.Minute), ExpiresAt: after(6 * time.Hour),
	})
	other := b.add(queue.Request{Kind: queue.EvalConditions, IdemKey: "other", Priority: 2})
	first := b.claims(checkpoint)
	b.claims(other)
	b.finish(first)
	b.claims(revision)
}

func TestPort_captures_yield_to_event_analysis_unless_near_expiry(t *testing.T) {
	b := setup(t)
	truth := b.claims(b.add(queue.Request{Kind: queue.RunMarketTruth, IdemKey: "t", Priority: 1}))
	slack := b.add(queue.Request{Kind: queue.ReactionCapture, IdemKey: "slack", ExpiresAt: after(5 * time.Hour)})
	b.claims(b.add(queue.Request{Kind: queue.Deliver, IdemKey: "d", Priority: 3}))
	b.nothing()
	b.nothing()
	const line = "deferring 1 due REACTION_CAPTURE behind event analysis: analysis job running or due"
	if text := b.log.String(); strings.Count(text, line) != 1 {
		t.Fatalf("log %s", text)
	}
	urgent := b.claims(b.add(queue.Request{Kind: queue.ReactionCapture, IdemKey: "urgent", ExpiresAt: after(10 * time.Minute)}))
	b.finish(urgent)
	b.finish(truth)
	b.claims(slack)
}

func TestPort_captures_wait_for_a_fresh_event_card(t *testing.T) {
	b := setup(t)
	at := *after(-2 * time.Minute)
	event := record.Record{
		"event_id": "e", "statement": "Synthetic.", "theme_tags": []any{}, "public_at": nil, "public_at_basis": "SYNTHETIC_FIXTURE",
		"freshness": "FRESH", "event_state": "RUMOR", "state_verified": false, "certainty": "HIGH", "timing_confidence": "HIGH",
		"best_source_class": "PRIMARY", "lifecycle": "DETECTED",
	}
	at.Into(event, "known_to_us_at")
	event["public_at"], event["public_at_precision"] = event["known_to_us_at"], "EXACT"
	b.put(model.Events, "e", event)
	capture := b.add(queue.Request{Kind: queue.ReactionCapture, IdemKey: "c", ExpiresAt: after(5 * time.Hour)})
	b.nothing()
	if text := b.log.String(); !strings.Contains(text, "behind event analysis: event without FULL card") {
		t.Fatalf("log %s", text)
	}
	b.put(model.Alerts, "a:1", record.Record{
		"alert_id": "a", "version": 1, "event_id": "e", "kind": "FULL", "generated_at": event["known_to_us_at"], "card_text": "Synthetic.",
		"card_struct": record.Record{}, "decisions": []any{}, "evidence_bundle_id": strings.Repeat("a", 64),
		"config_version": "c", "code_version": "c", "model_id": "m", "prompt_version": "p",
	})
	b.claims(capture)
}

func TestPort_late_deliver_claim_is_logged_with_type_and_wait(t *testing.T) {
	b := setup(t)
	b.claims(b.add(queue.Request{Kind: queue.Deliver, IdemKey: "prompt"}))
	if text := b.log.String(); strings.Contains(text, "type DELIVER") {
		t.Fatalf("a prompt claim was logged: %s", text)
	}
	late := b.claims(b.add(queue.Request{Kind: queue.Deliver, IdemKey: "late", RunAfter: after(-7 * time.Second)}))
	text := b.log.String()
	if !strings.Contains(text, "type DELIVER, first claimed 7.") || !strings.Contains(text, "s after run_after") {
		t.Fatalf("log %s", text)
	}
	_, err := b.queue.Fail(b.ctx, late, "OSError", -10*time.Second)
	b.must(err)
	b.claims(late)
	if again := b.log.String(); again != text {
		t.Fatalf("a retry was logged as late: %s", again)
	}
}

type node struct {
	Type     string `json:"Node Type"`
	Relation string `json:"Relation Name"`
	Alias    string `json:"Alias"`
	Plans    []node `json:"Plans"`
}

func (n node) jobs() []node {
	var found []node
	if n.Relation == "jobs" {
		found = append(found, n)
	}
	for _, child := range n.Plans {
		found = append(found, child.jobs()...)
	}
	return found
}

func (b *bench) clone(job queue.Job, copies int, kinds ...string) {
	b.Helper()
	_, err := b.store.Exec(b.ctx, `INSERT INTO ops.jobs SELECT (jsonb_populate_record(j, jsonb_build_object(
		'storage_key', j.storage_key || '-' || g, 'job_id', j.job_id || '-' || g,
		'idem_key', j.idem_key || '-' || g, 'type', (@types::text[])[g % @n::int + 1],
		'document', j.document || jsonb_build_object('job_id', j.job_id || '-' || g,
		'idem_key', j.idem_key || '-' || g, 'type', (@types::text[])[g % @n::int + 1])))).*
		FROM ops.jobs j, generate_series(1, @copies::int) g WHERE j.storage_key = @key`,
		pgx.NamedArgs{"types": kinds, "n": len(kinds), "copies": copies, "key": job.ID()})
	b.must(err)
}

func TestPort_claim_reads_ops_jobs_through_indexes_once_history_accumulates(t *testing.T) {
	b := setup(t)
	done := b.claims(b.add(queue.Request{Kind: queue.Deliver, IdemKey: "done", Priority: 3}))
	b.finish(done)
	b.clone(done, 10000, "DELIVER", "EVAL_CONDITIONS", "FILTER_ITEM", "ROUTE_ITEM", "AGENT_MESSAGE")
	truth := b.claims(b.add(queue.Request{Kind: queue.RunMarketTruth, IdemKey: "t", Priority: 1}))
	capture := b.add(queue.Request{Kind: queue.ReactionCapture, IdemKey: "c", ExpiresAt: after(5 * time.Hour)})
	b.clone(capture, 250, "REACTION_CAPTURE")
	_, err := b.store.Exec(b.ctx, "ANALYZE ops.jobs")
	b.must(err)
	rows, err := b.store.Query(b.ctx, "EXPLAIN (FORMAT JSON) "+queue.ClaimSQL, queue.ClaimArguments([]string{"REACTION_CAPTURE", "RUN_MARKET_TRUTH"}))
	b.must(err)
	text, err := pgx.CollectExactlyOneRow(rows, pgx.RowTo[[]byte])
	b.must(err)
	var plans []struct{ Plan node }
	b.must(json.Unmarshal(text, &plans))
	scans := plans[0].Plan.jobs()
	if len(scans) < 6 {
		t.Fatalf("%d scans of ops.jobs", len(scans))
	}
	for _, scan := range scans {
		if scan.Type == "Seq Scan" {
			t.Errorf("sequential scan of ops.jobs %s", scan.Alias)
		}
	}
	b.nothing()
	b.finish(truth)
	if job := b.claim(); job.Kind() != queue.ReactionCapture {
		t.Fatalf("claimed %s", job.Kind())
	}
}
