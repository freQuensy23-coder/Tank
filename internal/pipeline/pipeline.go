package pipeline

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

const (
	filterSlots = 4
	workTimeout = 300 * time.Second

	defaultWindowDays  = 3
	defaultSiblingWait = 300
	siblingRecheck     = 15 * time.Second
)

type Deps struct {
	Store      *store.Store
	Gen        *config.Generation
	Clock      clock.Clock
	Log        *slog.Logger
	Lost       <-chan struct{}
	Classifier contracts.Classifier
	Sessions   contracts.Sessions
	OpsCards   contracts.OpsCards
}

type Pipeline struct {
	Deps
	views      *Views
	filterLoop *workloop.Loop[string, rows.Item]
	routeLoop  *workloop.Loop[string, rows.Item]
	router     *router

	mu      sync.Mutex
	stopped chan struct{}
	answers map[string]map[string]answer
}

var _ contracts.Pipeline = (*Pipeline)(nil)

func New(d Deps) (*Pipeline, error) {
	views, err := NewViews(d.Gen)
	if err != nil {
		return nil, err
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	d.Log = d.Log.With(redact.LoggerKey, "tank.pipeline")
	p := &Pipeline{
		Deps: d, views: views, answers: map[string]map[string]answer{},
		filterLoop: &workloop.Loop[string, rows.Item]{
			Name: "filter", Slots: filterSlots, Timeout: workTimeout, Clock: d.Clock, Log: d.Log, Lost: d.Lost,
		},
		routeLoop: &workloop.Loop[string, rows.Item]{
			Name: "router", Slots: 1, Timeout: workTimeout, Clock: d.Clock, Log: d.Log, Lost: d.Lost,
		},
	}
	p.router = &router{
		Pipeline: p,
		window:   seconds(d.Gen.ThresholdFloat("routing_window_days", defaultWindowDays) * 24 * 60 * 60),
		wait:     seconds(d.Gen.ThresholdFloat("release_sibling_wait_s", defaultSiblingWait)),
	}
	return p, nil
}

func seconds(n float64) time.Duration { return time.Duration(n * float64(time.Second)) }

func (p *Pipeline) Wake() {
	p.filterLoop.Wake()
	p.routeLoop.Wake()
}

func (p *Pipeline) Idle() bool { return p.filterLoop.Idle() && p.routeLoop.Idle() }

func (p *Pipeline) Running() int { return len(p.filterLoop.Busy()) + len(p.routeLoop.Busy()) }

func (p *Pipeline) Run(ctx context.Context) error {
	stopped := make(chan struct{})
	p.mu.Lock()
	p.stopped = stopped
	p.mu.Unlock()
	defer close(stopped)
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var filtering error
	var group sync.WaitGroup
	group.Go(func() {
		if filtering = p.filterLoop.Run(ctx, filter{p}); filtering != nil {
			stop()
		}
	})
	routing := p.routeLoop.Run(ctx, p.router)
	if routing != nil {
		stop()
	}
	group.Wait()
	return errors.Join(filtering, routing)
}

func (p *Pipeline) Drain(ctx context.Context) error {
	p.filterLoop.Drain()
	p.routeLoop.Drain()
	p.mu.Lock()
	stopped := p.stopped
	p.mu.Unlock()
	if stopped == nil {
		return nil
	}
	select {
	case <-stopped:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *Pipeline) cutoff(name string) (float64, error) {
	value, ok := record.Float(p.Gen.Thresholds(), name)
	if !ok || math.IsNaN(value) || value < 0 || value > 1 {
		return 0, fault.Config("%s requires a calibrated probability", name)
	}
	return value, nil
}

func (p *Pipeline) fail(ctx context.Context, item rows.Item, class string, stage newsdb.Stage, after time.Duration) error {
	var status rows.ItemStatus
	err := p.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) (err error) {
		status, err = newsdb.Fail(ctx, tx, item.ItemID, class, stage, after, p.Clock.Now())
		if err != nil || status == "" {
			return err
		}
		return p.OpsCards.Items(ctx, tx, item.ItemID)
	})
	if err == nil && status != rows.ItemNew {
		p.forget(item.ItemID)
	}
	return err
}
