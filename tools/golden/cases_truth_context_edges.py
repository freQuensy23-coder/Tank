import copy
import random
from datetime import timedelta

from cases_truth_context_fuzz import END, liquidity_inputs
from cases_truth_context_fuzz_supply import freshness_inputs, supply_inputs

from tank.util import iso

TIME_FIELDS = ("as_of", "observed_at", "exchange_ts", "settlement_time")
MOMENTS = (1797768000, 1797768000.25, 1797768000123, "1797760000", None)
SNAPSHOT_AT = {"supply_truth": 1, "data_confidence": 1, "available_field_freshness": 0}


def rarely(rng, share, change):
    if rng.random() < share:
        change()


def supply_edges(rng, row, instruments):
    owner = rng.random()
    if owner < 0.1:
        row["token_id"] = rng.choice([None, "btc:BTC", 7])
    elif owner < 0.3:
        del row["token_id"]
        row["instrument_id"] = rng.choice(
            [*(item["instrument_id"] for item in instruments), "nowhere:x", None]
        )
    rarely(rng, 0.15, lambda: row.update(metric_key=rng.choice(["bybit.oi", "a", None])))
    rarely(rng, 0.05, lambda: row.update(available=rng.choice([None, 0, "no"])))
    rarely(rng, 0.1, lambda: row.update(ts=iso(END - timedelta(milliseconds=rng.randrange(9000)))))
    rarely(rng, 0.1, lambda: row.update(ts=rng.choice(MOMENTS)))
    rarely(rng, 0.15, lambda: row.update({rng.choice(TIME_FIELDS): row.pop("ts")}))
    rarely(rng, 0.03, lambda: row.update(ts="soon", available=rng.random() < 0.3))


def snapshot_edges(rng, snapshot):
    for row in snapshot["supply"]:
        supply_edges(rng, row, snapshot["instruments"])
    for row in snapshot["instruments"]:
        rarely(rng, 0.1, lambda row=row: row.update(token_id=rng.choice([None, "t:T"])))
        rarely(rng, 0.1, lambda row=row: row.update(market_type=rng.choice(["SPOT", "PERP_INVERSE", None])))
        rarely(rng, 0.1, lambda row=row: row.update(venue=rng.choice(["okx", "bybit", None])))
        rarely(rng, 0.1, lambda row=row: row.update(tier=rng.choice(["hot", "BASE", None])))
    for row in snapshot["semantics"]:
        rarely(rng, 0.3, lambda row=row: row.update(cadence_s=rng.choice([0, 12.345678, 90, None])))
        rarely(rng, 0.2, lambda row=row: row.update(source_interval_s=rng.choice([0, 0.1234567, 3600])))
        rarely(rng, 0.2, lambda row=row: row.update(instrument_id=rng.choice(["bybit:perp:T", None])))


def edges():
    rng = random.Random(20261225)
    for index in range(40):
        args = liquidity_inputs(rng, True)
        for book in args[-1]["liquidity"]["books"]:
            behind = rng.choice([0, 1000, 1001, 1500, 1999, 2000])
            book["latest_at"] = iso(END - timedelta(milliseconds=behind))
        yield "liquidity_truth", f"book-times-{index}", args
    drawn = [*supply_inputs(rng), *(case for case in freshness_inputs(rng) if case[0] != "capture_cadence")]
    for name, label, args in rng.sample(drawn, 240):
        args = copy.deepcopy(list(args))
        snapshot_edges(rng, args[SNAPSHOT_AT[name]])
        yield name, f"edge-{label}", args
