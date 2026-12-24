package store

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
)

func LockID(key string) int64 {
	digest := sha256.Sum256([]byte(key))
	return int64(binary.BigEndian.Uint64(digest[:8]))
}

func AdvisoryLock(ctx context.Context, tx Tx, key string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", LockID(key))
	return err
}
