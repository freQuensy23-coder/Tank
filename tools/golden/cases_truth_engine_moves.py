import random

from cases_truth_context import under
from cases_truth_engine_fuzz import METRICS

from tank.analysis import truth
from tank.util import iso, parse_time

FEATURES = (
    "spot_volume_up_beyond_normal",
    "spot_volume_within_normal",
    "perp_volume_up_beyond_normal",
    "perp_taker_flow_buy",
    "basis_within_normal",
    "basis_widening",
    "funding_rising",
    "liquidations_first_half_majority",
    "large_ticket_buy_majority",
    "large_tickets_minority",
    "large_ticket_sell_share_rising",
    "exchange_inflows",
    "localized_inventory_transfer",
    "ask_depth_building",
    "ask_replenishment",
)
CUTOFF = "2026-12-20T12:00:00Z"


def select_move(config, window, start, spot, deriv, liquidity, supply, relative, confidence):
    comparisons = {
        name: {"current": {"sign": now}, "other": {"sign": then}, "share_majority": majority}
        for name, now, then, majority in spot["comparisons"]
    }
    spot_given = {
        "venues": [{"sign": sign} for sign in spot["signs"]],
        "direction": spot["direction"],
        "classification": spot["classification"],
        "exact_majority": {"sell": spot["sell_majority"]},
        "cohort_consistent": dict(spot["consistent"]),
        "cohort_comparisons": comparisons,
        "size_profile": spot["profile"],
    }
    increments = deriv["increments"]
    share = None
    if increments:
        total = sum(increments.values())
        share = {name: value / total for name, value in increments.items()} | {"increment_usd": increments}
    derivatives = {
        "synchronized": deriv["synchronized"],
        "per_venue": deriv["per_venue"],
        "incremental_share": share,
        "lead_lag": {"first_mover": deriv["first_mover"]},
        "liquidations": {"complete_venues_total": deriv["liquidations"]},
        "support_features": dict(zip(FEATURES, deriv["features"], strict=True)),
    }
    row = relative | {"r_btc_adj": relative["relative_return"], "start": start, "cutoff": CUTOFF}
    moved = {"windows": {window: row}, "pre_event_runup": {"flag": relative["ran_up"]}}
    evidence = {"supply_in_evidence": supply}
    return under(
        config,
        truth.precise(truth.select_move),
        spot_given,
        derivatives,
        liquidity,
        evidence,
        moved,
        confidence,
        window,
    )


def maybe(rng, share=0.5):
    draw = rng.random()
    return True if draw < share else False if draw < share + (1 - share) * 0.7 else None


def interest(rng):
    span = rng.choice([[-0.05, 0.05], [-0.05, 0.05], [0.01, 0.02], None])
    return {
        "oi_native_chg_pct": rng.choice([0.01, 0.02, 0.0, -0.01, 0.2, 0.2, -0.2, 0.05, None]),
        "native_normal_range": span,
        "oi_class": rng.choice(["REAL_NATIVE", "MIXED", "PRICE_MARKUP", "PRICE_MARKUP", None]),
        "oi_usd_chg_pct": rng.choice([0.3, 0.3, 0.0, -0.1]),
        "usd_beyond": maybe(rng),
    }


def perp_venue(rng, calm):
    states = ["WITHIN", "BELOW"] if calm else ["WITHIN", "BELOW", "ABOVE", None]
    return {
        "funding_vs_normal": rng.choice(states),
        "funding_start": rng.choice([-0.0001, 0.0] if rng.random() < 0.6 else [0.0001, None]),
        "oi_class": rng.choice(["REAL_NATIVE", "PRICE_MARKUP", None]),
        "oi_usd_chg_pct": rng.choice([0.3, -0.1, None]),
    }


def fragmentation(rng, share):
    if rng.random() < 0.15:
        return {}
    names = ("persistent_gap", "funding_beyond_normal", "top_sign_flips")
    return {name: maybe(rng, 0.2) for name in names} | {
        "validated": rng.random() < share,
        "gap_closed_quickly": rng.random() < 0.4,
    }


