package sources

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/entryerrors"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const longestNote = 500

func (s *Service) poll(ctx context.Context, f *feed) {
	p := &poll{Service: s, feed: f}
	var found reading
	err := fault.Guard(func() error { return p.load(ctx) })
	if err != nil {
		p.unread(ctx, "cannot load the state of a feed", err)
		return
	}
	err = fault.Guard(func() (err error) {
		if found, err = p.read(ctx); err != nil {
			return err
		}
		return p.finish(ctx, &found)
	})
	if err == nil {
		p.report(found)
		return
	}
	if ctx.Err() != nil {
		return
	}
	s.Log.Warn("source feed read", "feed", f.label(), "ok", false, "class", fault.KindOf(err), "at", fault.Site(err),
		"items", p.stored.inserted)
	if err := fault.Guard(func() error { return p.fail(ctx, err) }); err != nil {
		p.unread(ctx, "cannot store a failed feed read", err)
	}
}

func (p *poll) unread(ctx context.Context, message string, err error) {
	if ctx.Err() == nil {
		p.Log.Error(message, "feed", p.feed.label(), "class", fault.KindOf(err), "at", fault.Site(err))
	}
}

func (p *poll) report(found reading) {
	line := p.Log.Info
	if found.failed || len(found.errors) > 0 || found.gap || len(found.gaps) > 0 {
		line = p.Log.Warn
	}
	line("source feed read", "feed", p.feed.label(), "ok", !found.failed, "unchanged", found.unchanged,
		"items", p.stored.inserted, "duplicates", len(p.stored.duplicates), "entry_errors", len(found.errors),
		"boundary_lost", found.gap)
}

func (p *poll) load(ctx context.Context) error {
	state, known, err := store.One[feedState](ctx, p.Store, `SELECT cursor, reported_errors, last_ok_at FROM tank.feeds
		WHERE source_id = @source AND feed = @feed`, pgx.NamedArgs{"source": p.feed.source.id, "feed": p.feed.key})
	if err != nil {
		return err
	}
	if !known {
		return fault.Runtime("The feed of source %s has no row in tank.feeds", p.feed.source.id)
	}
	p.state = state
	p.cursor, err = readCursor(state.Cursor)
	return err
}

func (p *poll) finish(ctx context.Context, found *reading) error {
	ready, refused := p.prepare(p.feed, found.entries, p.first())
	found.errors = append(found.errors, refused...)
	noted := found.errors
	if p.feed.source.id == socialSource {
		noted = append(slices.Clone(found.failures), refused...)
	} else if len(found.errors) > 0 {
		found.cursor = found.cursor.unvalidated()
		if !found.gap && slices.ContainsFunc(found.errors, holdsBoundary) {
			found.cursor = found.cursor.with("boundary", p.cursor.fields["boundary"])
		}
	}
	changed, err := found.cursor.changed(p.cursor)
	if err != nil {
		return err
	}
	result := newsdb.PollResult{OK: !found.failed, Cursor: changed, LastError: noteOf(noted, found.gap, found.gaps)}
	if found.failed && result.LastError == nil {
		text := "The X run failed"
		result.LastError = &text
	}
	var done stored
	if err = p.record(ctx, result, found.errors, func(ctx context.Context, tx store.Tx) (_ []string, err error) {
		done, err = p.insert(ctx, tx, p.feed, ready)
		return done.shown, err
	}); err != nil {
		return err
	}
	p.committed(p.feed, done)
	p.stored.add(done)
	return nil
}

func holdsBoundary(e contracts.EntryError) bool { return e.Reason != proposalLost }

func (p *poll) fail(ctx context.Context, cause error) error {
	changed, err := p.cursor.unvalidated().changed(p.cursor)
	if err != nil {
		return err
	}
	text := cause.Error()
	result := newsdb.PollResult{Cursor: changed, LastError: &text}
	var paused *pausedError
	if errors.As(cause, &paused) {
		until := p.Clock.Now().Add(paused.after)
		result.NotBefore = &until
	}
	return p.record(ctx, result, reportsOf(cause), func(context.Context, store.Tx) ([]string, error) { return nil, nil })
}

func (p *poll) record(
	ctx context.Context, result newsdb.PollResult, errs []contracts.EntryError,
	insert func(ctx context.Context, tx store.Tx) (shown []string, err error),
) error {
	result.SourceID, result.Feed, result.Now = p.feed.source.id, p.feed.key, p.Clock.Now()
	fresh, freshKeys, seen, err := entryerrors.Fresh(result.SourceID, p.feed.url, errs, p.state.ReportedErrors)
	if err != nil {
		return err
	}
	return p.settled(ctx, func(ctx context.Context) error {
		return p.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			shown, err := insert(ctx, tx)
			if err != nil {
				return err
			}
			if len(fresh) == 0 {
				err = p.write(ctx, tx, result, seen)
			} else {
				err = p.writeWithNotice(ctx, tx, result, fresh, freshKeys, seen)
			}
			if err != nil {
				return err
			}
			return p.show(ctx, tx, shown)
		})
	})
}

func (p *poll) writeWithNotice(
	ctx context.Context, tx store.Tx, result newsdb.PollResult, fresh []contracts.EntryError, freshKeys, seen []string,
) error {
	err := tx.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := p.write(ctx, tx, result, seen); err != nil {
			return err
		}
		return p.Notices.EntryErrors(ctx, tx, result.SourceID, p.feed.url, fresh, result.Now)
	})
	if err == nil || ctx.Err() != nil {
		return err
	}
	p.Log.Error("entry errors are reported again after the next read", "feed", p.feed.label(),
		"class", fault.KindOf(err), "at", fault.Site(err))
	known := slices.DeleteFunc(slices.Clone(seen), func(key string) bool { return slices.Contains(freshKeys, key) })
	return p.write(ctx, tx, result, known)
}

func (p *poll) write(ctx context.Context, tx store.Tx, result newsdb.PollResult, seen []string) error {
	next, changed := entryerrors.Remember(p.state.ReportedErrors, seen, result.OK, result.Now)
	if changed {
		result.ReportedErrors = next
	}
	return newsdb.FinishPoll(ctx, tx, result)
}

func noteOf(errs []contracts.EntryError, gap bool, gaps []string) *string {
	var notes []string
	if gap {
		notes = append(notes, boundaryLost)
	}
	if len(gaps) > 0 {
		notes = append(notes, socialGap+" @"+strings.Join(gaps, " @"))
	}
	for _, one := range errs {
		note := one.Reason
		if account, ok := one.Extra["account"].(string); ok && account != "" {
			note += " @" + account
		}
		if one.Error != "" {
			note += ": " + one.Error
		}
		if !slices.Contains(notes, note) {
			notes = append(notes, note)
		}
	}
	if len(notes) == 0 {
		return nil
	}
	text := pytext.Slice(strings.Join(notes, "; "), 0, longestNote)
	return &text
}

func (s *Service) fastNow(ctx context.Context, q store.Querier, sourceID, feed string, now time.Time) (bool, error) {
	open, _, err := store.One[bool](ctx, q, `SELECT coalesce(max(fast_until) > @now::timestamptz, false) FROM tank.feeds
		WHERE source_id = @source AND feed = @feed`, pgx.NamedArgs{"source": sourceID, "feed": feed, "now": now})
	return open, err
}
