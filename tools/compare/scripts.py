from datetime import UTC, datetime, timedelta

ONDO, UNI, AAVE = "ondo:ONDO", "uniswap:UNI", "aave:AAVE"
FRESH = 14 / 60
DIMENSIONS = (
    "economic_directness",
    "magnitude",
    "permanence",
    "distribution_expansion",
    "mechanical_flows",
    "surprise",
    "implementation",
)
LAYERS = (
    "ISSUER_PRODUCT",
    "VENUE_DEX",
    "SETTLEMENT_L1_L2",
    "LIQUIDITY_EXECUTION",
    "LENDING_COLLATERAL",
    "ORACLE_DATA",
    "INTEROPERABILITY",
    "CUSTODY_COMPLIANCE",
)
ONDO_NEWS = "https://ondo.finance/blog/introducing-ondo-private-markets"
UNI_NEWS = "https://blog.uniswap.org/volatilepair-hook-pricing-both-sides-of-the-trade"
UNI_LATER = "https://blog.uniswap.org/unichain-is-upgrading-to-op-enterprise"
AAVE_NEWS = "https://governance.aave.com/t/arfc-aave-v4-deployment-on-tempo/25857"
AAVE_LATER = "https://governance.aave.com/t/risk-stewards-cap-increases-on-aave-v4-2026-10-16/25860"


def minutes(value):
    return timedelta(minutes=value)


def at(text):
    return datetime.fromisoformat(text).replace(tzinfo=UTC)


def step(when, tool, arguments, name=None):
    return {"at": minutes(when), "tool": tool, "arguments": arguments, "name": name or tool}


def message(when, item, kind="NEW_ITEM"):
    return {"at": minutes(when), "message": kind, "item": item}


def taken(name, *path):
    return {"$from": [name, *path]}


def claims_of(name, *numbers):
    return [taken(name, "accepted_claims", number, "claim_id") for number in numbers]


def claim(quote, subject, predicate, thing, kind="FACT", state=None, **more):
    found = {
        "type": kind,
        "subject": subject,
        "predicate": predicate,
        "object": thing,
        "state_claim": state,
        "directionality": "SOURCE_SIDE_SUPPORT",
        "evidence_class": "PRIMARY_FACT",
        "quote": quote,
        "verified": True,
    }
    return found | more


def event(statement, token, name, claims, public, url, **more):
    found = {
        "is_event": True,
        "statement": statement,
        "certainty": "HIGH",
        "certainty_reason": "The project itself announced it",
        "entities": [
            {"entity_id": token.split(":")[0], "role": "ACTOR"},
            {"name": name, "role": "COUNTERPARTY"},
        ],
        "token_ids": [token],
        "event_time": {"value": None, "precision": "UNKNOWN", "quote": None},
        "public_at": {"value": public, "precision": "EXACT", "basis": "Time of the article", "quote": None},
        "freshness": "FRESH",
        "claims": claims,
        "next_milestone": None,
        "checked_sources": [url],
        "timing_confidence": "HIGH",
    }
    return found | more


def assessment(grade, evidence, values, tokens=(), **horizon):
    dims = {}
    for name, value in zip(DIMENSIONS, values, strict=True):
        cited = evidence if value is not None else []
        reason = None if value is not None else "NOT_SUPPORTED"
        dims[name] = {"value": value, "reason": reason, "rationale": f"Why {name}", "evidence": cited}
    timing = {
        "impact_start": "DAYS",
        "ramp_shape": "GRADUAL",
        "dependencies": ["Adoption by users"],
        "time_to_materiality": "Several weeks",
        "timing_confidence": "MEDIUM",
    }
    found = {"dims": dims, "class": grade, "class_reasons": ["A new product with own fees"]}
    found["impact_horizon"] = timing | horizon
    if tokens:
        found["capture_chains"] = [chain(token, evidence) for token in tokens]
    return {"assessment": found}


def activity(value, unit):
    reason = None if value is not None else "NOT_SUPPORTED"
    known = {"value": value, "unit": unit, "window": "30d", "observed_at": None, "precision": None}
    return known | {"coverage": None, "reason": reason}


def chain(token, evidence):
    return {
        "token_id": token,
        "headline_activity": activity("3100000000", "USD"),
        "eligible_activity": activity(None, "USD"),
        "effective_fees": activity(None, "USD"),
        "protocol_capture": activity(None, "USD"),
        "token_mechanism": {"type": "UNKNOWN", "active": False, "conditional_on": None, "evidence": evidence},
        "token_flow_annual_usd": activity(None, "USD"),
        "token_flow_pct_mcap": activity(None, "PCT"),
        "capture_score": 5,
    }


