//go:build integration

package queue_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/queue"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

func TestPort_queue_namespaced_idempotency_concurrency_priority(t *testing.T) {
	b := setup(t)
	var mu sync.Mutex
	var group sync.WaitGroup
	ids, made := map[string]bool{}, 0
	for range 10 {
		group.Go(func() {
			job, created, err := b.queue.Enqueue(b.ctx, b.store, queue.Request{Kind: queue.FilterItem, IdemKey: "i", Priority: 1, MaxAttempts: 3})
			if err != nil {
				b.Error(err)
			}
			mu.Lock()
			defer mu.Unlock()
			ids[job.ID()] = true
			if created {
				made++
			}
		})
	}
	group.Wait()
	if len(ids) != 1 || made != 1 {
		t.Fatalf("%d jobs, %d created", len(ids), made)
	}
	routed := b.add(queue.Request{Kind: queue.RouteItem, IdemKey: "i"})
	first := b.claims(routed)
	if claimed := b.together(5); claimed[queue.FilterItem] != 1 || len(claimed) != 1 {
		t.Fatalf("claimed %v", claimed)
	}
	b.finish(first)
	again, created, err := b.queue.Enqueue(b.ctx, b.store, queue.Request{Kind: queue.RouteItem, IdemKey: "i", MaxAttempts: 3})
	b.must(err)
	if created || again.Status() != queue.Done || again.ID() != routed.ID() {
		t.Fatalf("created=%v job=%v", created, again.Doc)
	}
}

func TestPort_queue_expiry_retry_recovery(t *testing.T) {
	b := setup(t)
	expired := b.add(queue.Request{Kind: custom, IdemKey: "expired", ExpiresAt: after(-time.Second)})
	delayed := b.add(queue.Request{Kind: custom, IdemKey: "delayed", RunAfter: after(time.Hour)})
	retry := b.add(queue.Request{Kind: custom, IdemKey: "retry", MaxAttempts: 2})
	first := b.claims(retry)
	failed, err := b.queue.Fail(b.ctx, first, "temporary", 0)
	b.must(err)
	if failed.Status() != queue.Queued || failed.LastError() != "temporary" || failed.Doc["finished_at_prec_reason"] != "PENDING" {
		t.Fatalf("failed %v", failed.Doc)
	}
	if second := b.claims(retry); second.Attempts() != 2 {
		t.Fatalf("%d attempts", second.Attempts())
	}
	_, err = b.queue.RecoverAll(b.ctx)
	b.must(err)
	if waiting := b.status(retry, queue.Queued); waiting.Doc["recovery_at_prec"] != "COLLECTION_ONLY" {
		t.Fatalf("recovered %v", waiting.Doc)
	}
	recovered := b.claims(retry)
	if recovered.Attempts() != 2 {
		t.Fatalf("%d attempts after recovery", recovered.Attempts())
	}
	late, err := b.queue.Fail(b.ctx, first, "a late write of the first attempt", time.Second)
	b.must(err)
	if !record.Equal(b.read(retry).Doc, recovered.Doc) || !record.Equal(late.Doc, recovered.Doc) {
		t.Fatal("a late write changed the job")
	}
	b.must(b.queue.Complete(b.ctx, first, "late"))
	b.must(b.queue.Defer(b.ctx, first, &queue.Deferred{NotBefore: *after(0)}))
	_, err = b.queue.Expire(b.ctx, first)
	b.must(err)
	if !record.Equal(b.read(retry).Doc, recovered.Doc) {
		t.Fatal("a late settlement changed the job")
	}
	_, err = b.queue.Fail(b.ctx, recovered, "actual final failure", time.Second)
	b.must(err)
	if final := b.status(retry, queue.Failed); final.Doc["finished_at_prec"] != "COLLECTION_ONLY" || final.LastError() != "actual final failure" {
		t.Fatalf("final %v", final.Doc)
	}
	b.status(expired, queue.Expired)
	b.status(delayed, queue.Queued)
	b.nothing()
}

