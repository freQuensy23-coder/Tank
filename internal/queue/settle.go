package queue

import (
	"context"
	"maps"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type Deferred struct {
	NotBefore timeprec.Timestamp
	Text      string
	Set       record.Record
}

func (d *Deferred) Error() string { return d.Text }

func heldBy(job, claimed Job) bool {
	return job.Status() == Running && record.Equal(job.Doc["run_after"], claimed.Doc["run_after"])
}

func (q *Queue) settle(ctx context.Context, claimed Job, edit func(job Job, now timeprec.Timestamp) error) (Job, error) {
	return change(ctx, q.store, claimed.ID(), func(job Job) (bool, error) {
		if job.Doc == nil {
			return false, fault.Key(claimed.ID())
		}
		if !heldBy(job, claimed) {
			return false, nil
		}
		return true, edit(job, timeprec.CollectionClock(q.clock.Now()))
	})
}

func (q *Queue) Complete(ctx context.Context, claimed Job, result any) error {
	_, err := q.settle(ctx, claimed, func(job Job, now timeprec.Timestamp) error {
		job.Doc["result"], job.Doc["status"] = result, string(Done)
		now.Into(job.Doc, "finished_at")
		return nil
	})
	return err
}

func (q *Queue) Fail(ctx context.Context, claimed Job, errorKind string, retryAfter time.Duration) (Job, error) {
	return q.settle(ctx, claimed, func(job Job, now timeprec.Timestamp) error {
		status := Queued
		switch {
		case job.expiredAt(now.Time()):
			status = Expired
		case job.Attempts() >= job.MaxAttempts():
			status = Failed
		}
		job.Doc["last_error"], job.Doc["status"] = errorKind, string(status)
		now.Offset(retryAfter).Into(job.Doc, "run_after")
		if status.terminal() {
			now.Into(job.Doc, "finished_at")
		} else {
			timeprec.Missing("PENDING").Into(job.Doc, "finished_at")
		}
		return nil
	})
}

func (q *Queue) Defer(ctx context.Context, claimed Job, d *Deferred) error {
	if d.NotBefore.Value == nil {
		return fault.Value("run_after requires a non-null timestamp")
	}
	_, err := change(ctx, q.store, claimed.ID(), func(job Job) (bool, error) {
		if !heldBy(job, claimed) {
			return false, nil
		}
		requeue(job, d.NotBefore)
		maps.Copy(job.Doc, d.Set)
		return true, nil
	})
	return err
}

func (q *Queue) Expire(ctx context.Context, claimed Job) (Job, error) {
	return q.settle(ctx, claimed, func(job Job, now timeprec.Timestamp) error {
		job.Doc["status"] = string(Expired)
		now.Into(job.Doc, "finished_at")
		return nil
	})
}

func (q *Queue) RequeueInterrupted(ctx context.Context, jobID string) error {
	_, err := change(ctx, q.store, jobID, func(job Job) (bool, error) {
		if job.Status() != Running {
			return false, nil
		}
		now := timeprec.CollectionClock(q.clock.Now())
		requeue(job, now)
		now.Into(job.Doc, "interrupted_at")
		job.Doc["interruption_reason"] = "CONTROLLED_GENERATION_STOP"
		return true, nil
	})
	return err
}

func requeue(job Job, at timeprec.Timestamp) {
	job.Doc["status"] = string(Queued)
	job.Doc["attempts"] = max(0, job.Attempts()-1)
	at.Into(job.Doc, "run_after")
}
