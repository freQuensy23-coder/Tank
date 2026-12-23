package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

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

type level struct {
	store *Store
	tx    pgx.Tx
	hooks []func(ctx context.Context)
}

type body func(ctx context.Context, tx Tx) error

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
		return nil, translate(safe, err)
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
	return translate(safe, l.tx.Commit(safe))
}

func (l *level) rollback(ctx context.Context) {
	safe, cancel := critical(ctx)
	defer cancel()
	if err := l.tx.Rollback(safe); err != nil {
		l.store.log.Warn("Rollback failed; the connection is discarded")
	}
}

func (s *Store) transact(ctx context.Context, admit func(ctx context.Context, tx pgx.Tx) (bool, error), fn body) (bool, error) {
	if err := s.ready(ctx); err != nil {
		return false, err
	}
	hooks, admitted, err := s.attempt(ctx, admit, fn)
	if err != nil {
		return admitted, err
	}
	for _, hook := range hooks {
		hook(Detached(context.WithoutCancel(ctx)))
	}
	return admitted, nil
}

func (s *Store) attempt(ctx context.Context, admit func(ctx context.Context, tx pgx.Tx) (bool, error), fn body) ([]func(context.Context), bool, error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, false, translate(ctx, err)
	}
	defer conn.Release()
	root, err := s.begin(ctx, conn)
	if err != nil {
		return nil, false, err
	}
	admitted := true
	err = root.settle(ctx, func() error {
		if admit != nil {
			var err error
			if admitted, err = admit(ctx, root.tx); err != nil || !admitted {
				return translate(ctx, err)
			}
		}
		return fn(marked(ctx, s), root)
	})
	return root.hooks, admitted, err
}

func (s *Store) InTx(ctx context.Context, fn func(ctx context.Context, tx Tx) error) error {
	_, err := s.transact(ctx, nil, fn)
	return err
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
