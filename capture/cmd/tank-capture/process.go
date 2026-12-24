package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/pprof"
	"runtime"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/capture"
	"github.com/freQuensy23-coder/Tank/capture/internal/config"
	"github.com/freQuensy23-coder/Tank/capture/internal/httpapi"
	"github.com/freQuensy23-coder/Tank/capture/internal/rawstore"
	"github.com/freQuensy23-coder/Tank/capture/internal/rest"
	"github.com/freQuensy23-coder/Tank/capture/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/budget"
	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
)

const (
	shutdownLimit = 25 * time.Second
	answerGrace   = 2 * time.Second
	headerTime    = 5 * time.Second
	stackLimit    = 1 << 20
)

var errLockTaken = errors.New("another writer holds the writer lock")

type setupError struct{ error }

func (e setupError) Unwrap() error { return e.error }

type process struct {
	config    *config.Config
	market    *clickhouse.Client
	listener  net.Listener
	profile   string
	transport http.RoundTripper
	dial      capture.Dialer
	clock     clock.Clock
	log       *slog.Logger
	abort     func()
}

type running struct {
	process
	ctx     context.Context
	cancel  context.CancelCauseFunc
	tasks   sync.WaitGroup
	store   *store.Store
	service *capture.Service
	leader  *httpapi.Leader
	leading chan struct{}
	flushed chan struct{}
}

func (p process) serve(ctx context.Context) error {
	defer func() { _ = p.listener.Close() }()
	database, err := store.Open(ctx, store.Config{URL: p.config.DatabaseURL, ClickHouse: p.market, Clock: p.clock, Log: p.log})
	if err != nil {
		return setupError{err}
	}
	defer database.Close()
	if err := marketdb.Check(ctx, p.market, p.market.Database()); err != nil {
		return setupError{err}
	}
	r := &running{process: p, store: database, leader: &httpapi.Leader{}, leading: make(chan struct{}), flushed: make(chan struct{})}
	r.ctx, r.cancel = context.WithCancelCause(ctx)
	defer r.cancel(nil)
	return r.run()
}

func (r *running) run() error {
	client := rest.NewClient(r.config.UserAgent, budget.NewGate(budget.NewMemoryLedger(nil), config.Writer), r.clock)
	client.HTTP.Transport = r.transport
	r.service = capture.New(capture.Options{
		Instruments: r.config.Instruments, Order: r.config.Order, Tokens: r.config.Tokens, Thresholds: r.config.Thresholds,
		Writer: config.Writer, CanWrite: r.leader.Held, Leading: r.leading, Log: r.log,
		Raw: rawstore.New(r.market, r.clock, r.config.CodeVersion, r.config.ConfigVersion, r.log),
	}, r.store, capture.StoredOrders(r.store, r.clock), store.NewWriter(r.market, r.clock, r.log),
		capture.RESTVenues(client), r.dial, r.clock)
	notifications, err := r.store.Listen(r.ctx, "tank_capture")
	if err != nil {
		return setupError{err}
	}
	finished, finish := context.WithCancel(context.WithoutCancel(r.ctx))
	defer finish()
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		if err := capture.Guard(func() error { r.limitShutdown(finished); return nil }); err != nil {
			r.log.Error("shutdown watch failed", "class", fault.KindOf(err), "at", capture.Site(err))
		}
	}()
	defer func() {
		finish()
		<-watched
	}()
	r.start(func() error {
		for range notifications {
			r.service.Wake()
		}
		return nil
	})
	r.start(r.lead)
	api := &http.Server{
		Handler:           httpapi.New(httpapi.Deps{Fetcher: client, Service: r.service, Leader: r.leader, Clock: r.clock, Log: r.log}),
		ReadHeaderTimeout: headerTime,
		BaseContext:       func(net.Listener) context.Context { return r.ctx },
	}
	r.start(func() error { return served(api.Serve(r.listener)) })
	profiles := &http.Server{Addr: r.profile, Handler: profiler(), ReadHeaderTimeout: headerTime}
	r.start(func() error {
		if err := served(profiles.ListenAndServe()); err != nil {
			r.log.Warn("profiles are not served", "class", fault.KindOf(err), "at", capture.Site(err))
		}
		return nil
	})
	err = capture.Guard(func() error { return r.service.Run(r.ctx) })
	r.cancel(err)
	close(r.flushed)
	closing, done := context.WithTimeout(finished, answerGrace)
	defer done()
	if api.Shutdown(closing) != nil {
		_ = api.Close()
	}
	_ = profiles.Close()
	r.tasks.Wait()
	if cause := context.Cause(r.ctx); !errors.Is(cause, context.Canceled) {
		return cause
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, capture.ErrLockNotHeld) && !r.led() {
		return nil
	}
	return err
}

func (r *running) led() bool {
	select {
	case <-r.leading:
		return true
	default:
		return false
	}
}

func served(err error) error {
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (r *running) start(work func() error) {
	r.tasks.Go(func() {
		if err := capture.Guard(work); err != nil {
			r.log.Error("process task failed: stopping", "class", fault.KindOf(err), "at", capture.Site(err))
			r.cancel(err)
		}
	})
}

func (r *running) lead() error {
	key := r.config.LockKey()
	r.log.Info("standby: capturing, waiting for the writer lock", "key", key)
	lock, err := r.store.Lock(r.ctx, key)
	if err != nil {
		if r.ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer lock.Release()
	r.leader.Hold(lock)
	r.log.Info("writer lock held", "key", key)
	close(r.leading)
	select {
	case <-lock.Lost():
		return errLockTaken
	case <-r.ctx.Done():
	}
	<-r.flushed
	return nil
}

func (r *running) limitShutdown(finished context.Context) {
	select {
	case <-r.ctx.Done():
	case <-finished.Done():
		return
	}
	if r.clock.Sleep(finished, shutdownLimit) != nil {
		return
	}
	stacks := make([]byte, stackLimit)
	r.log.Error("shutdown exceeded its limit", "limit", shutdownLimit.String(), "stacks", string(stacks[:runtime.Stack(stacks, true)]))
	r.abort()
}

func profiler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	return mux
}