def edge(token, role, layer, evidence, **more):
    found = {
        "entity_id": token.split(":")[0],
        "token_id": token,
        "role": role,
        "layer": layer,
        "direction": "POSITIVE",
        "causal_chain": "The product brings users and fees to the protocol",
        "integration_state": "LIVE",
        "directionality": "SOURCE_SIDE_SUPPORT",
        "exposure_score": 8,
        "edge_certainty": "HIGH",
        "evidence": evidence,
        "credibility_reasons": ["Written by the project itself"],
    }
    return found | more


def beneficiaries(edges):
    used = {row["layer"] for row in edges}
    free = [name for name in LAYERS if name not in used]
    return {
        "edges": edges,
        "layer_reasons": dict.fromkeys(LAYERS, "No direct link in the text"),
        "layer_statuses": dict.fromkeys(free, "NONE"),
        "no_credible_secondary_reason": "No partner is named in the text",
    }


def card(kind, what, verdict="Watch the market reaction", **more):
    return {
        "kind": kind,
        "what": what,
        "verdict": verdict,
        "why": ["The product is new", "Fees can grow"],
    } | more


def arm(token, text, conditions, hours):
    given = []
    for metric, op, value, window, count in conditions:
        leaf = {"metric": metric, "op": op, "value": value}
        given.append(
            leaf | ({"window": window} if window else {}) | ({"persist_count": count} if count else {})
        )
    return {"action": "ARM", "token_id": token, "text": text, "conditions": given, "expires_in_hours": hours}


ONDO_CLAIMS = [
    claim(
        "Starting with a pre-IPO AI company, the first market will launch this week with permissionless trading "
        "available on secondary markets.",
        "Ondo Private Markets",
        "launches",
        "first market this week",
        "STATE",
        "APPROVED",
    ),
    claim(
        "Exposure that has traditionally been opaque, gated by high minimums, and illiquid is now accessible in a "
        "permissionless token, fully composable and able to be traded 24/7.",
        "Ondo",
        "offers",
        "tokenized exposure to private companies",
        "MECHANISM",
    ),
    claim("87% of U.S. companies", "U.S. companies", "are", "privately held", "NUMBER"),
    claim("This sentence is not in the article.", "Ondo", "promises", "nothing"),
]
UNI_CLAIMS = [
    claim(
        "VolatilePair Hook is now live on Ethereum mainnet, starting with ETH/USDC",
        "VolatilePair Hook",
        "is live on",
        "Ethereum mainnet",
        "STATE",
        "LIVE",
    ),
    claim(
        "Within four weeks, StablePair pools did $3.1 billion in volume across Uniswap.",
        "StablePair pools",
        "did",
        "$3.1 billion in volume",
        "NUMBER",
    ),
    claim(
        "Pool parameters and fee logic can be upgraded through Uniswap Governance",
        "Uniswap Governance",
        "controls",
        "fee logic",
        "MECHANISM",
    ),
]
LATER_CLAIM = {
    "type": "FACT",
    "subject": "Unichain",
    "predicate": "upgrades to",
    "object": "OP Enterprise",
    "state_claim": None,
    "directionality": "SOURCE_SIDE_SUPPORT",
    "evidence_class": "PRIMARY_FACT",
    "quote": "Unichain is Upgrading to OP Enterprise",
    "verified": True,
}


def reads(when, token, name):
    return [
        step(when, "get_item", {}, f"{name}_item"),
        step(when, "get_registry", {"token_id": token}, f"{name}_registry"),
        step(when, "get_registry", {"name": token.split(":")[1]}, f"{name}_registry_name"),
        step(when, "list_open_events", {"token_id": token, "days": 7}, f"{name}_events"),
        step(when, "get_token_facts", {"token_id": token}, f"{name}_facts"),
    ]


def market(when, *tokens, name=None):
    return step(when + FRESH, "get_market_truth", {"token_ids": list(tokens)}, name or f"market_{when}")


def decide(when, token, name=None):
    return step(when + FRESH, "get_decision", {"token_id": token}, name or f"decision_{when}")


