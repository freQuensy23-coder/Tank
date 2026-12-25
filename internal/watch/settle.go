package watch

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const oneWatch = `SELECT watch_id, event_id, token_id, kind, origin, role, text, expr, source_id, due_at, expires_at, status,
	needs_clear, fired_at, consumed_at, created_at, every_min FROM tank.watches WHERE watch_id = @id`

const SettleBudget = 8 * time.Second

var errSettled = errors.New("the row was settled meanwhile")

func Settle(ctx context.Context, s *store.Store, most time.Duration, run func(ctx context.Context, tx store.Tx) error) error {
	limited, cancel := context.WithTimeout(ctx, most)
	defer cancel()
	if err := s.InTx(limited, run); !errors.Is(err, errSettled) {
		return err
	}
	return nil
}

func Changed(changed bool, err error) error {
	if err == nil && !changed {
		return errSettled
	}
	return err
}

func Current(ctx context.Context, tx store.Tx, watchID string) (w rows.Watch, found bool, err error) {
	return store.One[rows.Watch](ctx, tx, oneWatch, pgx.NamedArgs{"id": watchID})
}
