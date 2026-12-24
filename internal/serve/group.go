package serve

import (
	"context"
	"log/slog"
	"runtime/debug"
	"sync"
	"sync/atomic"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/redact"
)

type member struct {
	name string
	run  func(ctx context.Context) error
}

type group struct {
	log      *slog.Logger
	stop     context.CancelFunc
	stopping atomic.Bool
	died     chan<- string
	running  sync.WaitGroup
	done     chan struct{}
}

func start(ctx context.Context, log *slog.Logger, died chan<- string, members ...member) *group {
	ctx, stop := context.WithCancel(ctx)
	g := &group{log: log.With(redact.LoggerKey, "tank.serve"), stop: stop, died: died, done: make(chan struct{})}
	for _, m := range members {
		g.running.Go(func() { g.perform(ctx, m) })
	}
	go func() {
		g.running.Wait()
		close(g.done)
	}()
	return g
}

func (g *group) perform(ctx context.Context, m member) {
	err := g.guard(ctx, m)
	if g.stopping.Load() || ctx.Err() != nil {
		return
	}
	g.log.Error("A part of the service ended", "part", m.name, "class", fault.KindOf(err), "at", fault.Site(err))
	select {
	case g.died <- m.name:
	default:
	}
}

func (g *group) guard(ctx context.Context, m member) (err error) {
	defer func() {
		if recover() != nil {
			err = fault.Wrap(fault.Panic, nil, "panic in %s", m.name)
			g.log.Error("A part of the service panicked", "part", m.name, "stack", string(debug.Stack()))
		}
	}()
	return m.run(ctx)
}

func (g *group) leave() { g.stopping.Store(true) }

func (g *group) end() {
	g.leave()
	g.stop()
	<-g.done
}
