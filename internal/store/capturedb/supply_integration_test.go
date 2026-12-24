//go:build integration

package capturedb_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func add(t *testing.T, s *store.Store, readings ...rows.SupplyObs) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		for _, reading := range readings {
			if err := capturedb.AddSupply(ctx, tx, reading); err != nil {
				return err
			}
		}
		return nil
	})
}

func reading(kind rows.SupplyKind, chain string, ts time.Time, mark string) rows.SupplyObs {
	return rows.SupplyObs{TokenID: "aave", Kind: kind, Chain: chain, TS: ts, Payload: record.Record{"mark": mark}}
}

func marks(found []rows.SupplyObs) string {
	text := ""
	for _, obs := range found {
		text += record.Str(obs.Payload, "mark")
	}
	return text
}

func TestASupplyReadingIsStoredOnceAndReadBack(t *testing.T) {
	s, ctx, now := testkit.Postgres(t), testkit.Context(t), testkit.Now()
	reason := "NO_\x00DATA"
	full := rows.SupplyObs{TokenID: "aave", Kind: rows.SupplyLending, TS: now, Payload: record.Record{
		"pools": []any{record.Record{"utilization": 0.5, "supply": 14400.0, "count": json.Number("3"), "note": "a\x00b\xed\xa0\x80<", "gone": nil}},
	}}
	failed := rows.SupplyObs{TokenID: "aave", Kind: rows.SupplyUnlocks, TS: now, Reason: &reason}
	add(t, s, full, failed)
	second := full
	second.Payload = record.Record{"pools": []any{}}
	add(t, s, second)
	found, err := capturedb.NewestSupply(ctx, s, "aave", now)
	if err != nil || len(found) != 2 {
		t.Fatalf("%+v %v", found, err)
	}
	text, err := record.Canonical(found[0].Payload)
	if err != nil || text != `{"pools":[{"count":3,"gone":null,"note":"ab<","supply":14400.0,"utilization":0.5}]}` {
		t.Fatalf("%s %v", text, err)
	}
	if found[0].Reason != nil || !found[0].TS.Equal(now) || found[0].Chain != "" {
		t.Fatalf("%+v", found[0])
	}
	if found[1].Reason == nil || *found[1].Reason != "NO_DATA" || found[1].Payload == nil || len(found[1].Payload) != 0 {
		t.Fatalf("%+v", found[1])
	}
}

func TestAnUnknownSupplyKindIsRefused(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	err := s.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return capturedb.AddSupply(ctx, tx, reading("BURNS", "", testkit.Now(), "x"))
	})
	if fault.KindOf(err) != "CheckViolation" {
		t.Fatal(err)
	}
}

func TestSupplyIsReadAsKnownAtTheCutoff(t *testing.T) {
	s, ctx, now := testkit.Postgres(t), testkit.Context(t), testkit.Now()
	add(t, s,
		reading(rows.SupplyChainLiquidity, "Ethereum", *at(-2), "a"), reading(rows.SupplyChainLiquidity, "Ethereum", now, "b"),
		reading(rows.SupplyChainLiquidity, "Ethereum", now.Add(time.Microsecond), "c"), reading(rows.SupplyChainLiquidity, "Arbitrum", *at(-2), "d"),
		reading(rows.SupplyInventory, "", *at(-3), "e"), reading(rows.SupplyInventory, "", *at(-1), "f"), reading(rows.SupplyInventory, "", *at(2), "g"),
	)
	other := reading(rows.SupplyInventory, "", now, "z")
	other.TokenID = "crv"
	add(t, s, other)
	newest, err := capturedb.NewestSupply(ctx, s, "aave", now)
	if err != nil || marks(newest) != "dbf" {
		t.Fatalf("%s %v", marks(newest), err)
	}
	since, err := capturedb.SupplySince(ctx, s, "aave", rows.SupplyChainLiquidity, *at(-2), now)
	if err != nil || marks(since) != "dab" {
		t.Fatalf("%s %v", marks(since), err)
	}
	since, err = capturedb.SupplySince(ctx, s, "aave", rows.SupplyInventory, *at(-2), *at(2))
	if err != nil || marks(since) != "fg" {
		t.Fatalf("%s %v", marks(since), err)
	}
}

func TestAFailedReadingDoesNotHideTheLastAvailableOne(t *testing.T) {
	s, ctx, now := testkit.Postgres(t), testkit.Context(t), testkit.Now()
	reason := "RPC_FAILED"
	failed := reading(rows.SupplyInventory, "", now, "c")
	failed.Reason = &reason
	never := reading(rows.SupplyLending, "", now, "d")
	never.Reason = &reason
	add(t, s, reading(rows.SupplyInventory, "", *at(-2), "a"), reading(rows.SupplyInventory, "", *at(-1), "b"), failed, never,
		reading(rows.SupplyInventory, "", *at(1), "e"), reading(rows.SupplyChainLiquidity, "Ethereum", now, "f"))
	newest, err := capturedb.NewestSupply(ctx, s, "aave", now)
	if err != nil || marks(newest) != "fcd" {
		t.Fatalf("%s %v", marks(newest), err)
	}
	available, err := capturedb.NewestAvailableSupply(ctx, s, "aave", now)
	if err != nil || marks(available) != "fb" {
		t.Fatalf("%s %v", marks(available), err)
	}
}

func TestInventoryIsKeptLongerThanOtherSupply(t *testing.T) {
	s, ctx, now := testkit.Postgres(t), testkit.Context(t), testkit.Now()
	const day = 24.0
	add(t, s,
		reading(rows.SupplyInventory, "", *at(-91 * day), "a"), reading(rows.SupplyInventory, "", *at(-90 * day), "b"), reading(rows.SupplyInventory, "", *at(-8 * day), "c"),
		reading(rows.SupplyUnlocks, "", *at(-8 * day), "d"), reading(rows.SupplyUnlocks, "", *at(-7 * day), "e"),
		reading(rows.SupplyWalletFlows, "", *at(-8 * day), "f"), reading(rows.SupplyFundamentals, "", *at(-1), "g"),
	)
	count, err := capturedb.DeleteSupply(ctx, s, now)
	if err != nil || count != 3 {
		t.Fatalf("%d %v", count, err)
	}
	left, err := store.Collect[string](ctx, s, "SELECT string_agg(payload ->> 'mark', '' ORDER BY payload ->> 'mark') FROM tank.supply_obs", nil)
	if err != nil || left[0] != "bceg" {
		t.Fatalf("%q %v", left, err)
	}
}