def selection(rng):
    window = rng.choice(["EVENT", "EVENT", "W4H", "W1H", "W15M"])
    direction = rng.choice(["BUY", "BUY", "SELL", "SELL", "NEUTRAL", None])
    others = [name for name in (*truth.WINDOWS, "EVENT") if name != window]
    turned = rng.random() < 0.25
    profile = {"large_ticket_sell_share": rng.choice([0.7, 0.5, 0.2, None])}
    spot = {
        "signs": [rng.choice([1, -1, 0]) for _ in range(rng.randrange(4))],
        "direction": direction,
        "classification": rng.choice(["BROAD", "BROAD", "CONCENTRATED", "DIVERGENT", "INSUFFICIENT_DATA"]),
        "sell_majority": maybe(rng),
        "consistent": [[name, turned or rng.random() < 0.8] for name in others],
        "comparisons": [
            [name, -1 if turned else rng.choice([1, 0]), rng.choice([1, 1, 0, -1]), maybe(rng, 0.8)]
            for name in others
        ],
        "profile": rng.choice([profile, profile, None]),
    }
    count = rng.choice([0, 1, 2, 2])
    calm = rng.random() < 0.6
    deriv = {
        "synchronized": interest(rng) if rng.random() < 0.9 else None,
        "per_venue": [perp_venue(rng, calm) for _ in range(count)],
        "increments": rng.choice(
            [
                None,
                {"spot": 10.0, "perp": 30.0},
                {"spot": 30.0, "perp": 10.0},
                {"spot": 10.0, "perp": 10.0},
                {"spot": 0.1, "perp": 0.30000000000000004},
            ]
        ),
        "first_mover": rng.choice(["SPOT", "PERP", "SIMULTANEOUS", "UNKNOWN"]),
        "liquidations": {"long": rng.choice([1, 5, None]), "short": rng.choice([1, 9, None])},
        "features": [maybe(rng) for _ in FEATURES],
    }
    bursts = rng.choice([None, 0, 1, 2, 3, 4])
    refilled = None if bursts is None else rng.choice([bursts, bursts, bursts // 2, 0])
    liquidity = {
        "elasticity": {"weak_response": maybe(rng), "excess_response": maybe(rng, 0.3)},
        "depth_drop": rng.choice([None, -0.1, 0.0, 0.3, 0.8]),
        "depth_majority_lost": maybe(rng, 0.25),
        "liquidity_state": rng.choice(["NORMAL", "THIN", "VACUUM", None]),
        "spread_ratio": rng.choice([None, 0.5, 1.0, 1.7]),
        "replenishment": {
            "bursts": bursts,
            "replenished": refilled,
            "resilient_bursts": None if bursts is None else rng.choice([refilled, refilled, 0]),
        },
        "fragmentation": fragmentation(rng, rng.choice([0, 0, 0.6])),
    }
    relative = {
        "relative_return": rng.choice([0.03, 0.03, 0.005, 0.0, -0.01, -0.02, None]),
        "normal_range": rng.choice([[-0.01, 0.01], [-0.01, 0.01], [-0.01, 0.01], None]),
        "ran_up": maybe(rng, 0.2),
    }
    return {
        "config": rng.choice([{}, {}, {"absorption_min_bursts": 3}, {"absorption_min_bursts": 1}]),
        "window": window,
        "start": rng.choice(["2026-12-20T11:30:00Z", "2026-12-20T02:00:00Z", "2026-12-18T12:00:00Z"]),
        "spot": spot,
        "deriv": deriv,
        "liquidity": liquidity,
        "supply": rng.choice(["TRUE", "TRUE", "FALSE", "UNKNOWN"]),
        "relative": relative,
        "confidence": rng.choice(["HIGH", "MEDIUM", "MEDIUM", "MEDIUM", "LOW"]),
    }


def selections():
    rng = random.Random(31)
    for index in range(4000):
        yield f"move-{index}", select_move, selection(rng)


def condition_needs(cutoff, anchor, requirements):
    snapshot = {"cutoff": cutoff, "anchor": anchor and {"ts": anchor}}
    names = ("oi", "funding", "flow", "liquidity")
    found = {name: list(getattr(truth, f"condition_{name}_windows")(snapshot, requirements)) for name in names}
    found["flow"][0] = {name: length for name, length in found["flow"][0].items() if length > 0}
    found["supply"] = truth.condition_supply_windows(snapshot, requirements)
    return found | {"series": truth.condition_series_needs(snapshot, requirements)}


def needs():
    rng = random.Random(77)
    anchors = (None, "2026-12-20T11:50:00Z", "2026-12-20T09:59:59.5Z", "2026-12-18T00:00:00Z", CUTOFF)
    windows = (*truth.WINDOWS, "EVENT", "W3D", None)
    for metric in METRICS:
        for window in windows:
            for index, anchor in enumerate(anchors):
                asked = {"metric": metric} | ({"window": window} if window else {})
                args = {"cutoff": iso(parse_time(CUTOFF)), "anchor": anchor, "requirements": [asked]}
                if metric in ("dc.class", "mt.move_class", "mt.divergence_state") and window:
                    continue
                yield f"{metric}-{window}-{index}", args
    for index in range(120):
        picked = rng.sample(METRICS, rng.randrange(2, 6))
        asked = [{"metric": metric, "window": rng.choice(windows[:-1])} for metric in picked]
        yield f"mixed-{index}", {"cutoff": CUTOFF, "anchor": rng.choice(anchors), "requirements": asked}
