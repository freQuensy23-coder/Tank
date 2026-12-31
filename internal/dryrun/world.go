package dryrun

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const (
	connections = 16
	pollEvery   = 100 * time.Millisecond

	sessionsSQL = `SELECT session_id FROM tank.agent_sessions`

	noBackfillSQL = `UPDATE tank.capture_targets
SET backfill_status = 'FAILED', backfill_reason = 'DRY_RUN', backfill_finished_at = clock_timestamp()
WHERE backfill_status IN ('PENDING', 'RUNNING')`
)

type Deps struct {
	ServerURL string
	Parallel  int
	Clock     clock.Clock
	IDs       clock.IDGen
	Log       *slog.Logger
	Policy    contracts.SourcePolicy
	Build     func(ctx context.Context, w *World) (*Services, error)
}

type World struct {
	Database, DatabaseURL string
	Store                 *store.Store
	Clock                 *Clock
	IDs                   clock.IDGen
	Note                  string
	Agent, Scores         bool
}

type Loop interface {
	Run(ctx context.Context) error
	Wake()
}

type Services struct {
	Pipeline, Sessions, Sender Loop
	Close                      func(ctx context.Context, sessions []string) error
}

type mode struct{ agent, scores bool }

type scene struct {
	*World
	services *Services
	policy   contracts.SourcePolicy
}

func (d Deps) play(
	ctx context.Context, s *server, start time.Time, m mode, act func(ctx context.Context, on *scene) error,
) (err error) {
	name, err := s.create(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.drop(ctx, name)) }()
	at := NewClock(d.Clock, start)
	w := &World{
		Database: name, DatabaseURL: s.url(name, serviceRole), Clock: at, IDs: clock.SystemIDs{Clock: at},
		Note: fmt.Sprintf(noteText, moment(start)), Agent: m.agent, Scores: m.scores,
	}
	if w.Store, err = store.Open(ctx, store.Config{
		URL: w.DatabaseURL, MinConn: 1, MaxConn: connections, Clock: d.Clock, Log: d.Log,
	}); err != nil {
		return err
	}
	defer w.Store.Close()
	services, err := d.Build(ctx, w)
	if err != nil {
		return err
	}
	on := &scene{World: w, services: services, policy: d.Policy}
	defer func() { err = errors.Join(err, on.close(ctx)) }()
	running, stop := context.WithCancelCause(ctx)
	var loops sync.WaitGroup
	for _, run := range on.loops() {
		loops.Go(func() {
			if err := run(running); running.Err() == nil {
				stop(errors.Join(errStopped, err))
			}
		})
	}
	err = act(running, on)
	if err != nil && ctx.Err() == nil && running.Err() != nil {
		err = context.Cause(running)
	}
	stop(nil)
	loops.Wait()
	return err
}

var (
	errStopped = fault.Runtime("A part of the services stopped")
	errTwice   = fault.Value("The article is in the case twice")
	errTooLong = fault.Timeout("The article had no decision after two hours")
)

func (on *scene) loops() []func(ctx context.Context) error {
	if !on.Agent {
		return []func(ctx context.Context) error{on.services.Pipeline.Run}
	}
	return []func(ctx context.Context) error{
		on.services.Pipeline.Run, on.services.Sessions.Run, on.services.Sender.Run, on.withoutBackfills,
	}
}

func (on *scene) withoutBackfills(ctx context.Context) error {
	for {
		if _, err := store.Affected(ctx, on.Store, noBackfillSQL, nil); err != nil {
			return err
		}
		if err := on.Clock.Sleep(ctx, pollEvery); err != nil {
			return err
		}
	}
}

func (on *scene) close(ctx context.Context) error {
	limited, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupLimit)
	defer cancel()
	sessions, err := store.Collect[string](limited, on.Store, sessionsSQL, nil)
	return errors.Join(err, on.services.Close(limited, sessions))
}

func (on *scene) give(ctx context.Context, item Item) (id string, err error) {
	row, err := item.row()
	if err != nil {
		return "", err
	}
	subtype, role := record.Str(item.Meta, "subtype"), record.Str(item.Meta, "author_role")
	row.Priority = on.policy.Priority(item.SourceID, subtype, role)
	if !on.policy.IsFiltered(item.SourceID, subtype, role) {
		always := 1.0
		row.Relevance = &always
	}
	on.Clock.Jump(item.ObservedAt)
	inserted := false
	err = on.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		inserted, err = newsdb.Insert(ctx, tx, row)
		return err
	})
	if err == nil && !inserted {
		err = errTwice
	}
	on.services.Pipeline.Wake()
	return row.ItemID, err
}

func (on *scene) wait(ctx context.Context, done func(ctx context.Context) (bool, error)) error {
	for {
		ready, err := done(ctx)
		if err != nil || ready {
			return err
		}
		if err := on.Clock.Sleep(ctx, pollEvery); err != nil {
			return err
		}
	}
}