def ondo_steps():
    cited = claims_of("record", 0, 1)
    spot = ("spot.cohort.cwb_buy", ">=", 0, "W1H", 2)
    return [
        message(0, 0),
        *reads(0.5, ONDO, "first"),
        step(1, "search_tank_items", {"query": "Ondo private", "days": 30}),
        step(
            2,
            "record_event",
            event(
                "Ondo launches Private Markets with tokenized exposure to private companies",
                ONDO,
                "SpaceX",
                ONDO_CLAIMS,
                "2026-10-05T18:49:00Z",
                ONDO_NEWS,
                next_milestone={
                    "kind": "First market opens",
                    "due_at": "2026-10-05T19:40:00Z",
                    "source_id": "S16",
                },
            ),
            "record",
        ),
        step(2.5, "get_event", {}, "event_after_record"),
        step(3, "set_assessment", assessment("MAJOR", cited, (8, 7, 7, 7, 4, 8, 6), (ONDO,)), "assess"),
        step(
            3.4,
            "set_beneficiaries",
            beneficiaries([edge(ONDO, "PRIMARY", "ISSUER_PRODUCT", cited)]),
            "refused_edges",
        ),
        step(
            3.5,
            "set_beneficiaries",
            beneficiaries([edge(ONDO, "PRIMARY", "ISSUER_PRODUCT", cited, exposure_score=7)]),
            "edges",
        ),
        step(3.7, "get_event", {}, "event_after_edges"),
        market(4, ONDO),
        decide(5, ONDO),
        step(6, "publish_card", card("FULL", "Ondo opened Private Markets."), "card"),
        step(7, "publish_card", card("FULL", "Ondo opened Private Markets."), "card_again"),
        step(8, "set_watch_condition", arm(ONDO, "ONDO holds a breakout", [spot], 6), "arm"),
        step(
            9,
            "set_watch_condition",
            arm(ONDO, "ONDO price moves", [("price.vs_anchor_pct", ">", -50, None, None)], 2),
            "arm_price",
        ),
        step(
            10,
            "schedule_milestone",
            {"milestone": "Second market opens", "due_at": "2026-10-05T20:30:00Z", "source_id": "S16"},
            "milestone",
        ),
        market(25, ONDO),
        decide(26, ONDO),
        step(30, "publish_card", card("UPDATE", "Ondo trades after the launch."), "card_update"),
        step(60, "get_event", {}, "event_at_hour"),
        market(61, ONDO),
        decide(62, ONDO),
        step(63, "publish_card", card("UPDATE", "One hour after the launch."), "card_hour"),
        market(130, ONDO),
        decide(131, ONDO),
        step(132, "publish_card", card("UPDATE", "Two hours after the launch."), "card_two_hours"),
        step(150, "get_event", {}, "event_last"),
    ]


def uni_steps():
    cited = claims_of("record", 0, 1)
    question = {"action": "ARM", "review_at": "2026-10-14T16:10:00Z", "expires_in_hours": 5}
    later = {
        "link": "STATE_UPDATE",
        "claims": [LATER_CLAIM],
        "public_at": {
            "value": "2026-10-14T15:20:00Z",
            "precision": "HOUR",
            "basis": "Seen now",
            "quote": None,
        },
        "freshness": "FRESH",
        "certainty": "HIGH",
        "certainty_reason": "Same author",
    }
    return [
        message(0, 0),
        *reads(0.5, UNI, "first"),
        step(1, "record_event", {"is_event": True, "statement": "x"}, "refused_record"),
        step(
            2,
            "record_event",
            event(
                "Uniswap launches the VolatilePair Hook on Ethereum mainnet",
                UNI,
                "Hook Labs",
                UNI_CLAIMS,
                "2026-10-14T14:53:28.729000Z",
                UNI_NEWS,
            ),
            "record",
        ),
        step(
            3,
            "publish_card",
            card("PRELIMINARY", "Uniswap launched a hook.", unconfirmed="Volume is open"),
            "early",
        ),
        step(
            4,
            "set_assessment",
            assessment("STRUCTURAL_SHOCK", cited, (9, 9, 9, 9, 6, 9, 8), (UNI,)),
            "assess",
        ),
        step(5, "set_beneficiaries", beneficiaries([edge(UNI, "PRIMARY", "VENUE_DEX", cited)]), "edges"),
        step(5.5, "get_decision", {"token_id": AAVE}, "refused_decision"),
        market(6, UNI),
        decide(7, UNI),
        step(8, "publish_card", card("FULL", "Uniswap launched the hook."), "card"),
        step(
            9,
            "set_watch_condition",
            arm(
                UNI,
                "Funding is crowded",
                [("deriv.funding_vs_normal", "in", ["ABOVE", "NORMAL", "BELOW"], "W4H", 1)],
                3,
            ),
            "arm",
        ),
        step(
            10,
            "set_watch_condition",
            question | {"review_question": "Did volume move to the hook?"},
            "arm_review",
        ),
        message(24, 1, "ITEM_ADDED"),
        step(25, "get_item", {}, "later_item"),
        step(26, "add_observation", later, "observation"),
        step(27, "get_event", {}, "event_after_observation"),
        market(40, UNI, name="market_two"),
        decide(41, UNI),
        step(42, "publish_card", card("UPDATE", "The hook works for an hour."), "card_update"),
        step(
            43,
            "set_watch_condition",
            {"action": "DISARM", "cond_id": taken("arm", "condition", "cond_id")},
            "disarm",
        ),
        market(100, UNI),
        decide(101, UNI),
        step(102, "publish_card", card("UPDATE", "The market after two hours."), "card_later"),
        market(400, UNI),
        decide(401, UNI),
        step(402, "publish_card", card("UPDATE", "The market after seven hours."), "card_last"),
        step(405, "get_event", {}, "event_last"),
    ]


