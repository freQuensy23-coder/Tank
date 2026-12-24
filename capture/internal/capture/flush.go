package capture

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
)

var ErrLockNotHeld = errors.New("writer lock not held: rows kept in memory")

func (s *Service) canWrite() bool { return s.opt.CanWrite == nil || s.opt.CanWrite() }

func (s *Service) flush(ctx context.Context) error {
	select {
	case s.flushing <- struct{}{}:
		defer func() { <-s.flushing }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if !s.canWrite() {
		s.flushFailed(ErrLockNotHeld.Error())
		return ErrLockNotHeld
	}
	if err := s.writer.Flush(ctx); err != nil {
		s.flushFailed(string(fault.KindOf(err)))
		s.warn("market flush failed", err)
		return err
	}
	s.flushErr.Store(nil)
	s.lastFlush.Store(s.clock.Now().UnixNano())
	return nil
}

func (s *Service) flushLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.flushDue:
		}
		_ = s.guarded("capture step panicked", func() error {
			_ = s.flush(ctx)
			return nil
		})
	}
}

func (s *Service) flushFailed(reason string) { s.flushErr.Store(&reason) }

func (s *Service) flushNow(ctx context.Context) error {
	limited, cancel := lasting(ctx)
	defer cancel()
	return s.flush(limited)
}

func (s *Service) flushRaw(ctx context.Context) {
	if s.opt.Raw == nil || !s.canWrite() {
		return
	}
	if err := s.opt.Raw.Flush(ctx, s.clock.Now()); err != nil {
		s.warn("raw trade flush failed", err)
	}
}

func (s *Service) LastFlush() time.Time {
	if at := s.lastFlush.Load(); at != 0 {
		return time.Unix(0, at).UTC()
	}
	return time.Time{}
}

func (s *Service) Ready() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, inst := range s.activeInstruments() {
		if _, hot := s.hotSince[inst.TokenID]; !hot {
			continue
		}
		if m := s.members[inst.ID]; m == nil || m.state != stateConnected {
			return false
		}
	}
	return s.ordered
}

type Status struct {
	HotTokens        []string `json:"hot_tokens"`
	StreamGroups     int      `json:"stream_groups"`
	Members          int      `json:"members"`
	MembersConnected int      `json:"members_connected"`
	Frames           int64    `json:"frames"`
	LastFlush        string   `json:"last_flush"`
	LastFlushError   string   `json:"last_flush_error,omitempty"`
}

func (s *Service) Status() Status {
	status := Status{HotTokens: []string{}, LastFlush: pytime.ISO(s.LastFlush())}
	if reason := s.flushErr.Load(); reason != nil {
		status.LastFlushError = *reason
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	status.StreamGroups, status.Members = len(s.groups), len(s.members)
	for _, g := range s.groups {
		status.Frames += g.handled.Load()
	}
	for _, m := range s.members {
		if m.state == stateConnected {
			status.MembersConnected++
		}
	}
	for token := range s.hotSince {
		status.HotTokens = append(status.HotTokens, token)
	}
	slices.Sort(status.HotTokens)
	return status
}
