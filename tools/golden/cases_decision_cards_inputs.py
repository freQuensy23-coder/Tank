import sys
from copy import deepcopy
from pathlib import Path

sys.path.append(str(Path(__file__).resolve().parents[2] / "tests"))

from test_card_template import card_inputs

ABSENT = object()
AT = "2026-10-20T12:00:00Z"
MOVES = (
    "UNKNOWN",
    "SPOT_LED_ACCUMULATION",
    "SPOT_LED_ACCUMULATION",
    "SPOT_LED_ACCUMULATION",
    "ORGANIC_MIXED",
    "ORGANIC_MIXED",
    "PASSIVE_SPOT_ABSORPTION",
    "SELL_SIDE_ABSORPTION",
    "PERP_LED_CHASE",
    "SHORT_SQUEEZE",
    "PRICE_MARKUP_FAKE_OI",
    "REAL_MARKET_FRAGMENTATION",
    "DISTRIBUTION",
    "LIQUIDITY_VACUUM",
)
FATAL = {"type": "FATAL", "contradiction_id": "c1"}


class Record:
    def __init__(self, rng, base=None):
        self.rng, self.data = rng, {} if base is None else base

    def __call__(self, key, *values, often=0):
        value = self.rng.choice((*values, *(values[:1] * often)))
        self.data.pop(key, None)
        if value is not ABSENT:
            self.data[key] = deepcopy(value)


def decision_input(rng):
    event, assessment, beneficiary = Record(rng), Record(rng), Record(rng)
    event("event_id", "e1", None, ABSENT, often=2)
    event("statement", ABSENT, "S")
    event("event_state", "APPROVED", "live", "PROPOSED", "MONEY-FLOWING", "ANNOUNCED", ABSENT, often=2)
    event("state_verified", True, False, ABSENT, often=2)
    event("lifecycle", "ACTIVE", "INVALIDATED", often=11)
    event("next_milestone", ABSENT, {"milestone_id": "m1"}, "raw", often=5)
    event(
        "contradictions",
        ABSENT,
        [{"type": "UNRESOLVED"}],
        [{"type": "FATAL"}],
        [{"type": "FATAL", "resolved_at": AT}],
        [],
        often=4,
    )
    assessment("class", "MAJOR", "STRUCTURAL_SHOCK", "MATERIAL", "structural shock", ABSENT, often=2)
    assessment("certainty", "HIGH", "MEDIUM", "LOW", None, ABSENT, often=3)
    starts = ("NOW", "DAYS", "WEEKS", "MONTHS", "YEARS", "UNKNOWN")
    assessment("impact_horizon", *({"impact_start": start} for start in starts), None, ABSENT)
    assessment("impact_start", ABSENT, "NOW", None, often=9)
    assessment("all_dependencies_within_24h", ABSENT, True)
    assessment("ems_id", "ems", ABSENT)
    beneficiary("role", "PRIMARY", "SECONDARY", "LOSER", ABSENT, often=2)
    beneficiary("credible", True, False, ABSENT, often=3)
    beneficiary("evidence", ABSENT, ["x"])
    beneficiary("thesis_link_credible", True, False, ABSENT)
    beneficiary(
        "capture_class", "DIRECT", "REVENUE_CLAIM", "INDIRECT", "NARRATIVE_ONLY", None, ABSENT, often=2
    )
    beneficiary("capture", ABSENT, {"class": "DIRECT"}, {"capture_class": "INDIRECT"}, "DIRECT", often=5)
    beneficiary("exposure_score", 8, 8.0, 10, 6, ABSENT)
    beneficiary("exposure_level", ABSENT, 10)
    beneficiary("token_id", "p:T", ABSENT)
    return {
        "event": event.data,
        "assessment": assessment.data,
        "beneficiary": beneficiary.data,
        "market_truth": decision_truth(rng),
        "open_call": rng.choice(
            (None, None, None, None, {"call_id": "c"}, {"call_id": "c", "invalidation_price": "9.1"})
        ),
        "conditions": conditions(rng),
    }


