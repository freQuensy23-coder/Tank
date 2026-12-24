package capture

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
)

type repairQueue struct {
	running bool
	pending []*repairJob
}

type repairJob struct {
	start, end time.Time
	reason     string
	spans      []span
}

func (s *Service) queueRepair(inst *venue.Instrument, sp span, reason string) {
	s.mu.Lock()
	q := s.repairs[inst.ID]
	if q == nil {
		q = &repairQueue{}
		s.repairs[inst.ID] = q
	}
	merged := false
	for _, job := range q.pending {
		if !sp.start.After(job.end) && !sp.end.Before(job.start) {
			job.start, job.end = minTime(job.start, sp.start), maxTime(job.end, sp.end)
			job.spans = append(job.spans, sp)
			merged = true
			break
		}
	}
	if !merged {
		q.pending = append(q.pending, &repairJob{start: sp.start, end: sp.end, reason: reason, spans: []span{sp}})
	}
	start := !q.running
	q.running = true
	s.mu.Unlock()
	if start {
		s.spawn(func(ctx context.Context) { s.runRepairs(ctx, inst) })
	}
}

func (s *Service) runRepairs(ctx context.Context, inst *venue.Instrument) {
	for {
		s.mu.Lock()
		q := s.repairs[inst.ID]
		if len(q.pending) == 0 || ctx.Err() != nil {
			q.running = false
			s.mu.Unlock()
			return
		}
		sort.Slice(q.pending, func(i, j int) bool { return q.pending[i].start.Before(q.pending[j].start) })
		job := q.pending[0]
		q.pending = q.pending[1:]
		s.mu.Unlock()
		_ = s.guarded("repair panicked", func() error {
			s.runRepair(ctx, inst, job)
			return nil
		}, "instrument", inst.ID)
		for _, sp := range job.spans {
			s.seal.RepairDone(inst.ID, sp.start, sp.end)
		}
	}
}

func (s *Service) runRepair(ctx context.Context, inst *venue.Instrument, job *repairJob) {
	if !s.listed(inst, job.end) {
		return
	}
	start := pytime.MinuteFloor(job.start)
	previous := flow.KeyOf(inst.ID, start.Add(-time.Minute))
	var before marketdata.FlowBar
	if held := s.seal.Hold(previous); held.Sealed != nil && held.Sealed.Complete {
		before = *held.Sealed
	} else if stored, found, err := s.series.FlowBar(ctx, inst.ID, previous.MinuteTime()); err == nil && found {
		before = stored
	}
	end := minTime(job.end, s.clock.Now())
	if err := s.backfill(ctx, inst, end, s.resume(ctx, inst, start, before)); err != nil && !errors.Is(err, ErrStopped) {
		s.warn("repair failed", err, "instrument", inst.ID)
	}
	_ = s.flush(ctx)
}

func (s *Service) headCheck(ctx context.Context, check HeadCheck) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rows, err := s.venues.Venue(check.Inst, 0).RecentTrades(ctx, headPrints)
	observed := s.clock.Now()
	if err != nil {
		s.seal.HeadResult(check, nil, observed, true)
		return
	}
	prints, err := s.normalizeREST(check.Inst, rows)
	s.seal.HeadResult(check, prints, observed, err != nil)
}