def call_steps(*later):
    cited = claims_of("record", 0, 1)
    given = assessment("STRUCTURAL_SHOCK", cited, (9, 9, 9, 9, 6, 9, 8), impact_start="NOW")
    mechanism = {"type": "BUYBACK", "active": True, "conditional_on": None, "evidence": cited}
    captured = chain(UNI, cited) | {
        "token_mechanism": mechanism,
        "effective_fees": activity("2000000", "USD"),
        "capture_score": 8,
    }
    return [
        message(0, 0),
        step(
            2,
            "record_event",
            event(
                "Uniswap launches the VolatilePair Hook on Ethereum mainnet",
                UNI,
                "Hook Labs",
                UNI_CLAIMS,
                "2026-10-14T14:53:23Z",
                UNI_NEWS,
            ),
            "record",
        ),
        step(
            4,
            "set_assessment",
            {"assessment": given["assessment"] | {"capture_chains": [captured]}},
            "assess",
        ),
        step(5, "set_beneficiaries", beneficiaries([edge(UNI, "PRIMARY", "VENUE_DEX", cited)]), "edges"),
        market(75, UNI),
        decide(76, UNI),
        step(77, "publish_card", card("FULL", "Uniswap launched the hook."), "card"),
        step(78, "get_event", {}, "event_with_call"),
        *later,
    ]


def exit_steps():
    fall = arm(UNI, "UNI falls", [("price.vs_anchor_pct", "<", 0, None, None)], 3)
    return call_steps(
        step(80, "set_watch_condition", fall, "arm_fall"),
        market(100, UNI),
        decide(101, UNI),
        step(102, "publish_card", card("UPDATE", "The buying goes on."), "card_hold"),
        market(190, UNI),
        decide(191, UNI),
        step(192, "publish_card", card("UPDATE", "The price fell back."), "card_fall"),
        market(260, UNI),
        decide(261, UNI),
        step(262, "publish_card", card("UPDATE", "The price stays low."), "card_low"),
        step(270, "get_event", {}, "event_last"),
    )


def aave_steps():
    facts = [claim("Aave V4 Deployment on Tempo", "Aave V4", "deploys on", "Tempo", "STATE", "PROPOSED")]
    cited = claims_of("record", 0)
    denial = {
        "link": "DENIAL",
        "claims": [
            claim("Cap Increases on Aave V4", "Aave V4", "gets", "cap increases", "STATE", "CANCELLED")
        ],
        "public_at": {
            "value": "2026-10-16T14:44:56Z",
            "precision": "EXACT",
            "basis": "Forum post",
            "quote": None,
        },
        "freshness": "FRESH",
    }
    empty = dict(event("Nothing", AAVE, "Tempo", [], "2026-10-16T00:04:06Z", AAVE_NEWS), is_event=False)
    return [
        message(0, 0),
        step(0.5, "get_item", {}, "item"),
        *reads(0.6, AAVE, "first"),
        step(
            2,
            "record_event",
            event(
                "Aave governance discusses a deployment of Aave V4 on Tempo",
                AAVE,
                "Tempo",
                facts,
                "2026-10-16T00:04:06Z",
                AAVE_NEWS,
                certainty="MEDIUM",
                certainty_reason="Only a proposal",
            ),
            "record",
        ),
        step(2.5, "record_event", empty | {"no_event_reason": "Second thoughts"}, "record_again"),
        step(3, "set_assessment", assessment("MATERIAL", cited, (4, 4, 5, 4, None, 5, 4), (AAVE,)), "assess"),
        step(
            4,
            "set_beneficiaries",
            beneficiaries([edge(AAVE, "PRIMARY", "LENDING_COLLATERAL", cited, exposure_score=5)]),
            "edges",
        ),
        step(
            5,
            "publish_card",
            card("PRELIMINARY", "Aave may come to Tempo.", unconfirmed="No vote yet"),
            "early",
        ),
        market(6, AAVE),
        decide(7, AAVE),
        step(8, "publish_card", card("FULL", "Aave may come to Tempo."), "card"),
        message(880, 1, "ITEM_ADDED"),
        step(881, "add_observation", denial, "denial"),
        step(882, "get_event", {}, "event_after_denial"),
        market(883, AAVE),
        decide(884, AAVE),
        step(885, "publish_card", card("PRELIMINARY", "The plan is denied."), "denied"),
        step(886, "publish_card", card("UPDATE", "The plan is denied."), "card_denied"),
        step(890, "get_event", {}, "event_last"),
    ]


