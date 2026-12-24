package watch

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

var (
	errStillReading = errors.New("the market read is still running")
	errNoFreeRead   = errors.New("too many market reads are still running")
)

type pair struct{ eventID, tokenID string }

type subject struct {
	pair
	requirements string
}

type readKey struct {
	subject
	at int64
}

type marketRead struct {
	key     readKey
	cutoff  time.Time
	exact   bool
	done    chan struct{}
	truth   record.Record
	err     error
	used    bool
	touched time.Duration
}

func (r *marketRead) finished() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

type marketReads struct {
	truth contracts.Truth
	clock clock.Clock
	log   *slog.Logger
	keep  time.Duration
	most  int

	mu      sync.Mutex
	started map[readKey]*marketRead
	cancels map[*marketRead]context.CancelFunc
	running sync.WaitGroup
	ended   chan struct{}
}

func (m *marketReads) sweep() {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.clock.Mono()
	for key, read := range m.started {
		if !read.finished() {
			continue
		}
		if read.err != nil {
			m.log.Warn("EVAL_CONDITIONS: market read for "+read.key.eventID+" "+read.key.tokenID+" at "+
				timeprec.ISO(read.cutoff)+" failed in the background ("+fault.KindOf(read.err)+
				"); its conditions are read again", "site", fault.Site(read.err))
			delete(m.started, key)
		} else if read.used || now-read.touched > m.keep {
			delete(m.started, key)
		}
	}
}

func (m *marketReads) wait(ctx context.Context, read *marketRead, most time.Duration) (reading, error) {
	if !read.finished() {
		if most <= 0 {
			return reading{}, errStillReading
		}
		limited, cancel := context.WithTimeout(ctx, most)
		defer cancel()
		select {
		case <-read.done:
		case <-limited.Done():
			if err := ctx.Err(); err != nil {
				return reading{}, err
			}
			return reading{}, errStillReading
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if read.err != nil {
		delete(m.started, read.key)
		return reading{}, read.err
	}
	read.used = true
	return reading{at: read.cutoff, truth: read.truth}, nil
}

func (m *marketReads) keepForNextMinute(taken []*marketRead) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, read := range taken {
		read.used = !read.exact
	}
}

func (m *marketReads) any(ctx context.Context, running []*marketRead, most time.Duration) (finished bool, err error) {
	limited, cancel := context.WithTimeout(ctx, max(most, 0))
	defer cancel()
	for !slices.ContainsFunc(running, (*marketRead).finished) {
		select {
		case <-m.ended:
		case <-limited.Done():
			return false, ctx.Err()
		}
	}
	return true, nil
}

func (m *marketReads) unfinished() []*marketRead {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stillRunning()
}

func (m *marketReads) stillRunning() (running []*marketRead) {
	for read := range m.cancels {
		if !read.finished() {
			running = append(running, read)
		}
	}
	return running
}

func (m *marketReads) find(ctx context.Context, p pair, needed []condexpr.Requirement, cutoff time.Time, exact bool) *marketRead {
	var names strings.Builder
	for _, requirement := range needed {
		names.WriteString(requirement.Metric + " " + requirement.Window + "\n")
	}
	key := readKey{subject: subject{pair: p, requirements: names.String()}, at: cutoff.UnixMicro()}
	m.mu.Lock()
	defer m.mu.Unlock()
	read := m.started[key]
	if read == nil && !exact {
		read = m.newest(key)
	}
	if read == nil {
		if len(m.stillRunning()) >= m.most {
			return nil
		}
		read = m.start(ctx, key, needed, cutoff, exact)
	}
	read.touched = m.clock.Mono()
	return read
}

func (m *marketReads) newest(key readKey) *marketRead {
	var running, finished *marketRead
	for other, read := range m.started {
		if other.subject != key.subject || read.exact || other.at > key.at {
			continue
		}
		best := &running
		if read.finished() {
			best = &finished
		}
		if *best == nil || (*best).key.at < other.at {
			*best = read
		}
	}
	if running != nil {
		return running
	}
	return finished
}

func (m *marketReads) start(ctx context.Context, key readKey, needed []condexpr.Requirement, cutoff time.Time, exact bool) *marketRead {
	own, cancel := context.WithCancel(store.Detached(context.WithoutCancel(ctx)))
	read := &marketRead{key: key, cutoff: cutoff, exact: exact, done: make(chan struct{})}
	m.started[key], m.cancels[read] = read, cancel
	moment := contracts.Moment{Cutoff: cutoff, Assembled: m.clock.Now()}
	m.running.Go(func() {
		var truth record.Record
		err := fault.Guard(func() (err error) {
			truth, err = m.truth.Conditions(own, key.eventID, key.tokenID, moment, needed)
			return err
		})
		cancel()
		read.truth, read.err = truth, err
		close(read.done)
		select {
		case m.ended <- struct{}{}:
		default:
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.cancels, read)
	})
	return read
}

func (m *marketReads) close() {
	m.mu.Lock()
	for _, cancel := range m.cancels {
		cancel()
	}
	m.mu.Unlock()
	m.running.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.started)
}
