package clock

import (
	"context"
	"sync"
	"time"
)

type Fake struct{ state *fakeState }

type fakeState struct {
	mu   sync.Mutex
	now  time.Time
	mono time.Duration
}

func NewFake(at time.Time) *Fake {
	return &Fake{state: &fakeState{now: at.UTC()}}
}

func (f *Fake) Now() time.Time {
	f.state.mu.Lock()
	defer f.state.mu.Unlock()
	return micros(f.state.now)
}

func (f *Fake) Mono() time.Duration {
	f.state.mu.Lock()
	defer f.state.mu.Unlock()
	return f.state.mono
}

func (f *Fake) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d > 0 {
		f.Advance(d)
	}
	return nil
}

func (f *Fake) Jitter(low, high time.Duration) time.Duration {
	return low
}

func (f *Fake) Set(at time.Time) {
	f.state.mu.Lock()
	defer f.state.mu.Unlock()
	if moved := at.Sub(f.state.now); moved > 0 {
		f.state.mono += moved
	}
	f.state.now = at.UTC()
}

func (f *Fake) Advance(d time.Duration) {
	f.state.mu.Lock()
	defer f.state.mu.Unlock()
	f.state.now = f.state.now.Add(d)
	if d > 0 {
		f.state.mono += d
	}
}

type SeqIDs struct{ state *seqState }

type seqState struct {
	mu   sync.Mutex
	next uint64
}

func NewSeqIDs() *SeqIDs {
	return &SeqIDs{state: &seqState{}}
}

func (s *SeqIDs) NewID(prefix string) string {
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	s.state.next++
	return sequentialID(prefix, s.state.next)
}
