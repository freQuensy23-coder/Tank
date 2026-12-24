package capturedb

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

func AddSupply(ctx context.Context, tx store.Tx, s rows.SupplyObs) error {
	payload := s.Payload
	if payload == nil {
		payload = record.Record{}
	}
	text, err := record.Dumps(payload, record.FingerprintStyle)
	if err != nil {
		return err
	}
	var reason *string
	if s.Reason != nil {
		clean := store.CleanText(*s.Reason)
		reason = &clean
	}
	_, err = tx.Exec(ctx, `INSERT INTO tank.supply_obs (token_id, kind, chain, ts, reason, payload)
VALUES (@token, @kind, @chain, @ts::timestamptz, @reason, @payload::jsonb)
ON CONFLICT (token_id, kind, chain, ts) DO NOTHING`, pgx.NamedArgs{
		"token": s.TokenID, "kind": string(s.Kind), "chain": s.Chain, "ts": s.TS, "reason": reason, "payload": string(store.CleanJSON(text)),
	})
	return err
}

func NewestSupply(ctx context.Context, q store.Querier, tokenID string, knownBy time.Time) ([]rows.SupplyObs, error) {
	return store.Collect[rows.SupplyObs](ctx, q, `SELECT DISTINCT ON (kind, chain) * FROM tank.supply_obs
WHERE token_id = @token AND ts <= @known::timestamptz
ORDER BY kind, chain, ts DESC`, pgx.NamedArgs{"token": tokenID, "known": knownBy})
}

func NewestAvailableSupply(ctx context.Context, q store.Querier, tokenID string, knownBy time.Time) ([]rows.SupplyObs, error) {
	return store.Collect[rows.SupplyObs](ctx, q, `SELECT DISTINCT ON (kind, chain) * FROM tank.supply_obs
WHERE token_id = @token AND ts <= @known::timestamptz AND reason IS NULL
ORDER BY kind, chain, ts DESC`, pgx.NamedArgs{"token": tokenID, "known": knownBy})
}

func SupplySince(ctx context.Context, q store.Querier, tokenID string, kind rows.SupplyKind, from, knownBy time.Time) ([]rows.SupplyObs, error) {
	return store.Collect[rows.SupplyObs](ctx, q, `SELECT * FROM tank.supply_obs
WHERE token_id = @token AND kind = @kind AND ts >= @from::timestamptz AND ts <= @known::timestamptz
ORDER BY ts, chain`, pgx.NamedArgs{"token": tokenID, "kind": string(kind), "from": from, "known": knownBy})
}

func DeleteSupply(ctx context.Context, q store.Querier, now time.Time) (int64, error) {
	return q.Exec(ctx, `DELETE FROM tank.supply_obs
WHERE ts < @now::timestamptz - CASE kind WHEN 'EXCHANGE_INVENTORY' THEN interval '90 days' ELSE interval '7 days' END`, pgx.NamedArgs{"now": now})
}
