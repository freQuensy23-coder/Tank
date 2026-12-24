package replay

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/pipeline"
	"github.com/freQuensy23-coder/Tank/internal/result"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	defaultDeadline = 480 * time.Second
	cleanupLimit    = 60 * time.Second
	connections     = 16
	alertsChatID    = -1

	sessionsSQL = `SELECT session_id FROM tank.agent_sessions ORDER BY session_id COLLATE "C"`
)

type Deps struct {
	Gen         *config.Generation
	DatabaseURL string
	ClickHouse  *clickhouse.Client
	Build       Build
	Log         *slog.Logger
	Deadline    time.Duration
}

type run struct {
	c        *Case
	world    *World
	services *Services
	loader   *loader
	tools    *recorded
	abort    *abort
	telegram *telegram
	working  sync.WaitGroup
}

func Folder(gen *config.Generation) string { return filepath.Join(gen.Settings().DataDir, "replay") }

func Run(ctx context.Context, c *Case, mode Mode, d Deps) (*Report, error) {
	if d.Gen == nil || d.ClickHouse == nil || d.Build == nil {
		return nil, refuse("A replay needs a configuration, ClickHouse and a builder of its services")
	}
	if mode != CapturedTools && mode != FreshSession {
		return nil, refuse("Unknown replay mode")
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	if d.Deadline <= 0 {
		d.Deadline = defaultDeadline
	}
	if err := CheckDatabaseURL(d.DatabaseURL, string(d.Gen.Settings().DatabaseURL)); err != nil {
		return nil, err
	}
	gen, err := c.generation(d.Gen, d.DatabaseURL)
	if err != nil {
		return nil, err
	}
	database, err := store.Open(ctx, store.Config{
		URL: d.DatabaseURL, MinConn: 1, MaxConn: connections, Clock: clock.System{}, Log: d.Log,
	})
	if err != nil {
		return nil, err
	}
	defer database.Close()
	if err := RequireEmpty(ctx, database); err != nil {
		return nil, err
	}
	report := newReport(c, mode, gen)
	limited, cancel := context.WithTimeout(ctx, d.Deadline)
	defer cancel()
	failure := c.play(limited, report, &World{Mode: mode, Gen: gen, Store: database, Log: d.Log}, d)
	if failure != nil {
		d.Log.Error("The replay did not complete", "run_id", report.RunID, "error", fault.KindOf(failure), "site", fault.Site(failure))
	}
	return report, report.close(ctx, limited, failure)
}

func (c *Case) play(ctx context.Context, report *Report, w *World, d Deps) (err error) {
	defer panicked(&err)
	r := &run{c: c, world: w}
	start, err := r.start()
	if err != nil {
		return err
	}
	if w.Clock, err = NewClock(start, c.cutoff, clock.System{}); err != nil {
		return err
	}
	if w.Mode == CapturedTools {
		w.Clock.CountSleepOnly()
	}
	w.IDs = &ids{clock: w.Clock}
	name := newMarketName()
	w.ClickHouse = d.ClickHouse.WithDatabase(name)
	defer func() {
		cleaning, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupLimit)
		defer cancel()
		err = errors.Join(err, dropMarket(cleaning, d.ClickHouse, name))
	}()
	if err := marketdb.Create(ctx, d.ClickHouse, name); err != nil {
		return err
	}
	running, stop := context.WithCancel(ctx)
	defer stop()
	if err := r.connect(running, stop, d.Build); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, r.close(ctx)) }()
	defer func() {
		stop()
		r.working.Wait()
	}()
	err = r.perform(running)
	if cause := r.abort.cause(); cause != nil {
		err = cause
	}
	stop()
	r.working.Wait()
	return errors.Join(err, r.collect(context.WithoutCancel(ctx), report, err))
}

func (r *run) connect(ctx context.Context, stop context.CancelFunc, build Build) error {
	w := r.world
	views, err := pipeline.NewViews(w.Gen)
	if err != nil {
		return err
	}
	r.abort = &abort{stop: stop}
	r.telegram = &telegram{chat: alertsChatID, abort: r.abort}
	r.tools = &recorded{c: r.c, mode: w.Mode, clock: w.Clock, abort: r.abort, reach: func(ctx context.Context, to time.Time) error {
		return r.loader.reach(ctx, to)
	}}
	w.Classifier = &classifier{c: r.c, store: w.Store, views: views, abort: r.abort}
	w.Searcher, w.PageFetcher, w.Tools = searcher{}, pages{clock: w.Clock}, r.tools.wrap
	w.Telegram, w.Capture, w.OpsCards, w.Notices = r.telegram, noCapture{}, noOps{}, noOps{}
	if r.services, err = build(ctx, w); err != nil {
		return err
	}
	if err := r.services.check(w.Mode); err != nil {
		return errors.Join(err, r.close(ctx))
	}
	r.loader = newLoader(r.c, w, r.services)
	return nil
}

func (r *run) perform(ctx context.Context) error {
	if err := r.importSheets(ctx); err != nil {
		return err
	}
	if r.world.Mode == CapturedTools {
		return r.capturedTools(ctx)
	}
	return r.freshSession(ctx)
}

func (r *run) collect(ctx context.Context, report *Report, failure error) error {
	limited, cancel := context.WithTimeout(ctx, cleanupLimit)
	defer cancel()
	report.UnavailableEvidence = r.c.gaps(r.tools.unavailable())
	turns, err := r.turns(limited)
	if err != nil {
		return err
	}
	report.Turns = turns
	if _, diverged := textOf(failure, kindDivergence); failure != nil && !diverged {
		return nil
	}
	report.Output, err = result.Collect(limited, r.world.Store)
	return err
}

func (r *run) close(ctx context.Context) error {
	if r.services == nil {
		return nil
	}
	if r.services.Timer != nil {
		r.services.Timer.Close()
	}
	if r.services.Close == nil {
		return nil
	}
	closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupLimit)
	defer cancel()
	sessions, err := store.Collect[string](closing, r.world.Store, sessionsSQL, nil)
	return errors.Join(err, r.services.Close(closing, sessions))
}
