package sessionimport

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/cutover"
	"github.com/freQuensy23-coder/Tank/internal/cutover/pg"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
)

const (
	serveLock = "tank:serve"

	candidatesSQL = `SELECT s.session_id, s.status,
  EXISTS (SELECT 1 FROM tank.agent_messages m WHERE m.session_id = s.session_id AND m.seq IS NOT NULL) AS begun
FROM tank.agent_sessions s JOIN ops.agent_sessions o USING (session_id) ORDER BY s.session_id`

	begunSQL = `SELECT EXISTS (SELECT 1 FROM tank.agent_messages WHERE session_id = @session AND seq IS NOT NULL)`
)

type Deps struct {
	DatabaseURL      string
	DataDir          string
	Sources          record.Record
	Chats            pg.Chats
	Secrets          *redact.Set
	CompactionTokens int
	Build            string
	Clock            clock.Clock
	Log              *slog.Logger
}

type Importer struct {
	Deps
}

type Finding struct {
	SessionID string `json:"session_id"`
	Reason    string `json:"reason"`
}

type Imported struct {
	SessionID string `json:"session_id"`
	Messages  int    `json:"messages"`
	Inputs    int    `json:"inputs"`
	Responses int    `json:"responses"`
	Results   int    `json:"results"`
	Shortened bool   `json:"shortened"`
}

type Report struct {
	Applied  bool       `json:"applied"`
	Imported []Imported `json:"imported"`
	Before   []string   `json:"imported_before"`
	Empty    []Finding  `json:"starts_empty"`
	Left     []Finding  `json:"left"`
	Resumed  []string   `json:"resumed_items"`
}

type candidate struct {
	SessionID string
	Status    rows.SessionStatus
	Begun     bool
}

var errDry = errors.New("nothing is kept")