def strong_input(rng):
    case = decision_input(rng)
    truth = case["market_truth"]
    truth["data_confidence"] = {"class": "HIGH"}
    truth["move_class"] = rng.choice(("SPOT_LED_ACCUMULATION", "ORGANIC_MIXED"))
    truth["liquidity"] = {"liquidity_state": "NORMAL"}
    truth["relative"]["repricing_band"] = "EARLY"
    truth["relative"]["market_context"] = rng.choice(("NEUTRAL", "NEUTRAL", "HEADWIND"))
    truth["spot"] = {"W4H": {"direction": "BUY"}}
    truth["derivatives"] = {"per_venue": [{"funding_vs_normal": "BELOW"}]}
    truth["derivatives"]["synchronized"] = {"native_oi_vs_normal": rng.choice(("ABOVE", "WITHIN"))}
    case["event"]["lifecycle"] = "ACTIVE"
    case["event"]["contradictions"] = rng.choice(([], [], [{"type": "UNRESOLVED"}]))
    case["beneficiary"].update(role="PRIMARY", credible=True)
    return case


def conditions(rng):
    level = {"metric": "price.close_vs_level", "op": "<", "value": "1"}
    selling = {"all": [{"metric": "spot.cohort.direction", "value": "SELL"}]}
    condition = {
        "status": rng.choice(("FIRED", "FIRED", "ARMED")),
        "role": rng.choice(("UPGRADE", "UPGRADE", "DOWNGRADE", "INVALIDATION")),
        "expr": rng.choice((level, selling, None)),
    }
    return rng.choice((None, None, [], [condition]))


def decision_truth(rng):
    truth, relative, spot = Record(rng, {"token_id": "p:T"}), Record(rng), Record(rng)
    truth("mta_id", "mta", ABSENT)
    truth("move_class", *MOVES)
    truth("data_confidence", {"class": "HIGH"}, {"class": "MEDIUM"}, {"class": "LOW"}, None, {}, often=5)
    truth("class_confidence", "HIGH", "MEDIUM", ABSENT)
    truth("alternatives", ABSENT, ["ORGANIC_MIXED"], [], often=4)
    confirmed = {"state": "CONFIRMED", "unresolved": ["DISTRIBUTION"]}
    truth("divergence", ABSENT, {"state": "ABSORPTION_CONFIRMED"}, confirmed, None, often=2)
    truth("absorption_confirmed", ABSENT, True, often=1)
    truth("seller_exhaustion", ABSENT, True)
    relative("repricing_band", "EARLY", "NEGATIVE", "UNPRICED", "SUBSTANTIAL", "HEAVY", ABSENT, often=1)
    relative("market_context", "NEUTRAL", "TAILWIND", "HEADWIND", "STRESS", None, often=1)
    prices = ("10", "10.0", 0.1, 1e-05, None)
    relative("anchor", *({"ref_price": price} for price in prices), None, ABSENT)
    relative("entry_ref_price", ABSENT, "9.5", "10", "11", "10.00")
    lower = {"EVENT": {"r_btc_adj": -0.01, "entry_ref_price": "9.25"}}
    relative("windows", ABSENT, {"EVENT": {"r_btc_adj": 0.01}}, lower, {"EVENT": {"r_btc_adj": None}}, {})
    truth("liquidity", {"liquidity_state": "NORMAL"}, {"liquidity_state": "THIN"}, None, often=1)
    if truth.data["liquidity"] and rng.random() < 0.3:
        truth.data["liquidity"]["vol_compression"] = rng.choice(({"state": "COMPRESSED"}, None))
    spot("direction", "BUY", "SELL", "NEUTRAL", ABSENT, often=1)
    spot("classification", "BROAD", "NARROW", ABSENT)
    spot("exact_majority", ABSENT, {"sell": True}, {"sell": False}, {"sell": None}, None)
    shares = (0.5, 0.5000000000000001, None, "0.7")
    spot("cw_breadth", *({"sell": share} for share in shares), None, ABSENT)
    spot("coverage", *({"n_complete": count} for count in (3, 0, True, 2.0)), ABSENT)
    truth("primary_window", "W4H", ABSENT)
    truth("spot", {"W4H": spot.data}, {}, None, often=3)
    truth("cutoff", AT, ABSENT)
    if "cutoff" in truth.data:
        truth("cutoff_prec", "BUCKET(1m)", ABSENT)
    truth.data["relative"] = relative.data
    truth.data["derivatives"] = derivatives(rng)
    return truth.data


def derivatives(rng):
    sync, positioning = Record(rng), Record(rng)
    sync("native_beyond", ABSENT, True, False)
    sync("oi_native_chg_pct", 0.05, -0.05, None, ABSENT)
    sync("native_oi_vs_normal", ABSENT, "ABOVE", "WITHIN", None, often=1)
    sync("oi_native_vs_normal", ABSENT, "ABOVE", often=1)
    sync("oi_native_up_beyond_normal", ABSENT, True, often=1)
    positioning("synchronized", sync.data)
    positioning("funding_vs_normal", ABSENT, "ABOVE", "WITHIN")
    positioning("native_oi_vs_normal", ABSENT, "ABOVE")
    positioning("per_venue", ABSENT, [{"funding_vs_normal": "BELOW"}], [{"funding_vs_normal": "ABOVE"}], [])
    whole = positioning.data
    windows = {"windows": {"W4H": None}, **whole}
    return deepcopy(rng.choice((whole, {"windows": {"W4H": whole}}, windows, {}, None, "NOT_APPLICABLE")))


