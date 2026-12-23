package clock

import (
	"context"
	"time"
)

type Clock interface {
	Now() time.Time
	Mono() time.Duration
	Sleep(ctx context.Context, d time.Duration) error
	Jitter(low, high time.Duration) time.Duration
}

type IDGen interface {
	NewID(prefix string) string
}

type System struct{}

func (System) Now() time.Time
func (System) Mono() time.Duration
func (System) Sleep(ctx context.Context, d time.Duration) error
func (System) Jitter(low, high time.Duration) time.Duration

type SystemIDs struct{ Clock Clock }

func (g SystemIDs) NewID(prefix string) string

func NewIDAt(prefix string, at time.Time, entropy [10]byte) (string, error)

type Fake struct{ state *fakeState }

type fakeState struct{}

func NewFake(at time.Time) *Fake
func (f *Fake) Now() time.Time
func (f *Fake) Mono() time.Duration
func (f *Fake) Sleep(ctx context.Context, d time.Duration) error
func (f *Fake) Jitter(low, high time.Duration) time.Duration
func (f *Fake) Set(at time.Time)
func (f *Fake) Advance(d time.Duration)

type SeqIDs struct{ state *fakeState }

func NewSeqIDs() *SeqIDs
func (s *SeqIDs) NewID(prefix string) string
