package capturedb

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type TargetKey struct {
	EventID, TokenID string
	Anchor           time.Time
}

func LockHotSet(ctx context.Context, tx store.Tx) error { panic("not implemented") }
func SaveTarget(ctx context.Context, tx store.Tx, t rows.Target, now time.Time) error {
	panic("not implemented")
}
func ApplyCap(ctx context.Context, tx store.Tx, most int, now time.Time) (dropped []string, err error) {
	panic("not implemented")
}
func Active(ctx context.Context, q store.Querier, now time.Time) ([]rows.Target, error) {
	panic("not implemented")
}
func Target(ctx context.Context, q store.Querier, eventID, tokenID string) (*rows.Target, error) {
	panic("not implemented")
}
func RefreshExpiry(ctx context.Context, tx store.Tx, now time.Time) (changed int64, err error) {
	panic("not implemented")
}
func AskAgain(ctx context.Context, tx store.Tx, eventID, tokenID string) (changed bool, err error) {
	panic("not implemented")
}
func DeleteTargets(ctx context.Context, q store.Querier, expiredBefore time.Time) (int64, error) {
	panic("not implemented")
}

func ClaimBackfill(ctx context.Context, q store.Querier, k TargetKey) (claimed bool, err error) {
	panic("not implemented")
}
func FinishBackfill(ctx context.Context, q store.Querier, k TargetKey, status rows.BackfillStatus, reason string) (recorded bool, err error) {
	panic("not implemented")
}

func AddSupply(ctx context.Context, tx store.Tx, s rows.SupplyObs) error { panic("not implemented") }
func NewestSupply(ctx context.Context, q store.Querier, tokenID string, knownBy time.Time) ([]rows.SupplyObs, error) {
	panic("not implemented")
}
func SupplySince(ctx context.Context, q store.Querier, tokenID string, kind rows.SupplyKind, from, knownBy time.Time) ([]rows.SupplyObs, error) {
	panic("not implemented")
}
func DeleteSupply(ctx context.Context, q store.Querier, now time.Time) (int64, error) {
	panic("not implemented")
}
