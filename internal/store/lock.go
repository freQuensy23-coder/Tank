package store

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	lockPollLow  = 50 * time.Millisecond
	lockPollHigh = 200 * time.Millisecond
)

func LockID(key string) int64 {
	digest := sha256.Sum256([]byte(key))
	return int64(binary.BigEndian.Uint64(digest[:8]))
}

func tryLock(key string) func(ctx context.Context, tx pgx.Tx) (bool, error) {
	id := LockID(key)
	return func(ctx context.Context, tx pgx.Tx) (bool, error) {
		var ok bool
		err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1) AS ok", id).Scan(&ok)
		return ok, err
	}
}

func (s *Store) WithLock(ctx context.Context, key string, fn func(ctx context.Context, tx Tx) error) error {
	return s.poll(ctx, key, nil, fn)
}

func (s *Store) WithLockWait(ctx context.Context, key string, wait time.Duration, fn func(ctx context.Context, tx Tx) error) error {
	start := s.clock.Mono()
	return s.poll(ctx, key, func() time.Duration { return wait - (s.clock.Mono() - start) }, fn)
}

func (s *Store) poll(ctx context.Context, key string, remaining func() time.Duration, fn body) error {
	if err := s.ready(ctx); err != nil {
		return err
	}
	for {
		admitted, err := s.transact(ctx, tryLock(key), fn)
		if admitted || err != nil {
			return err
		}
		pause := s.clock.Jitter(lockPollLow, lockPollHigh)
		if remaining != nil {
			left := remaining()
			if left <= 0 {
				return ErrLockTimeout
			}
			pause = min(pause, left)
		}
		if err := s.clock.Sleep(ctx, pause); err != nil {
			return err
		}
	}
}

func (l *level) WithLock(ctx context.Context, key string, fn func(ctx context.Context, tx Tx) error) error {
	return l.InTx(ctx, func(ctx context.Context, tx Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", LockID(key)); err != nil {
			return err
		}
		return fn(ctx, tx)
	})
}

func (l *level) WithLockWait(ctx context.Context, key string, wait time.Duration, fn func(ctx context.Context, tx Tx) error) error {
	return l.InTx(ctx, func(ctx context.Context, tx Tx) error {
		if err := acquireWithin(ctx, tx, key, wait); err != nil {
			return err
		}
		return fn(ctx, tx)
	})
}

func acquireWithin(ctx context.Context, tx Tx, key string, wait time.Duration) error {
	if wait <= 0 {
		ok, err := tryLock(key)(ctx, tx.Pgx())
		if err != nil {
			return translate(ctx, err)
		}
		if !ok {
			return ErrLockTimeout
		}
		return nil
	}
	limit := strconv.FormatInt(max(1, wait.Milliseconds()), 10) + "ms"
	var previous string
	err := tx.Pgx().QueryRow(ctx, "SELECT current_setting('lock_timeout')").Scan(&previous)
	if err != nil {
		return translate(ctx, err)
	}
	const set = "SELECT set_config('lock_timeout', $1, true)"
	if _, err := tx.Exec(ctx, set, limit); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", LockID(key)); err != nil {
		if hasState(err, codeLockNotAvailable) {
			return ErrLockTimeout
		}
		return err
	}
	_, err = tx.Exec(ctx, set, previous)
	return err
}