def quiet_steps():
    nothing = {
        "is_event": False,
        "statement": "Routine change of caps",
        "entities": [],
        "token_ids": [],
        "claims": [],
        "checked_sources": [AAVE_LATER],
        "no_event_reason": "Routine parameter change",
    }
    full = dict(event("Routine", AAVE, "Chaos Labs", [], "2026-10-16T14:44:56Z", AAVE_LATER), **nothing)
    return [
        message(0, 0),
        step(0.5, "get_item", {}, "item"),
        step(1, "record_event", full, "record"),
        step(2, "record_event", full | {"no_event_reason": "Second reason"}, "record_again"),
        step(3, "list_open_events", {"days": 7}, "events"),
    ]


PLANTED = {"complete": True, "depth": 20}
CASES = {
    "ondo-private-markets": {
        "start": at("2026-10-05T18:50:00"),
        "market_end": at("2026-10-05T21:30:00"),
        "tokens": [(ONDO, "ONDO", 5)],
        "sheets": {ONDO: "# Ondo\n\nOndo issues tokenized securities.\n"},
        "news": [ONDO_NEWS],
        "seen": [timedelta()],
        "steps": ondo_steps(),
    },
    "uniswap-volatilepair": {
        "start": at("2026-10-14T14:55:00"),
        "market_end": at("2026-10-14T21:50:00"),
        "tokens": [(UNI, "UNI", 4)],
        "sheets": {UNI: "# Uniswap\n\nUniswap is an exchange.\n"},
        "news": [UNI_NEWS, UNI_LATER],
        "seen": [timedelta(), minutes(24)],
        "steps": uni_steps(),
    },
    "uniswap-exit": {
        "start": at("2026-10-14T14:55:00"),
        "market_end": at("2026-10-14T19:30:00"),
        "planted": PLANTED | {"moves": [(5, 110, 0.00012, 0.62), (110, 200, -0.0012, 0.3)]},
        "tokens": [(UNI, "UNI", 4)],
        "sheets": {UNI: "# Uniswap\n\nUniswap is an exchange.\n"},
        "news": [UNI_NEWS],
        "seen": [timedelta()],
        "steps": exit_steps(),
    },
    "uniswap-expiry": {
        "start": at("2026-10-14T14:55:00"),
        "market_end": at("2026-10-14T16:30:00"),
        "quiet_after": at("2026-10-14T17:00:00"),
        "cutoff": at("2026-10-22T09:00:00"),
        "planted": PLANTED | {"moves": [(5, 95, 0.00012, 0.62)]},
        "tokens": [(UNI, "UNI", 4)],
        "sheets": {UNI: "# Uniswap\n\nUniswap is an exchange.\n"},
        "news": [UNI_NEWS],
        "seen": [timedelta()],
        "steps": call_steps(step(10920, "get_event", {}, "event_last")),
    },
    "aave-tempo": {
        "start": at("2026-10-16T00:05:00"),
        "market_end": at("2026-10-16T15:00:00"),
        "tokens": [(AAVE, "AAVE", 3)],
        "sheets": {},
        "news": [AAVE_NEWS, AAVE_LATER],
        "seen": [timedelta(), minutes(880)],
        "steps": aave_steps(),
    },
    "aave-no-event": {
        "start": at("2026-10-16T14:45:00"),
        "market_end": at("2026-10-16T14:55:00"),
        "tokens": [(AAVE, "AAVE", 3)],
        "sheets": {},
        "news": [AAVE_LATER],
        "seen": [timedelta()],
        "steps": quiet_steps(),
    },
}