func TestPort_fresh_sql_lifecycle_clock_and_retry_precision(t *testing.T) {
	b := setup(t)
	job := b.add(queue.Request{Kind: custom, IdemKey: "clock"})
	b.must(b.queue.Complete(b.ctx, b.claims(job), record.Record{"n": 1}))
	done := b.status(job, queue.Done)
	if value, present := done.Result(); !present || !record.Equal(value, record.Record{"n": 1}) {
		t.Fatalf("result %v", value)
	}
	rows, err := b.store.List(b.ctx, model.Jobs, store.Filter{"status": "DONE", "finished_at_prec": "COLLECTION_ONLY"}, 10)
	b.must(err)
	if len(rows) != 1 || rows[0]["created_at_prec"] != "COLLECTION_ONLY" {
		t.Fatalf("rows %v", rows)
	}
}

func TestExpiredJobFailsAsExpired(t *testing.T) {
	b := setup(t)
	job := b.claims(b.add(queue.Request{Kind: custom, IdemKey: "x", ExpiresAt: after(time.Hour)}))
	moved := queue.New(b.store, clock.NewFake(now().Add(2*time.Hour)), clock.NewSeqIDs(), nil)
	failed, err := moved.Fail(b.ctx, job, "OSError", time.Second)
	b.must(err)
	if failed.Status() != queue.Expired || failed.Doc["finished_at"] == nil {
		t.Fatalf("failed %v", failed.Doc)
	}
	other := b.claims(b.add(queue.Request{Kind: custom, IdemKey: "y"}))
	expired, err := b.queue.Expire(b.ctx, other)
	b.must(err)
	if expired.Status() != queue.Expired || expired.Doc["finished_at_prec"] != "COLLECTION_ONLY" {
		t.Fatalf("expired %v", expired.Doc)
	}
}

func TestDeferReturnsTheAttemptAndKeepsMarkers(t *testing.T) {
	b := setup(t)
	job := b.claims(b.add(queue.Request{Kind: queue.Deliver, IdemKey: "d"}))
	b.must(b.queue.Mark(b.ctx, b.store, job.ID(), record.Record{"sent_part": 1}))
	b.must(b.queue.Defer(b.ctx, job, &queue.Deferred{NotBefore: *after(-time.Second), Set: record.Record{"deferred_by": "outbox"}}))
	waiting := b.status(job, queue.Queued)
	if waiting.Attempts() != 0 || record.PyStr(waiting.Doc["sent_part"]) != "1" || waiting.Doc["deferred_by"] != "outbox" {
		t.Fatalf("deferred %v", waiting.Doc)
	}
	again := b.claims(job)
	b.finish(again)
	if done := b.status(job, queue.Done); done.Attempts() != 1 || record.PyStr(done.Doc["sent_part"]) != "1" {
		t.Fatalf("done %v", done.Doc)
	}
	err := b.queue.Defer(b.ctx, again, &queue.Deferred{})
	if fault.KindOf(err) != string(fault.ValueError) {
		t.Fatal(err)
	}
}

func TestMissingJobs(t *testing.T) {
	b := setup(t)
	missing := queue.Job{Doc: record.Record{"job_id": "JOB-absent", "run_after": nil}}
	_, failed := b.queue.Fail(b.ctx, missing, "x", 0)
	_, read := b.queue.Get(b.ctx, b.store, "JOB-absent")
	for name, err := range map[string]error{
		"complete": b.queue.Complete(b.ctx, missing, nil), "fail": failed, "get": read,
		"mark": b.queue.Mark(b.ctx, b.store, "JOB-absent", record.Record{}),
	} {
		if fault.KindOf(err) != string(fault.KeyError) {
			t.Errorf("%s: %v", name, err)
		}
	}
	b.must(b.queue.Defer(b.ctx, missing, &queue.Deferred{NotBefore: *after(0)}))
	b.must(b.queue.RequeueInterrupted(b.ctx, "JOB-absent"))
}

