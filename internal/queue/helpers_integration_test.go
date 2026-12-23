//go:build integration

package queue_test

import (
	"bytes"
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/queue"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const custom queue.Kind = "CUSTOM"

type bench struct {
	*testing.T
	ctx   context.Context
	store *store.Store
	queue *queue.Queue
	log   *journal
}

type journal struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (j *journal) Write(line []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.text.Write(line)
}

func (j *journal) String() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.text.String()
}

func setup(t *testing.T) *bench {
	t.Helper()
	s, log := testkit.Postgres(t), &journal{}
	return &bench{
		T: t, ctx: testkit.Context(t), store: s, log: log,
		queue: queue.New(s, clock.System{}, clock.NewSeqIDs(), slog.New(slog.NewTextHandler(log, nil))),
	}
}

func (b *bench) must(err error) {
	b.Helper()
	if err != nil {
		b.Fatal(err)
	}
}

func now() time.Time { return clock.System{}.Now() }

func after(d time.Duration) *timeprec.Timestamp {
	stamp := timeprec.CollectionClock(now()).Offset(d)
	return &stamp
}

func (b *bench) add(r queue.Request) queue.Job {
	b.Helper()
	if r.MaxAttempts == 0 {
		r.MaxAttempts = 3
	}
	job, created, err := b.queue.Enqueue(b.ctx, b.store, r)
	b.must(err)
	if !created {
		b.Fatalf("%s:%s already existed", r.Kind, r.IdemKey)
	}
	return job
}

func (b *bench) claim() queue.Job {
	b.Helper()
	job, ok, err := b.queue.Claim(b.ctx)
	b.must(err)
	if !ok {
		b.Fatal("nothing was claimed")
	}
	return job
}

func (b *bench) claims(want queue.Job) queue.Job {
	b.Helper()
	job := b.claim()
	if job.ID() != want.ID() {
		b.Fatalf("claimed %s (%s), want %s (%s)", job.ID(), job.Kind(), want.ID(), want.Kind())
	}
	return job
}

func (b *bench) nothing() {
	b.Helper()
	job, ok, err := b.queue.Claim(b.ctx)
	b.must(err)
	if ok {
		b.Fatalf("claimed %s (%s)", job.ID(), job.Kind())
	}
}

func (b *bench) finish(job queue.Job) {
	b.Helper()
	b.must(b.queue.Complete(b.ctx, job, nil))
}

func (b *bench) read(job queue.Job) queue.Job {
	b.Helper()
	found, err := b.queue.Get(b.ctx, b.store, job.ID())
	b.must(err)
	return found
}

func (b *bench) status(job queue.Job, want queue.Status) queue.Job {
	b.Helper()
	found := b.read(job)
	if found.Status() != want {
		b.Fatalf("%s is %s, want %s", job.ID(), found.Status(), want)
	}
	return found
}

func (b *bench) together(count int) map[queue.Kind]int {
	b.Helper()
	found := map[queue.Kind]int{}
	var mu sync.Mutex
	var group sync.WaitGroup
	for range count {
		group.Go(func() {
			job, ok, err := b.queue.Claim(b.ctx)
			if err != nil {
				b.Error(err)
			}
			if ok {
				mu.Lock()
				defer mu.Unlock()
				found[job.Kind()]++
			}
		})
	}
	group.Wait()
	return found
}

func (b *bench) put(c model.Collection, key string, doc record.Record) {
	b.Helper()
	_, err := b.store.Put(b.ctx, c, key, doc)
	b.must(err)
}
