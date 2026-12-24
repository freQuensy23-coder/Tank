package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const mostRepeats = 3

type markKey struct{}

type mark struct {
	store *Store
	outer *mark
}

func inside(ctx context.Context, s *Store) bool {
	m, _ := ctx.Value(markKey{}).(*mark)
	for ; m != nil; m = m.outer {
		if m.store == s {
			return true
		}
	}
	return false
}

func marked(ctx context.Context, s *Store) context.Context {
	if inside(ctx, s) {
		return ctx
	}
	outer, _ := ctx.Value(markKey{}).(*mark)
	return context.WithValue(ctx, markKey{}, &mark{store: s, outer: outer})
}

func Detached(ctx context.Context) context.Context {
	return context.WithValue(ctx, markKey{}, (*mark)(nil))
}

func critical(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), criticalTimeout)
}

func unanswered(safe context.Context, err error) error {
	err = translate(safe, err)
	if errors.Is(err, context.DeadlineExceeded) {
		return &sqlError{kind: "OperationalError", cause: err}
	}
	return err
}

type level struct {
	store *Store
	tx    pgx.Tx
	hooks []func(ctx context.Context)
}

type beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

func (s *Store) begin(ctx context.Context, on beginner) (*level, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	safe, cancel := critical(ctx)
	defer cancel()
	tx, err := on.Begin(safe)
	if err != nil {
		return nil, unanswered(safe, err)
	}
	return &level{store: s, tx: tx}, nil
}

func (l *level) settle(ctx context.Context, run func() error) error {
	returned := false
	defer func() {
		if !returned {
			l.rollback(ctx)
		}
	}()
	err := run()
	returned = true
	if err != nil {
		l.rollback(ctx)
		return err
	}
	safe, cancel := critical(ctx)
	defer cancel()
	return unanswered(safe, l.tx.Commit(safe))
}

func (l *level) rollback(ctx context.Context) {
	safe, cancel := critical(ctx)
	defer cancel()
	if err := l.tx.Rollback(safe); err != nil {
		l.store.log.Warn("Rollback failed; the connection is discarded")
	}
}

func (s *Store) InTx(ctx context.Context, fn func(ctx context.Context, tx Tx) error) error {
	if err := s.ready(ctx); err != nil {
		return err
	}
	hooks, err := s.attempt(ctx, fn)
	for repeat := 1; repeat <= mostRepeats && conflicted(err) && ctx.Err() == nil; repeat++ {
		s.log.Warn("Transaction repeated after a conflict", "error", fault.KindOf(err), "repeat", repeat)
		hooks, err = s.attempt(ctx, fn)
	}
	if err != nil {
		return err
	}
	for _, hook := range hooks {
		hook(Detached(context.WithoutCancel(ctx)))
	}
	return nil
}

func (s *Store) attempt(ctx context.Context, fn func(ctx context.Context, tx Tx) error) ([]func(context.Context), error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, translate(ctx, err)
	}
	defer conn.Release()
	root, err := s.begin(ctx, conn)
	if err != nil {
		return nil, err
	}
	err = root.settle(ctx, func() error { return fn(marked(ctx, s), root) })
	return root.hooks, err
}

func (l *level) InTx(ctx context.Context, fn func(ctx context.Context, tx Tx) error) error {
	child, err := l.store.begin(ctx, l.tx)
	if err != nil {
		return err
	}
	if err := child.settle(ctx, func() error { return fn(marked(ctx, l.store), child) }); err != nil {
		return err
	}
	l.hooks = append(l.hooks, child.hooks...)
	return nil
}

func (l *level) AfterCommit(fn func(ctx context.Context)) { l.hooks = append(l.hooks, fn) }

func (l *level) Pgx() pgx.Tx { return l.tx }

func (l *level) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	found, err := l.tx.Query(ctx, sql, args...)
	return wrapRows(ctx, found, err)
}

func (l *level) Exec(ctx context.Context, sql string, args ...any) (int64, error) {
	tag, err := l.tx.Exec(ctx, sql, args...)
	return tag.RowsAffected(), translate(ctx, err)
}