func TestRequeueInterruptedReturnsARunningJobOnly(t *testing.T) {
	b := setup(t)
	job := b.claims(b.add(queue.Request{Kind: custom, IdemKey: "x"}))
	b.must(b.queue.RequeueInterrupted(b.ctx, job.ID()))
	waiting := b.status(job, queue.Queued)
	if waiting.Attempts() != 0 || waiting.Doc["interruption_reason"] != "CONTROLLED_GENERATION_STOP" || waiting.Doc["interrupted_at_prec"] != "COLLECTION_ONLY" {
		t.Fatalf("interrupted %v", waiting.Doc)
	}
	b.must(b.queue.RequeueInterrupted(b.ctx, job.ID()))
	if !record.Equal(b.read(job).Doc, waiting.Doc) {
		t.Fatal("a queued job was changed")
	}
	if again := b.claims(job); again.Attempts() != 1 {
		t.Fatalf("%d attempts", again.Attempts())
	}
}

func TestRecoveryExpiresOverdueJobs(t *testing.T) {
	b := setup(t)
	overdue := b.claims(b.add(queue.Request{Kind: custom, IdemKey: "overdue", ExpiresAt: after(time.Hour)}))
	past := record.Record{}
	after(-time.Minute).Into(past, "expires_at")
	b.must(b.queue.Mark(b.ctx, b.store, overdue.ID(), past))
	recovered, err := b.queue.RecoverAll(b.ctx)
	b.must(err)
	if recovered != 1 {
		t.Fatalf("%d recovered", recovered)
	}
	b.status(overdue, queue.Expired)
	b.nothing()
}

func TestEnqueueJoinsTheTransactionOfItsCaller(t *testing.T) {
	b := setup(t)
	stop := errors.New("stop")
	err := b.store.InTx(b.ctx, func(ctx context.Context, tx store.Tx) error {
		_, created, err := b.queue.Enqueue(ctx, tx, queue.Request{Kind: custom, IdemKey: "x", MaxAttempts: 1})
		b.must(err)
		if !created {
			t.Error("the job was not created")
		}
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
	b.nothing()
	b.claims(b.add(queue.Request{Kind: custom, IdemKey: "x"}))
}

func TestEnqueueAgentMessage(t *testing.T) {
	b := setup(t)
	fields := record.Record{"item_id": "i", "kind": "ignored"}
	for range 2 {
		b.must(b.queue.EnqueueAgentMessage(b.ctx, b.store, "EVT-1", "NEW_ITEM", "i", fields))
	}
	job := b.claim()
	b.nothing()
	want := record.Record{"item_id": "i", "kind": "NEW_ITEM", "event_id": "EVT-1"}
	if job.Kind() != queue.AgentMessage || job.IdemKey() != "EVT-1:NEW_ITEM:i" || job.Priority() != 1 || job.MaxAttempts() != 3 || !record.Equal(job.Payload(), want) {
		t.Fatalf("job %v", job.Doc)
	}
	if fields["kind"] != "ignored" || len(fields) != 2 {
		t.Fatal("the fields of the caller changed")
	}
}

func TestWaitReturnsTheFinishedJobOrTimesOut(t *testing.T) {
	b := setup(t)
	job := b.claims(b.add(queue.Request{Kind: custom, IdemKey: "x"}))
	last, err := b.queue.Wait(b.ctx, job.ID(), 0)
	if fault.KindOf(err) != string(fault.TimeoutError) || last.Status() != queue.Running {
		t.Fatalf("%v %v", last.Doc, err)
	}
	type outcome struct {
		job queue.Job
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		finished, err := b.queue.Wait(b.ctx, job.ID(), 20*time.Second)
		done <- outcome{finished, err}
	}()
	b.must(b.queue.Complete(b.ctx, job, "ok"))
	got := <-done
	b.must(got.err)
	if value, _ := got.job.Result(); got.job.Status() != queue.Done || value != "ok" {
		t.Fatalf("job %v", got.job.Doc)
	}
}
