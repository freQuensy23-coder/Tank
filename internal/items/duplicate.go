package items

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const contentLock = "content:"

func LockContents(ctx context.Context, tx store.Tx, contentHashes []string) error {
	keys := make([]int64, 0, len(contentHashes))
	for _, hash := range contentHashes {
		keys = append(keys, store.LockID(contentLock+hash))
	}
	if len(keys) == 0 {
		return nil
	}
	slices.Sort(keys)
	_, err := store.Affected(ctx, tx, `SELECT pg_advisory_xact_lock(k) FROM unnest(@keys::bigint[]) AS k`,
		pgx.NamedArgs{"keys": slices.Compact(keys)})
	return err
}

func FindOriginal(ctx context.Context, tx store.Tx, item rows.Item, same SamePublication) (itemID string, found bool, err error) {
	if released, _ := item.Meta[MetaRecaptured].(bool); released || item.ContentHash == nil {
		return "", false, nil
	}
	stored, err := store.Collect[rows.Item](ctx, tx, `SELECT `+columns+` FROM tank.items
		WHERE content_hash = @hash AND item_id <> @id AND status NOT IN ('DUPLICATE', 'EVIDENCE')
		ORDER BY observed_at, item_id COLLATE "C"`,
		pgx.NamedArgs{"hash": *item.ContentHash, "id": item.ItemID})
	if err != nil {
		return "", false, err
	}
	for _, candidate := range stored {
		if same(candidate, item) {
			return candidate.ItemID, true, nil
		}
	}
	return "", false, nil
}