def gate_event(rng):
    event, assessment = Record(rng), Record(rng)
    event("freshness", "FRESH", "STALE", None, often=2)
    event("publication_trigger_freshness", ABSENT, "STALE", often=4)
    event("publication_stage_freshness", ABSENT, "STALE", often=3)
    event("event_state", "APPROVED", "LIVE", "PROPOSED", "RUMOR", "BOGUS", ABSENT)
    event("state_verified", True, False, None, ABSENT)
    event("lifecycle", "ACTIVE", "INVALIDATED", "CLOSED", "MERGED", often=3)
    event("negative_marker", ABSENT, None, "n1", "n2", often=2)
    event("milestone_resolved", ABSENT, True, often=5)
    event("call_expired", ABSENT, True, often=5)
    intervals = (900, 60, "60", 59.9)
    event("thresholds", ABSENT, *({"update_rate_limit_s": interval} for interval in intervals), {})
    event(
        "contradictions",
        ABSENT,
        [FATAL],
        [{"type": "FATAL", "contra_id": "c2"}],
        [{"type": "FATAL", "t": 1}],
        [{**FATAL, "resolved_at": AT}],
        often=3,
    )
    first = {"claim_id": "a", "quote": " q ", "evidence": [{}]}
    second = {"claim_id": "b", "quote": " ", "supersedes_claim_ids": ["a"]}
    event("claims", [], [first], [first, second], [{**first, "accepted": False}], ABSENT, often=0)
    assessment("class", "MAJOR", "STRUCTURAL_SHOCK", "MATERIAL", "LOW", often=2)
    assessment("certainty", "HIGH", "MEDIUM", "LOW", ABSENT, often=1)
    return event.data, assessment.data


def gate_decisions(rng):
    extra = ({}, {}, {}, {"tracking_ended": True}, {"actionable": False})
    actions = ("START", "WAIT", "HOLD", "EXIT", "ADD", "DONT_CHASE")
    tokens = rng.sample(("x", "y", "z"), rng.choice((0, 1, 2)))
    return [{"token_id": token, "action": rng.choice(actions), **rng.choice(extra)} for token in tokens]


def gate_input(rng):
    event, assessment = gate_event(rng)
    previous = None
    if rng.random() < 0.7:
        prior_event, prior_assessment = gate_event(rng)
        prior = Record(rng, {"decisions": gate_decisions(rng)})
        prior("card_struct", {"event": prior_event, "assessment": prior_assessment}, None, often=8)
        prior("ems_class", "MAJOR", "MATERIAL", ABSENT, often=1)
        times = ("11:50", "11:45", "11:00", "11:59")
        prior("published_at", *(f"2026-10-20T{time}:00Z" for time in times), None, ABSENT)
        prior("created_at", ABSENT, "2026-10-20T11:59:30Z")
        prior("terminal_correction", ABSENT, True)
        previous = prior.data
    return {
        "event": event,
        "assessment": assessment,
        "previous": previous,
        "decisions": gate_decisions(rng),
        "now": AT,
        "completing_partial": rng.random() < 0.1,
        "previous_failed": rng.random() < 0.3,
    }


def card_input(rng):
    event, assessment, beneficiary, decision, truth = deepcopy(card_inputs())
    options = Record(
        rng, {"why": ["What changed: x", " ECONOMIC EFFECT :  y", "Token capture z"][: rng.randint(0, 3)]}
    )
    options("kind", "FULL", "UPDATE", "PARTIAL", "PRELIMINARY", often=3)
    options("what", "", "W <b>&\u2028x")
    options("verdict", "", "V.")
    options("unconfirmed", "", "U")
    card_event(rng, event)
    card_truth(rng, truth)
    card_decision(rng, decision)
    dims = assessment["dims"]
    dims[rng.choice(list(dims))] = rng.choice(
        ({"value": None, "reason": "NOT_ESTIMABLE"}, {"rationale": "R\nr"}, None)
    )
    return {
        "event": event,
        "assessment": assessment,
        "beneficiaries": [beneficiary, *rng.choice(([], [], [], [other_beneficiary(rng)]))],
        "decisions": [] if rng.random() < 0.03 else [decision, {**decision, "token_id": "cow:COW"}],
        "market_truths": [] if rng.random() < 0.03 else [truth, {**truth, "token_id": "cow:COW"}],
        **options.data,
    }