func New(d Deps) (*Importer, error) {
	switch {
	case d.DatabaseURL == "":
		return nil, fault.Value("DATABASE_URL is not set")
	case d.DataDir == "":
		return nil, fault.Value("The data directory is not set")
	case d.CompactionTokens <= 0:
		return nil, fault.Value("The import needs the size at which conversations are compacted")
	case d.Clock == nil:
		return nil, fault.Value("The import needs a clock")
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	return &Importer{Deps: d}, nil
}

func (i *Importer) Run(ctx context.Context, dir string, apply bool) (report Report, err error) {
	found, err := readManifest(dir)
	if err != nil {
		return report, err
	}
	err = i.locked(ctx, func(ctx context.Context, s *store.Store) error {
		mark, err := i.mark()
		if err != nil {
			return err
		}
		if err := s.CheckVersion(ctx); err != nil {
			return err
		}
		if report, err = i.all(ctx, s, dir, found, apply); err != nil || !apply {
			return err
		}
		converter, err := pg.New(pg.Deps{
			Store: s, Sources: i.Sources, Chats: i.Chats, Now: mark.Now, Build: i.Build, Log: i.Log,
		})
		if err != nil {
			return err
		}
		report.Resumed, err = converter.Resume(ctx)
		return err
	})
	return report, err
}

func (i *Importer) mark() (*cutover.Mark, error) {
	state, err := cutover.ReadState(i.DataDir)
	switch {
	case err != nil:
		return nil, err
	case state.BackAt != nil:
		return nil, fault.Runtime("The way back has begun and is not finished; run tank cutover back again")
	case state.ReleasedAt != nil:
		return nil, fault.Runtime("The new version has been working since %s; conversations can only be imported before that",
			state.ReleasedAt.UTC().Format(time.RFC3339))
	case state.Mark == nil:
		return nil, fault.Runtime("%s has no mark of a conversion; run tank cutover pg first", cutover.StateFile)
	}
	return state.Mark, nil
}

func (i *Importer) locked(ctx context.Context, fn func(ctx context.Context, s *store.Store) error) error {
	s, err := store.Open(ctx, store.Config{URL: i.DatabaseURL, MinConn: 1, MaxConn: 4, Clock: i.Clock, Log: i.Log})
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
	err = fn(guarded, s)
	if err != nil && ctx.Err() == nil && guarded.Err() != nil {
		return context.Cause(guarded)
	}
	return err
}

func (i *Importer) all(ctx context.Context, s *store.Store, dir string, found manifest, apply bool) (Report, error) {
	report := Report{
		Applied: apply, Imported: []Imported{}, Before: []string{}, Empty: []Finding{}, Left: []Finding{}, Resumed: []string{},
	}
	candidates, err := store.Collect[candidate](ctx, s, candidatesSQL, nil)
	if err != nil {
		return report, err
	}
	questions, err := readQuestions(ctx, s, i.Chats.Names)
	if err != nil {
		return report, err
	}
	files, reasons := map[string]exported{}, map[string]string{}
	for _, e := range found.Sessions {
		files[e.SessionID] = e
	}
	for _, f := range found.Left {
		reasons[f.SessionID] = "the conversation is over in OpenMA: " + f.Reason
	}
	for _, f := range found.Failed {
		reasons[f.SessionID] = "the conversation could not be exported: " + f.Reason
	}
	for _, c := range candidates {
		file, saved := files[c.SessionID]
		delete(files, c.SessionID)
		switch {
		case c.Begun:
			report.Before = append(report.Before, c.SessionID)
			continue
		case c.Status == rows.SessionClosed:
			if saved {
				report.Left = append(report.Left, Finding{c.SessionID, "the session is closed"})
			}
			continue
		case !saved:
			reason := reasons[c.SessionID]
			if reason == "" {
				reason = "the export does not hold this session"
			}
			report.Empty = append(report.Empty, Finding{c.SessionID, reason})
			continue
		}
		done, reason, err := i.session(ctx, s, dir, file, questions, apply)
		switch {
		case err != nil:
			return report, err
		case reason != "":
			i.Log.WarnContext(ctx, "A conversation was not imported", "session_id", c.SessionID, "reason", reason)
			report.Empty = append(report.Empty, Finding{c.SessionID, reason})
		default:
			i.Log.InfoContext(ctx, "A conversation was read", "session_id", c.SessionID, "messages", done.Messages, "applied", apply)
			report.Imported = append(report.Imported, done)
		}
	}
	for id := range files {
		report.Left = append(report.Left, Finding{id, "the session is not in the new database"})
	}
	slices.SortFunc(report.Left, func(a, b Finding) int { return strings.Compare(a.SessionID, b.SessionID) })
	return report, nil
}

func (i *Importer) session(
	ctx context.Context, s *store.Store, dir string, file exported, questions map[string]int64, apply bool,
) (done Imported, reason string, err error) {
	events, err := file.read(dir)
	if err != nil {
		return done, unusable(err), otherwise(err)
	}
	err = s.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		done, reason = Imported{}, ""
		locked, err := agentdb.LockSessions(ctx, tx, file.SessionID)
		if err != nil {
			return err
		}
		session, ok := locked[file.SessionID]
		begun, _, err := store.One[bool](ctx, tx, begunSQL, pgx.NamedArgs{"session": file.SessionID})
		if err != nil {
			return err
		}
		if !ok || begun {
			return fault.Runtime("The session %s has changed during the import", file.SessionID)
		}
		p, err := i.plan(ctx, tx, session, events, questions)
		if err != nil {
			reason = unusable(err)
			return otherwise(err)
		}
		if p.counts.Responses == 0 {
			reason = "the agent has not answered in it yet"
			return nil
		}
		for _, m := range p.messages {
			if _, err := agentdb.Append(ctx, tx, m); err != nil {
				return err
			}
		}
		done = p.counts
		if !apply {
			return errDry
		}
		return nil
	})
	if errors.Is(err, errDry) {
		err = nil
	}
	return done, reason, err
}

func (i *Importer) plan(
	ctx context.Context, tx store.Tx, session rows.Session, events []event, questions map[string]int64,
) (planned, error) {
	before, err := readOld(ctx, tx, session.SessionID)
	if err != nil {
		return planned{}, readError{err}
	}
	waiting, err := agentdb.Waiting(ctx, tx, session.SessionID)
	if err != nil {
		return planned{}, readError{err}
	}
	clean := cleaner{i.Secrets}
	entries, err := before.convert(events, clean, session.OpenedAt)
	if err != nil {
		return planned{}, err
	}
	k := &keys{
		sessionID: session.SessionID, questions: questions, reminders: before.reminders, reminded: int(session.RemindersSent),
		waiting: map[string]bool{}, used: map[string]bool{},
	}
	for _, m := range waiting {
		k.waiting[*m.DedupKey] = true
	}
	return k.plan(entries, clean, i.CompactionTokens/2)
}

type readError struct{ error }

func (e readError) Unwrap() error { return e.error }

func unusable(err error) string {
	if refused(err) {
		return err.Error()
	}
	return ""
}

func otherwise(err error) error {
	if refused(err) {
		return nil
	}
	return err
}

func refused(err error) bool {
	var read readError
	var known *fault.Error
	return err != nil && !errors.As(err, &read) && errors.As(err, &known) && known.Kind == fault.ValueError
}
