package cutover

import (
	"context"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/cutover/pg"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	serveLock   = "tank:serve"
	application = "tank cutover"

	markSQL = `SELECT (SELECT count(*) FROM ops.jobs) AS jobs, (SELECT max(created_at) FROM ops.jobs) AS jobs_created,
  (SELECT max(finished_at) FROM ops.jobs) AS jobs_finished,
  (SELECT max(CASE WHEN pg_input_is_valid(document ->> 'observed_at', 'timestamptz') THEN (document ->> 'observed_at')::timestamptz END)
    FROM ingest.source_items) AS items_observed`

	othersSQL = `SELECT count(*) FROM pg_stat_activity
WHERE datname = current_database() AND usename = current_user AND application_name <> @name AND pid <> pg_backend_pid()`

	runningSQL = `SELECT count(*) FROM ops.jobs WHERE status = 'RUNNING' AND (expires_at IS NULL OR expires_at > @now::timestamptz)`

	usedSQL = `SELECT EXISTS (SELECT 1 FROM tank.events) OR EXISTS (SELECT 1 FROM tank.agent_sessions)
  OR EXISTS (SELECT 1 FROM tank.items) OR EXISTS (SELECT 1 FROM tank.feeds) OR EXISTS (SELECT 1 FROM tank.telegram_messages)
  OR EXISTS (SELECT 1 FROM tank.token_sheets) OR EXISTS (SELECT 1 FROM tank.capture_targets)
  OR EXISTS (SELECT 1 FROM tank.supply_obs) OR EXISTS (SELECT 1 FROM tank.agent_messages)`
)

type Deps struct {
	DatabaseURL string
	DataDir     string
	Sources     record.Record
	Chats       pg.Chats
	Build       string
	Clock       clock.Clock
	Log         *slog.Logger
}

type Cutover struct {
	Deps
}