def other_beneficiary(rng):
    row = Record(rng, {"token_id": "cow:COW", "edge_id": "E1"})
    row("role", "SECONDARY", "LOSER", None)
    row("credible", True, False)
    row("capture", "FEE_SHARE", ABSENT)
    row("layer", "VENUE_DEX", ABSENT)
    return row.data


def card_event(rng, event):
    row = Record(rng, event)
    row("public_at", "2026-09-24T00:00:00Z", "2026-09-24T23:30:00.250000Z", None)
    precisions = (
        "EXACT",
        "BUCKET(1d)",
        "BUCKET(1h)",
        "BUCKET(1m)",
        "BUCKET(250ms)",
        "BUCKET(1w)",
        "COLLECTION_ONLY",
    )
    row("public_at_prec", *precisions, ABSENT)
    if event["public_at"] is None:
        row("public_at_prec", "COLLECTION_ONLY", ABSENT)
    elif str(event.get("public_at_prec")).startswith("BUCKET"):
        row("public_at_bucket_anchor", ABSENT, "END", "UNSPECIFIED", None, often=2)
    row("call_expired", ABSENT, True, often=1)
    row("lifecycle", "ACTIVE", "INVALIDATED")
    row("state_verified", True, False)
    row("evidence_labels", ABSENT, {"source-proof": "Proof"})
    links = ("https://User@Example.org:443/a", "//cdn.x/y", "mailto:a@b.c", "x.y//z", "http://[::1]:8/", None)
    claim = {
        "claim_id": "c",
        "subject": "S",
        "object": 1,
        "evidence": [{"url": url} for url in rng.sample(links, 3)],
    }
    states = (
        {"verified": True},
        {},
        {"verification_missing": "gap"},
        {"accepted": False},
        {"supersedes_claim_ids": ["c"]},
    )
    event["claims"].append({**claim, **rng.choice(states)})
    edge = {"role": rng.choice(("SECONDARY", "SECONDARY", "LOSER", "PRIMARY")), "tradable": False}
    edge["credible"] = rng.random() < 0.6
    names = (
        {"entity_id": "e2", "entity_name": "Ent"},
        {"entity_id": "e2"},
        {},
        {"token_id": "new:NEW", "evidence": ["c"]},
    )
    edge.update(rng.choice(names))
    edge.update(
        rng.choice(
            ({}, {"integration_state": "LIVE", "integration_state_evidence": ["c"]}, {"layer": "ORACLE_DATA"})
        )
    )
    row("beneficiary_edges", ABSENT, [edge], [edge, edge], [{**edge, "tradable": True}])
    row(
        "beneficiary_map",
        event["beneficiary_map"],
        None,
        {"layers": {"ORACLE": {"reason": "alias"}}, "least_repriced_edge": "E1"},
    )
    if event["beneficiary_map"] and rng.random() < 0.3:
        generic = "No SECONDARY edge satisfies the credibility requirements in §4.7."
        event["beneficiary_map"]["no_credible_secondary_reason"] = generic + rng.choice(("", " Because."))


