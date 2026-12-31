package serve

import (
	"context"
	"errors"
	"sync"

	"github.com/freQuensy23-coder/Tank/internal/app"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/redact"
)

const Lock = "tank:serve"

var (
	errHeld = fault.Runtime("Another tank process holds the lock %s; stop it first", Lock)
	errLost = fault.Runtime("The lock %s was lost", Lock)
	errDied = fault.Runtime("Tank generation stopped unexpectedly")
)

func Run(ctx context.Context, a *app.App) (err error) {
	if err := ValidateFor(a.Gen, a.Capabilities.Telegram != nil); err != nil {
		return err
	}
	if err := a.Open(ctx); err != nil {
		return err
	}
	lock, held, err := a.Store.AcquireSessionLock(ctx, Lock)
	if err != nil {
		return err
	}
	if !held {
		return errHeld
	}
	defer func() {
		if released := lock.Release(context.WithoutCancel(ctx)); err == nil {
			err = released
		}
	}()
	if err := a.Store.CheckVersion(ctx); err != nil {
		return err
	}
	if err := marketdb.Check(ctx, a.ClickHouse, a.ClickHouse.Database()); err != nil {
		return err
	}
	services, err := a.Services(ctx, lock.Lost())
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, services.Close(context.WithoutCancel(ctx))) }()
	if services.Gateway != nil {
		if err := services.Gateway.Preflight(ctx); err != nil {
			return err
		}
	}
	return perform(ctx, a, services, lock.Lost())
}

func perform(ctx context.Context, a *app.App, s *app.Services, lost <-chan struct{}) error {
	all, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	log := a.Log.With(redact.LoggerKey, "tank.serve")
	died := make(chan string, 1)
	log.Info("Tank is starting", "build", a.Gen.CodeVersion(), "config", a.Gen.ConfigVersion())
	var supportMembers []member
	if s.Gateway != nil {
		supportMembers = append(supportMembers, member{"model gateway", s.Gateway.Run})
	}
	if s.Supply != nil {
		supportMembers = append(supportMembers, member{"supply", s.Supply.Run})
	}
	supporting := start(all, a.Log, died, supportMembers...)
	working := start(all, a.Log, died, member{"pipeline", s.Pipeline.Run}, member{"telegram questions", s.Handler.Run},
		member{"sessions", s.Sessions.Run}, member{"telegram sender", s.Sender.Run})
	var takeMembers []member
	if s.Sources != nil {
		takeMembers = append(takeMembers, member{"sources", s.Sources.Run})
	}
	takeMembers = append(takeMembers, member{"timer", s.Timer.Run})
	if s.Receiver != nil {
		takeMembers = append(takeMembers, member{"telegram updates", s.Receiver.Run})
	}
	taking := start(all, a.Log, died, takeMembers...)
	var result error
	select {
	case <-ctx.Done():
		log.Info("Tank is stopping")
	case <-died:
		result = errDied
	case <-lost:
		result = errLost
	}
	supporting.leave()
	working.leave()
	taking.leave()
	if result != errLost {
		drain(all, a, s, taking, lost)
	}
	select {
	case <-lost:
		log.Error("Another process may own the work now, so everything is cancelled", "lock", Lock)
		result = errLost
		cancel()
	default:
	}
	taking.end()
	working.end()
	supporting.end()
	return result
}

func drain(ctx context.Context, a *app.App, s *app.Services, taking *group, lost <-chan struct{}) {
	grace, cancel := context.WithTimeout(ctx, a.Gen.Settings().ShutdownGrace)
	defer cancel()
	var watching sync.WaitGroup
	defer watching.Wait()
	defer cancel()
	watching.Go(func() {
		select {
		case <-lost:
			cancel()
		case <-grace.Done():
		}
	})
	taking.stop()
	select {
	case <-taking.done:
	case <-grace.Done():
	}
	var draining sync.WaitGroup
	for _, one := range []func(context.Context) error{s.Pipeline.Drain, s.Handler.Drain, s.Sessions.Drain} {
		draining.Go(func() { _ = one(grace) })
	}
	draining.Wait()
	_ = s.Sender.Drain(grace)
}
