package capture

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const panicFrames = 32

type panicError struct{ site, text string }

func (e *panicError) Error() string     { return e.text }
func (e *panicError) ErrorKind() string { return string(fault.Panic) }

func Guard(run func() error) (err error) {
	defer func() {
		if cause := recover(); cause != nil {
			err = &panicError{site: panicSite(), text: fmt.Sprint(cause)}
		}
	}()
	return run()
}

func Site(err error) string {
	var raised *panicError
	if errors.As(err, &raised) {
		return raised.site
	}
	return fault.Site(err)
}

func panicSite() string {
	callers := make([]uintptr, panicFrames)
	frames := runtime.CallersFrames(callers[:runtime.Callers(1, callers)])
	raised := false
	for {
		frame, more := frames.Next()
		inRuntime := strings.HasPrefix(frame.Function, "runtime.")
		if raised && !inRuntime {
			name := frame.Function[strings.LastIndexByte(frame.Function, '/')+1:]
			return fmt.Sprintf("%s:%d:%s", filepath.Base(frame.File), frame.Line, name)
		}
		raised = raised || frame.Function == "runtime.gopanic"
		if !more {
			return "?"
		}
	}
}

func Every(ctx context.Context, clk clock.Clock, interval time.Duration, run func(ctx context.Context)) {
	due := clk.Mono() + interval
	for clk.Sleep(ctx, due-clk.Mono()) == nil && ctx.Err() == nil {
		run(ctx)
		due = max(due+interval, clk.Mono())
	}
}

func (s *Service) warn(message string, err error, args ...any) {
	s.log.Warn(message, append(args, "class", fault.KindOf(err), "at", Site(err))...)
}

func (s *Service) guarded(message string, run func() error, args ...any) error {
	err := Guard(run)
	var raised *panicError
	if errors.As(err, &raised) {
		s.log.Error(message, append(args, "class", fault.KindOf(err), "at", raised.site)...)
	}
	return err
}

func (s *Service) enter() (leave func(), entered bool) {
	s.life.Lock()
	defer s.life.Unlock()
	if s.stopped {
		return nil, false
	}
	s.wg.Add(1)
	return s.wg.Done, true
}

func (s *Service) stop() {
	s.life.Lock()
	s.stopped = true
	s.life.Unlock()
	s.wg.Wait()
}

func (s *Service) context() context.Context {
	s.life.Lock()
	defer s.life.Unlock()
	return s.ctx
}

func (s *Service) begin(ctx context.Context) {
	s.life.Lock()
	defer s.life.Unlock()
	s.ctx = ctx
}

func (s *Service) spawn(run func(ctx context.Context)) {
	leave, entered := s.enter()
	if !entered {
		return
	}
	ctx := s.context()
	go func() {
		defer leave()
		_ = s.guarded("capture task panicked", func() error {
			run(ctx)
			return nil
		})
	}()
}

func (s *Service) after(d time.Duration, run func(ctx context.Context)) {
	s.spawn(func(ctx context.Context) {
		if s.clock.Sleep(ctx, d) == nil {
			run(ctx)
		}
	})
}

func (s *Service) loop(interval time.Duration, run func(ctx context.Context)) {
	s.spawn(func(ctx context.Context) {
		Every(ctx, s.clock, interval, func(ctx context.Context) {
			_ = s.guarded("capture step panicked", func() error {
				run(ctx)
				return nil
			})
		})
	})
}

func together[T any](s *Service, items []T, run func(item T)) error {
	var wg sync.WaitGroup
	failures := make([]error, len(items))
	for i, item := range items {
		wg.Add(1)
		go func() {
			defer wg.Done()
			failures[i] = s.guarded("capture step panicked", func() error {
				run(item)
				return nil
			})
		}()
	}
	wg.Wait()
	return errors.Join(failures...)
}
