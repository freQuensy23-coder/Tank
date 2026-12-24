package capture

import (
	"context"
	"maps"
	"sync/atomic"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/stream"
)

const (
	reconnectFirst = time.Second
	reconnectMost  = 60 * time.Second
)

type group struct {
	s        *Service
	endpoint string
	depth    bool
	control  chan map[string]bool
	cancel   context.CancelFunc
	done     chan struct{}
	handled  atomic.Int64
}

func (s *Service) startGroup(ctx context.Context, endpoint string, members map[string]bool) *group {
	ctx, cancel := context.WithCancel(ctx)
	g := &group{
		s: s, endpoint: endpoint, depth: endpoint == stream.BinanceUSDMDepth,
		control: make(chan map[string]bool, 1), cancel: cancel, done: make(chan struct{}),
	}
	g.control <- maps.Clone(members)
	leave, entered := s.enter()
	if !entered {
		cancel()
		close(g.done)
		return g
	}
	go func() {
		defer leave()
		defer close(g.done)
		defer cancel()
		_ = s.guarded("stream group panicked", func() error {
			g.run(ctx)
			return nil
		}, "endpoint", endpoint)
	}()
	return g
}

func (g *group) update(members map[string]bool) {
	select {
	case <-g.control:
	default:
	}
	g.control <- maps.Clone(members)
}

func (g *group) finished() bool {
	select {
	case <-g.done:
		return true
	default:
		return false
	}
}

func (g *group) run(ctx context.Context) {
	desired := <-g.control
	retry := reconnectFirst
	for ctx.Err() == nil && len(desired) > 0 {
		connected, err := g.session(ctx, &desired)
		if connected {
			retry = reconnectFirst
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			g.s.warn("stream disconnected", err, "endpoint", g.endpoint)
		}
		if g.s.clock.Sleep(ctx, retry) != nil {
			return
		}
		retry = min(retry*2, reconnectMost)
		select {
		case desired = <-g.control:
		default:
		}
	}
}
