package queue

import (
	"context"
	"log/slog"
	"maps"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const waitPoll = 250 * time.Millisecond

type Request struct {
	Kind        Kind
	Payload     record.Record
	IdemKey     string
	Priority    int
	MaxAttempts int
	RunAfter    *timeprec.Timestamp
	ExpiresAt   *timeprec.Timestamp
}

type Handler func(ctx context.Context, job Job) (result any, err error)

type Queue struct {
	store *store.Store
	clock clock.Clock
	ids   clock.IDGen
	log   *slog.Logger

	mu       sync.Mutex
	deferral *deferral
}

func New(s *store.Store, c clock.Clock, ids clock.IDGen, log *slog.Logger) *Queue {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Queue{store: s, clock: c, ids: ids, log: log}
}

func (q *Queue) Enqueue(ctx context.Context, db store.DB, r Request) (job Job, created bool, err error) {
	err = db.WithLock(ctx, "queue:"+string(r.Kind)+":"+r.IdemKey, func(ctx context.Context, tx store.Tx) error {
		old, err := tx.List(ctx, model.Jobs, store.Filter{"type": string(r.Kind), "idem_key": r.IdemKey}, 1)
		if err != nil {
			return err
		}
		if len(old) > 0 {
			job = Job{Doc: old[0]}
			return nil
		}
		doc, err := q.document(r)
		if err != nil {
			return err
		}
		stored, err := tx.Put(ctx, model.Jobs, record.Str(doc, "job_id"), doc)
		job, created = Job{Doc: stored}, true
		return err
	})
	if err != nil {
		return Job{}, false, err
	}
	return job, created, nil
}

func (q *Queue) document(r Request) (record.Record, error) {
	if r.Priority < 0 || r.Priority > 4 || r.MaxAttempts < 1 {
		return nil, fault.Value("priority must be0..4 and max_attempts positive")
	}
	created := timeprec.CollectionClock(q.clock.Now())
	scheduled := created
	if r.RunAfter != nil {
		scheduled = *r.RunAfter
	}
	if scheduled.Value == nil {
		return nil, fault.Value("run_after requires a non-null timestamp")
	}
	payload := r.Payload
	if payload == nil {
		payload = record.Record{}
	}
	doc := record.Record{
		"job_id": q.ids.NewID("JOB"), "type": string(r.Kind), "priority": r.Priority, "idem_key": r.IdemKey,
		"payload": payload, "status": string(Queued), "attempts": 0, "max_attempts": r.MaxAttempts,
		"last_error": nil,
	}
	created.Into(doc, "created_at")
	scheduled.Into(doc, "run_after")
	expiry(r, created, scheduled).Into(doc, "expires_at")
	timeprec.Missing("PENDING").Into(doc, "finished_at")
	return doc, nil
}

func expiry(r Request, created, scheduled timeprec.Timestamp) timeprec.Timestamp {
	if r.ExpiresAt != nil {
		return *r.ExpiresAt
	}
	after, ok := DefaultExpiry(r.Kind)
	if !ok {
		return timeprec.Missing("NOT_APPLICABLE")
	}
	if r.Kind == ReactionCapture {
		return scheduled.Offset(after)
	}
	return created.Offset(after)
}

func (q *Queue) EnqueueAgentMessage(ctx context.Context, db store.DB, eventID, kind, key string, fields record.Record) error {
	payload := maps.Clone(fields)
	if payload == nil {
		payload = record.Record{}
	}
	payload["kind"], payload["event_id"] = kind, eventID
	expires := timeprec.CollectionClock(q.clock.Now()).Offset(agentMessageExpiry)
	_, _, err := q.Enqueue(ctx, db, Request{
		Kind: AgentMessage, Payload: payload, IdemKey: eventID + ":" + kind + ":" + key,
		Priority: 1, MaxAttempts: 3, ExpiresAt: &expires,
	})
	return err
}

func (q *Queue) Get(ctx context.Context, db store.DB, jobID string) (Job, error) {
	doc, err := db.Get(ctx, model.Jobs, jobID)
	return Job{Doc: doc}, err
}

func (q *Queue) Mark(ctx context.Context, db store.DB, jobID string, set record.Record) error {
	_, err := change(ctx, db, jobID, func(job Job) (bool, error) {
		if job.Doc == nil {
			return false, fault.Key(jobID)
		}
		maps.Copy(job.Doc, set)
		return true, nil
	})
	return err
}

func (q *Queue) Wait(ctx context.Context, jobID string, timeout time.Duration) (Job, error) {
	start := q.clock.Mono()
	for {
		job, err := q.Get(ctx, q.store, jobID)
		if err != nil || job.Status().terminal() {
			return job, err
		}
		if q.clock.Mono()-start >= timeout {
			return job, fault.Timeout("Job %s is still %s", jobID, string(job.Status()))
		}
		if err := q.clock.Sleep(ctx, waitPoll); err != nil {
			return job, err
		}
	}
}

func change(ctx context.Context, db store.DB, jobID string, edit func(job Job) (bool, error)) (Job, error) {
	var current Job
	err := db.WithLock(ctx, "job:"+jobID, func(ctx context.Context, tx store.Tx) error {
		doc, _, err := tx.Find(ctx, model.Jobs, jobID)
		if err != nil {
			return err
		}
		current = Job{Doc: doc}
		changed, err := edit(current)
		if err != nil || !changed {
			return err
		}
		current.Doc, err = tx.Put(ctx, model.Jobs, jobID, current.Doc)
		return err
	})
	if err != nil {
		return Job{}, err
	}
	return current, nil
}