func New(d Deps) (*Cutover, error) {
	switch {
	case d.DatabaseURL == "":
		return nil, fault.Value("DATABASE_URL is not set")
	case d.DataDir == "":
		return nil, fault.Value("The data directory is not set")
	case d.Clock == nil:
		return nil, fault.Value("The cutover needs a clock")
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	return &Cutover{Deps: d}, nil
}

func ParseChats(pairs []string) (map[string]int64, error) {
	chats := make(map[string]int64, len(pairs))
	for _, pair := range pairs {
		at := strings.LastIndex(pair, "=")
		if at <= 0 {
			return nil, fault.Value("--chat takes NAME=ID, not %s", pair)
		}
		id, err := strconv.ParseInt(pair[at+1:], 10, 64)
		if err != nil {
			return nil, fault.Value("--chat takes NAME=ID, and the ID of %s is not a number", pair[:at])
		}
		chats[pair[:at]] = id
	}
	return chats, nil
}

func named(raw string) string {
	if !strings.HasPrefix(raw, "postgres://") && !strings.HasPrefix(raw, "postgresql://") {
		return raw + " application_name='" + application + "'"
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	query := parsed.Query()
	query.Set("application_name", application)
	parsed.RawQuery = strings.ReplaceAll(query.Encode(), "+", "%20")
	return parsed.String()
}

func (c *Cutover) locked(ctx context.Context, fn func(ctx context.Context, s *store.Store) error) error {
	s, err := store.Open(ctx, store.Config{URL: named(c.DatabaseURL), MinConn: 1, MaxConn: 4, Clock: c.Clock, Log: c.Log})
	if err != nil {
		return err
	}
	defer s.Close()
	lock, held, err := s.AcquireSessionLock(ctx, serveLock)
	if err != nil {
		return err
	}
	if !held {
		return fault.Runtime("Another tank process holds the lock %s; stop it first", serveLock)
	}
	defer func() { _ = lock.Release(context.WithoutCancel(ctx)) }()
	guarded, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() {
		select {
		case <-lock.Lost():
			cancel(fault.Runtime("The lock %s was lost", serveLock))
		case <-guarded.Done():
		}
	}()
	if err := fn(guarded, s); err != nil {
		if ctx.Err() == nil && guarded.Err() != nil {
			return context.Cause(guarded)
		}
		return err
	}
	return nil
}

func (c *Cutover) quiet(ctx context.Context, s *store.Store) error {
	others, _, err := store.One[int64](ctx, s, othersSQL, pgx.NamedArgs{"name": application})
	if err != nil {
		return err
	}
	if others > 0 {
		return fault.Runtime("The role of tank has %d other connections; stop the old version first", others)
	}
	running, _, err := store.One[int64](ctx, s, runningSQL, pgx.NamedArgs{"now": c.Clock.Now()})
	if err != nil {
		return err
	}
	if running > 0 {
		return fault.Runtime("%d old jobs are RUNNING and have not expired; start the old version once and stop it, so that it takes them back", running)
	}
	return nil
}

func (c *Cutover) unreleased() (State, error) {
	state, err := ReadState(c.DataDir)
	if err != nil {
		return state, err
	}
	switch {
	case state.BackAt != nil:
		return state, fault.Runtime("The way back has begun and is not finished; run tank cutover back again")
	case state.ReleasedAt != nil:
		return state, fault.Runtime("The new version has been working since %s; only a finished tank cutover back lifts this",
			state.ReleasedAt.UTC().Format(time.RFC3339))
	}
	return state, nil
}

func (c *Cutover) mark(ctx context.Context, q store.Querier) (Mark, error) {
	type row struct {
		Jobs                                     int64
		JobsCreated, JobsFinished, ItemsObserved *time.Time
	}
	found, _, err := store.One[row](ctx, q, markSQL, nil)
	return Mark{
		Now: c.Clock.Now().UTC().Truncate(time.Microsecond), Jobs: found.Jobs, JobsCreated: found.JobsCreated,
		JobsFinished: found.JobsFinished, ItemsObserved: found.ItemsObserved,
	}, err
}

func (c *Cutover) converter(s *store.Store, now time.Time) (*pg.Converter, error) {
	return pg.New(pg.Deps{Store: s, Sources: c.Sources, Chats: c.Chats, Now: now, Build: c.Build, Log: c.Log})
}

func (c *Cutover) Check(ctx context.Context) (report pg.Report, err error) {
	if _, err := c.unreleased(); err != nil {
		return report, err
	}
	err = c.locked(ctx, func(ctx context.Context, s *store.Store) error {
		if err := c.quiet(ctx, s); err != nil {
			return err
		}
		mark, err := c.mark(ctx, s)
		if err != nil {
			return err
		}
		converter, err := c.converter(s, mark.Now)
		if err != nil {
			return err
		}
		if report, err = converter.Check(ctx); err != nil {
			return err
		}
		if len(report.Refused) > 0 {
			return &pg.Refusal{Findings: report.Refused}
		}
		return nil
	})
	return report, err
}

func (c *Cutover) PG(ctx context.Context) (report pg.Report, err error) {
	if _, err := c.unreleased(); err != nil {
		return report, err
	}
	err = c.locked(ctx, func(ctx context.Context, s *store.Store) error {
		state, err := c.unreleased()
		if err != nil {
			return err
		}
		if err := c.quiet(ctx, s); err != nil {
			return err
		}
		if err := s.CheckVersion(ctx); err != nil {
			return err
		}
		mark, err := c.mark(ctx, s)
		if err != nil {
			return err
		}
		used, _, err := store.One[bool](ctx, s, usedSQL, nil)
		if err != nil {
			return err
		}
		switch {
		case !used:
			state = State{}
		case state.Mark == nil || !state.Mark.equal(mark):
			return errChanged
		default:
			mark = *state.Mark
		}
		converter, err := c.converter(s, mark.Now)
		if err != nil {
			return err
		}
		if state.Mark == nil {
			if report, err = converter.Check(ctx); err != nil {
				return err
			}
			if len(report.Refused) > 0 {
				return &pg.Refusal{Findings: report.Refused}
			}
			if err := writeState(c.DataDir, State{Mark: &mark}); err != nil {
				return err
			}
		}
		report, err = converter.Convert(ctx)
		return err
	})
	return report, err
}

var (
	errChanged = fault.Runtime("The new schema holds rows of another attempt: the old database has changed since, or its mark is missing. " +
		"Empty the schema tank and load the baseline again, then run tank cutover pg")
	errNoMark = fault.Runtime("%s has no mark of a conversion; run tank cutover pg first", StateFile)
	errMoved  = fault.Runtime("The old database has changed since the conversion, so the rows cannot be compared with it")
)

func (c *Cutover) marked(ctx context.Context, q store.Querier, state State) (Mark, error) {
	if state.Mark == nil {
		return Mark{}, errNoMark
	}
	current, err := c.mark(ctx, q)
	if err != nil {
		return Mark{}, err
	}
	if state.BackAt == nil && !state.Mark.equal(current) {
		return Mark{}, errMoved
	}
	return *state.Mark, nil
}

func (c *Cutover) Verify(ctx context.Context) (result pg.Verification, err error) {
	state, err := c.unreleased()
	if err != nil {
		return result, err
	}
	err = c.locked(ctx, func(ctx context.Context, s *store.Store) error {
		mark, err := c.marked(ctx, s, state)
		if err != nil {
			return err
		}
		converter, err := c.converter(s, mark.Now)
		if err != nil {
			return err
		}
		if result, err = converter.Verify(ctx); err != nil {
			return err
		}
		if len(result.Faults) > 0 {
			return fault.Runtime("The new database differs from the old one: %d faults", len(result.Faults))
		}
		return nil
	})
	return result, err
}

func (c *Cutover) Back(ctx context.Context) (result pg.Returned, err error) {
	err = c.locked(ctx, func(ctx context.Context, s *store.Store) error {
		state, err := ReadState(c.DataDir)
		if err != nil {
			return err
		}
		if err := c.quiet(ctx, s); err != nil {
			return err
		}
		if state.Returned != nil {
			result = *state.Returned
			return nil
		}
		mark, err := c.marked(ctx, s, state)
		if err != nil {
			return err
		}
		if state.BackAt == nil {
			at := c.Clock.Now().UTC().Truncate(time.Microsecond)
			state.BackAt = &at
			if err := writeState(c.DataDir, state); err != nil {
				return err
			}
		}
		converter, err := c.converter(s, mark.Now)
		if err != nil {
			return err
		}
		if result, err = converter.Back(ctx, *state.BackAt); err != nil {
			return err
		}
		return writeState(c.DataDir, State{Returned: &result})
	})
	return result, err
}