def card_truth(rng, truth):
    row = Record(rng, truth)
    parts = ({"markup": 1, "pos_share": 0.12345}, {"markup": None, "pos_share": 0.1}, None)
    venue = {"venue": "binance", "oi_class": "PRICE_MARKUP", "decomposition": rng.choice(parts)}
    venue["oi_native_chg_pct"] = rng.choice((0.01005, -0.00001, None))
    sync = {"oi_native_chg_pct": rng.choice((-0.0345, -0.000001, 0.1, None))}
    sync["native_oi_vs_normal"] = rng.choice(("BELOW", "WITHIN", "ABOVE", None))
    whole = {"per_venue": [venue, {"coverage": {"venue": "okx"}, "oi_class": "X"}, {}], "synchronized": sync}
    row("derivatives", {"window": "W4H", **whole}, whole, "", None, often=1)
    relative = Record(rng, truth.setdefault("relative", {}))
    relative.data.setdefault("windows", {})["W4H"] = rng.choice(
        ({"r_raw": 0.02345}, {"r_raw": -0.1}, {"r_raw": 0}, {}, None)
    )
    returns = (
        {"r_raw": 0.01, "r_btc_adj_reason": "NOT_APPLICABLE_BENCHMARK"},
        {"r_raw": "0.12345", "r_btc_adj": -0.0},
        None,
    )
    relative.data["windows"]["EVENT"] = rng.choice(returns)
    relative("market_context", "NEUTRAL", "STRESS", "HEADWIND", None)
    relative("repricing_band", "EARLY", None)
    ranges = (
        {"btc_return_24h": 0.0125, "return_normal_range": [-0.02, 0.03]},
        {"btc_return_24h": -0.0, "return_normal_range": [None, 1]},
    )
    relative("context_inputs", *ranges, {}, None)
    venues = [
        {
            "venue": name,
            "complete": rng.random() < 0.7,
            "sign": rng.choice((1, -1, 0)),
            "volume_share": rng.choice((0.3335, 0.25, None)),
        }
        for name in "abcd"
    ]
    named = {
        "venue": "b",
        "detail": "A_B",
        "source_reasons": rng.choice((["GAP", None], "ONE_GAP")),
        "missing_metrics": ["buy_qty"],
    }
    excluded = [
        {"venue": name, "reason": rng.choice(("INCOMPLETE", None, "BAD_FEED"))} for name in ("kraken", "okx")
    ]
    row(
        "spot",
        {"W4H": {"venues": venues, "coverage": {"excluded": rng.choice(([], [*excluded, named]))}}},
        None,
        often=3,
    )
    units = ("DECIMAL_RETURN", "NATIVE_TOKEN", "USD", None)
    facts = [
        {
            "metric": rng.choice(("spot.cvd", "oi_native")),
            "unit": unit,
            "value": rng.choice((1.5, None)),
            **rng.choice(({}, {"window": "W4H"}, {"reason": "GAP_X"})),
        }
        for unit in rng.sample(units, 2)
    ]
    row("decisive_facts", facts, ["f1", "f2 by venue: x", "f3"], [])
    row("alternatives", ABSENT, ["ORGANIC_MIXED"])
    row("divergence", ABSENT, {"state": "CONFIRMED", "unresolved": ["DISTRIBUTION"]}, None)
    row("move_class", "ORGANIC_MIXED", "PASSIVE_SPOT_ABSORPTION", None)
    limits = (("spot_coverage", "INCOMPLETE"), ("my_x", "BAD_ONE"), ("FRESHNESS", None), ("", "UNKNOWN"))
    limited = ({"class": "LOW", "limiting": {"condition": name, "reason": reason}} for name, reason in limits)
    row("data_confidence", {"class": "HIGH"}, *limited, {}, often=2)
    row("supply", ABSENT, *({"holders_revenue": revenue} for revenue in revenues(rng)), often=2)


def revenues(rng):
    protocol = {"protocol": "Uni", "unit": "USD", "reason": rng.choice(("NO_CAPTURED_FUNDAMENTALS", None))}
    period = {**protocol, "periods": [{"value": None}, {"value": "12.5", "provider_period": "24h"}]}
    point = {**protocol, "latest_chart_point": {"value": "3", "provider_timestamp": rng.choice((AT, None))}}
    yield {"reason": "ONLY_FUTURE_FUNDAMENTALS"}
    yield {
        "protocols": [period, protocol],
        "as_of": AT,
        "status": "STALE",
        "coverage": {"24h": {"complete": True}},
    }
    yield {"protocols": [point, protocol]}


def card_decision(rng, decision):
    row = Record(rng, decision)
    row("action", "START", "DONT_CHASE", "WATCH_TO_START", "WAIT", "EXIT", None, often=1)
    row("tactical", True, False)
    row("trade_rule", "A", "D", "B")
    row("trade_grade", "B", "D")
    row("trade_reasons", ["TRADE_BASE_A"], ["TRADE_BASE_A", "CONTEXT_STRESS"], None)
    row("tracking_ended", ABSENT, True, often=6)
    row("removed_from_analysis", ABSENT, True)
    row("conditions", decision["conditions"], [], [{"role": "UPGRADE"}], often=2)
    outlook = Record(rng, decision["outlook"])
    outlook("confidence", "HIGH", "MEDIUM", "LOW")
    limits = (
        {"input": "data", "text": None},
        {"input": "certainty", "text": "T"},
        {"input": None, "text": None},
    )
    outlook("confidence_limiting", ABSENT, *limits)
    outlook("best_horizon", "H4", "D7", None)
    outlook("scenarios", outlook.data["scenarios"], {"base": None})
    outlook("scenario_reasons", ABSENT, {"base": "no event premise"})
