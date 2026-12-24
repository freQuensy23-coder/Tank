import asyncio
import random
from copy import deepcopy

from cases_decision_cards_inputs import card_inputs, card_truth, decision_truth, strong_input
from cases_tools_decide_world import EarlierDecisionIsNewest, play

GOLDEN = "internal/eventtools/publish/testdata/golden/"
TOKENS = ("world:WLD", "uniswap:UNI", "cow:COW", "lighter:LIT")
CARD = {"what": "World opens access.", "verdict": "Access is approved", "why": ["Fees rise", "Users can join"]}
LEAD = {**CARD, "kind": "PRELIMINARY", "unconfirmed": "The partner has not confirmed it"}
FULL, UPDATE, PARTIAL = ({**CARD, "kind": kind} for kind in ("FULL", "UPDATE", "PARTIAL"))
FACTS = ("Price +5% in 4 h", "Spot buying by venue: binance +2,000")
CUTOFF = "2026-12-23T23:{:02}:00Z"
AHEAD = "2026-12-24T06:00:00Z"


def fact(stage="APPROVED", **fields):
    return {
        "type": "STATE",
        "subject": "World",
        "predicate": "approved",
        "object": "product",
        "quote": "World approved the product",
        "directionality": "POSITIVE",
        "evidence_class": "PRIMARY",
        "verified": True,
        "state_claim": stage,
        **fields,
    }


def reading(number, *facts, link="ORIGIN", freshness="FRESH", source="S01", contradictions=()):
    return {
        "id": f"OBS-0000000000000000000000000{number}",
        "item": f"ITM-0000000000000000000000000{number}",
        "source": source,
        "link": link,
        "freshness": freshness,
        "facts": list(facts),
        "contradictions": list(contradictions),
    }


def fatal(text="The deal is denied", kind="FATAL", token=None):
    return {"type": kind, "description": text, "token_id": token}


def edge(token, role="PRIMARY", exposure=8, **fields):
    return {
        "edge_id": "EDG-" + token.partition(":")[0],
        "token_id": token,
        "entity_name": token.partition(":")[0].title(),
        "role": role,
        "layer": "ISSUER_PRODUCT",
        "credible": True,
        "tradable": True,
        "capture_class": "DIRECT",
        "causal_chain": "Fees buy the token",
        "mechanism_evidence": [],
        "evidence": [],
        "exposure_score": exposure,
        "current": True,
        **fields,
    }


def mapped(*edges, analysis=None, least=None, reason="No eligible dependency rail"):
    layers = card_inputs()[0]["beneficiary_map"]["layers"]
    if analysis is None:
        analysis = [row["token_id"] for row in edges if row["current"]]
    return {
        "analysis_set": analysis,
        "layers": {name: {"status": "NONE", "edges": [], **layer} for name, layer in layers.items()},
        "no_credible_secondary_reason": reason,
        "least_repriced_edge": least,
        "edges": list(edges),
    }


def event(**fields):
    return {
        "statement": "World opens access",
        "lifecycle": "ANALYZING",
        "event_state": "APPROVED",
        "state_verified": True,
        "certainty": "HIGH",
        "certainty_reason": "Official release",
        "freshness": "FRESH",
        "public_at": "2026-12-23T23:00:00Z",
        "public_precision": "EXACT",
        "known_to_us_at": "2026-12-23T23:01:00Z",
        "tokens_mentioned": [TOKENS[0]],
        "class": "MAJOR",
        "dims": card_inputs()[1]["dims"],
        "horizon": {"impact_start": "WEEKS"},
        **fields,
    }


def market(move="SPOT_LED_ACCUMULATION", confidence="HIGH", band="EARLY", price="10", **fields):
    truth = card_inputs()[4]
    truth.update(move_class=move, data_confidence={"class": confidence}, spot={}, derivatives={}, **fields)
    truth["liquidity"], truth["decisive_facts"] = {"liquidity_state": "NORMAL"}, list(FACTS)
    truth["relative"].update(repricing_band=band, anchor={"ref_price": price})
    truth["relative"]["windows"]["EVENT"]["pctile"] = 0.4
    return {key: value for key, value in truth.items() if key not in ("token_id", "cutoff", "mta_id")}


def priced(token, minute=50, decision=None, **fields):
    return {"token": token, "cutoff": CUTOFF.format(minute), "truth": market(**fields), "decision": decision}


def later(token, **fields):
    return {**priced(token, **fields), "cutoff": AHEAD}


def world(*tokens, **fields):
    tokens = tokens or TOKENS[:1]
    start = {
        "event": event(),
        "readings": [reading(1, fact())],
        "map": mapped(*(edge(token, exposure=9 - n) for n, token in enumerate(tokens))),
        "truths": [priced(token) for token in tokens],
    }
    return {**start, **fields}


def decide(token=TOKENS[0], fresh=None):
    return ("decide", token, fresh)


def publish(card, *trigger):
    return ("publish", card, *trigger)


def call(token=TOKENS[0], opened="2026-12-23T12:00:00Z", **prices):
    return {"call_id": "CAL-1", "token_id": token, "opened_at": opened, **prices}


def bought(**fields):
    return world(calls=[call(entry_ref_price="10", invalidation_price="9")], **fields)


def decisions():
    yield "start", world(), [decide(), decide()]
    yield "held", bought(), [decide(), ("fire", TOKENS[0], "UPGRADE"), ("wait", 60), decide(), decide()]
    yield "rearmed", bought(), [decide(), ("fire", TOKENS[0], "DOWNGRADE"), decide(), ("wait", 5), decide()]
    late = [decide(), ("wait", 90), ("fire", TOKENS[0], "UPGRADE"), ("wait", 90)]
    yield "refreshed", bought(), [*late, decide(TOKENS[0], market(band="SUBSTANTIAL")), decide()]
    yield "conditions-expire", bought(), [decide(), ("wait", 8 * 86400), decide()]
    yield "call-near-its-end", world(calls=[call(opened="2026-12-17T01:00:00Z")]), [decide()]
    for confidence in ("HIGH", "MEDIUM", "LOW"):
        for band in ("NEGATIVE", "SUBSTANTIAL", "HEAVY"):
            given = [priced(TOKENS[0], confidence=confidence, band=band)]
            yield f"grade-{confidence}-{band}", world(truths=given), [decide()]
    yield "no-assessment", world(event=unassessed()), [decide(), publish(FULL), ("market", {"token_ids": []}, {})]
    yield "no-map", world(map=None), [decide()]
    yield "no-edge", world(), [decide(TOKENS[1])]
    yield "no-truth", world(truths=[]), [decide()]
    former = mapped(edge(TOKENS[0], current=False), edge(TOKENS[1]))
    yield "former-edge", world(map=former), [decide()]
    yield "former-edge-of-a-call", bought(map=former), [decide()]
    yield "former-edge-shown", world(TOKENS[0]), [decide(), publish(FULL), ("map", former), decide()]
    left = [
        edge(TOKENS[0], "SECONDARY", 10, edge_id="EDG-1", current=False),
        edge(TOKENS[0], "PRIMARY", 6, edge_id="EDG-2", capture_class="INDIRECT", current=False),
    ]
    for name, rows in (("first", left), ("second", left[::-1])):
        yield f"two-former-edges-{name}", bought(map=mapped(*rows, edge(TOKENS[1]))), [decide()]
    several = mapped(
        edge(TOKENS[0], "SECONDARY", 10, edge_id="EDG-1"),
        edge(TOKENS[0], "PRIMARY", 6, edge_id="EDG-2", capture_class="INDIRECT"),
        edge(TOKENS[0], "PRIMARY", 5, edge_id="EDG-3", credible=False),
    )
    yield "several-edges", world(map=several), [decide()]
    clash = [fatal(kind="UNRESOLVED"), fatal("Other token", token=TOKENS[1])]
    yield "contradictions", world(readings=[reading(1, fact(), contradictions=clash)]), [decide()]
    broken = world(readings=[reading(1, fact(), contradictions=[fatal()])])
    yield "fatal", broken, [decide()]
    yield "newest-truth", world(truths=[priced(TOKENS[0], 55, band="HEAVY"), priced(TOKENS[0], 40)]), [decide()]
    ahead = later(TOKENS[0], confidence="LOW")
    steps = [decide(), ("wait", 7 * 3600), decide()]
    yield "truth-of-a-later-cutoff", world(truths=[priced(TOKENS[0]), ahead]), steps
    yield "only-a-later-cutoff", world(truths=[ahead]), steps
    news = reading(2, fact("LIVE"), link="STATE_UPDATE")
    ended = [decide(), ("wait", 60), ("expire", TOKENS[0]), ("wait", 60)]
    yield "expired", bought(), [*ended, decide(), decide()]
    yield "expired-then-news", bought(), [*ended, ("reading", news), decide()]
    yield "expired-then-repeat", bought(), [*ended, ("reading", reading(2, fact(), link="CORROBORATION")), decide()]
    yield "expired-then-empty", bought(), [*ended, ("reading", {**news, "facts": []}), decide()]
    yield "expired-without-decision", bought(), [("expire", TOKENS[0]), decide()]
    told = [decide(), publish(UPDATE), ("wait", 60), ("sent",), decide()]
    yield "expired-and-told", bought(), [decide(), publish(FULL), ("sent",), *ended[1:], *told]


def unassessed():
    return {key: value for key, value in event().items() if key not in ("class", "dims", "horizon")}


def publications():
    ready = [decide(), publish(FULL)]
    yield "full", world(), ready
    yield "same-again", world(), [*ready, publish(FULL), publish(UPDATE)]
    moved = ("event", {"event_state": "LIVE"})
    again = [moved, ("wait", 60), publish(UPDATE), publish(UPDATE), ("wait", 60), publish(UPDATE)]
    yield "waits-for-the-interval", world(), [*ready, ("sent",), *again]
    yield "identical-after-the-interval", world(), [*ready, ("sent",), moved, ("wait", 901), *again]
    changed = publish({**UPDATE, "verdict": "Access is live"})
    yield "changed-while-waiting", world(), [*ready, ("sent",), *again, changed]
    yield "decided-while-waiting", world(), [*ready, ("sent",), *again, decide(), publish(UPDATE)]
    yield "failed-update", world(), [*ready, ("sent",), *again, ("failed",), publish(UPDATE)]
    exited = [fatal()]
    denial = reading(2, fact(quote="Denied"), link="DENIAL", contradictions=exited)
    yield "exit-while-start-waits", world(), [*ready, ("reading", denial), decide(), publish(UPDATE)]
    denied = [("reading", denial), ("event", {"lifecycle": "INVALIDATED"}), decide()]
    yield "correction", world(), [*ready, ("sent",), *denied, publish(UPDATE), publish(UPDATE)]
    corrected = [*ready, ("sent",), *denied, publish(UPDATE), ("sent",), ("wait", 901), publish(UPDATE)]
    yield "correction-once", world(), corrected
    yield "invalidated-first", world(event=event(lifecycle="INVALIDATED")), ready
    for state in ("CLOSED", "MERGED"):
        yield f"terminal-{state}", world(event=event(lifecycle=state)), [publish(FULL)]
    for level in ("LOW", "MATERIAL", "STRUCTURAL_SHOCK"):
        steps = [*ready, publish(LEAD), publish(PARTIAL), publish(UPDATE)]
        yield f"class-{level}", world(event=event(**{"class": level})), steps
    for certainty in ("MEDIUM", "LOW"):
        yield f"certainty-{certainty}", world(event=event(certainty=certainty)), ready
    yield "partial-of-major", world(), [publish(PARTIAL)]
    yield "update-first", world(), [decide(), publish(UPDATE)]
    for count in (0, 1, 3):
        why = ["One", "Two", "Three"][:count]
        yield f"why-{count}", world(), [decide(), publish({**FULL, "why": why})]
    shock = world(event=event(**{"class": "STRUCTURAL_SHOCK"}))
    for kind in (FULL, UPDATE):
        steps = [publish(PARTIAL), ("sent",), ("wait", 60), decide(), publish(kind), publish(PARTIAL), publish(kind)]
        yield f"completed-by-{kind['kind']}", shock, steps
    ahead = {**shock, "truths": [priced(TOKENS[0]), later(TOKENS[0], price="99", band="HEAVY")]}
    yield "partial-with-a-later-cutoff", ahead, [publish(PARTIAL)]
    yield "partial-with-nothing", {**shock, "map": None, "truths": []}, [publish(PARTIAL), publish(FULL)]
    yield "undecided", world(*TOKENS[:2]), [decide(), publish(FULL)]
    yield "untold-truth", world(*TOKENS[:2], truths=[priced(TOKENS[0])]), [decide(), publish(FULL)]
    yield "no-map", world(map=None), [publish(FULL)]
    yield "no-tokens", world(map=mapped()), [publish(FULL), publish(UPDATE)]
    confirmed = [*ready, ("sent",), ("wait", 1000), publish(UPDATE), ("confirm",), publish(UPDATE), ("sent",)]
    yield "milestone", world(), [*confirmed, ("wait", 1000), publish(UPDATE)]
    ended = [*ready, ("sent",), ("wait", 1000), ("expire", TOKENS[0]), ("wait", 1), decide(), publish(UPDATE)]
    yield "expired-call", world(), [*ended, ("wait", 1), ("sent",), ("wait", 1000), publish(UPDATE)]
    for marker in ("CANCELLED", "PAUSED"):
        yield f"marker-{marker}", world(), [*ready, ("event", {"negative_marker": marker}), publish(UPDATE)]
    news = reading(2, fact("LIVE", quote="Now live"), link="STATE_UPDATE", freshness="STALE")
    for name, trigger in (
        ("news", ("NEW_ITEM", news["item"])),
        ("added", ("ITEM_ADDED", news["item"])),
        ("older", ("ITEM_ADDED", "ITM-00000000000000000000000001")),
        ("unknown", ()),
        ("timer", ("CONDITION_FIRED",)),
    ):
        steps = [*ready, ("sent",), ("wait", 1000), ("reading", news), moved, publish(UPDATE, *trigger)]
        yield f"stale-{name}", world(), steps
    old = world(readings=[reading(1, fact(), freshness="STALE")])
    yield "stale-first", old, [decide(), publish(FULL), publish(FULL, "MILESTONE_DUE")]
    sources = [reading(1, fact()), reading(2, fact(verified=False), link="CORROBORATION", source="S14")]
    for precision in ("HOUR", "DAY", None):
        yield f"public-{precision}", world(event=event(public_precision=precision)), ready
    yield "never-public", world(event=event(public_at=None)), ready
    yield "scheduled", world(event=event(event_time="2026-12-25T10:00:00Z")), ready
    yield "two-sources", world(readings=sources), ready


def leads():
    material = {"event": event(**{"class": "MATERIAL"}), "map": None, "truths": []}
    start = world(**material)
    yield "lead", start, [publish(LEAD), publish(LEAD)]
    yield "lead-changes", start, [publish(LEAD), publish({**LEAD, "verdict": "Still a lead"})]
    waits = [publish(LEAD), ("sent",), ("wait", 60), publish({**LEAD, "verdict": "Still a lead"})]
    yield "lead-waits", start, [*waits, publish({**LEAD, "verdict": "Still a lead"}), publish(LEAD)]
    yield "lead-failed", start, [publish(LEAD), ("failed",), publish(LEAD)]
    for name, change in (("what", " "), ("why", []), ("why", [" "]), ("unconfirmed", None)):
        yield f"lead-without-{name}-{len(change or '')}", start, [publish({**LEAD, name: change})]
    yield "lead-without-evidence", {**start, "readings": []}, [publish(LEAD)]
    yield "lead-of-old-news", world(**{**material, "event": {**material["event"], "freshness": "STALE"}}), [publish(LEAD)]
    denial = reading(2, fact(quote="Denied"), link="DENIAL", contradictions=[fatal()])
    denied = [("reading", denial), ("event", {"lifecycle": "INVALIDATED"})]
    correction = {key: value for key, value in LEAD.items() if key != "unconfirmed"}
    correction["why"] = ["The partner denied it."]
    yield "lead-denied", start, [publish(LEAD), ("sent",), *denied, publish(UPDATE), *[publish(correction)] * 2]
    steps = [publish(LEAD), *denied, publish(correction), publish(correction), ("failed",), publish(correction)]
    yield "correction-failed", start, steps
    yield "denied-without-lead", start, [*denied, publish(correction)]
    grown = [("event", {"class": "MAJOR"}), ("map", mapped(edge(TOKENS[0]))), ("truth", priced(TOKENS[0]))]
    steps = [publish(LEAD), ("sent",), *grown, decide(), publish(FULL), publish(LEAD), publish(UPDATE)]
    yield "lead-grows", start, steps
    yield "lead-of-changed-event", start, [publish(LEAD), ("event", {"certainty": "LOW"}), publish(LEAD)]


def selections():
    roles = ("PRIMARY", "PRIMARY", "SECONDARY", "LOSER")
    waiting = [priced(token, decision={"action": "WAIT"}) for token in TOKENS]
    full = mapped(
        *(edge(token, role, 9 - n) for n, (token, role) in enumerate(zip(TOKENS, roles, strict=True))),
        least="EDG-cow",
    )
    yield "three-of-four", world(map=full, truths=waiting), [publish(FULL), ("map", full), publish(UPDATE)]
    rng = random.Random(20261224)
    for n in range(80):
        edges, former = [], {token for token in TOKENS if rng.random() < 0.1}
        for number in range(rng.randint(1, 7)):
            token = rng.choice(TOKENS)
            row = edge(
                token,
                rng.choice(("PRIMARY", "SECONDARY", "SECONDARY", "LOSER")),
                rng.choice((2, 5, 5, 7.5)),
                edge_id=f"EDG-{number}",
                credible=rng.random() < 0.8,
                tradable=rng.random() < 0.8,
                current=token not in former,
            )
            edges.append(row)
        analysis = sorted({row["token_id"] for row in edges if rng.random() < 0.9})
        least = rng.choice([None, *(row["edge_id"] for row in edges)])
        given = mapped(*edges, analysis=analysis, least=least)
        moved = mapped(*rng.sample(edges, rng.randint(1, len(edges))), analysis=analysis)
        steps = [publish(FULL), ("event", {"event_state": "LIVE"}), ("map", moved), publish(UPDATE)]
        yield f"selection-{n}", world(map=given, truths=waiting), steps


def markets():
    asked = {"token_ids": [TOKENS[0]]}
    fresh = {token: market(band=band) for token, band in zip(TOKENS, ("HEAVY", "EARLY", "UNPRICED", "X"), strict=True)}
    yield "market", world(truths=[]), [("market", asked, fresh)]
    pair = {"token_ids": list(TOKENS[:2])}
    yield "market-pair", world(*TOKENS[:2], truths=[]), [("market", pair, fresh)]
    stored = world(*TOKENS[:2], truths=[priced(TOKENS[1], band="UNPRICED")])
    yield "market-of-one", stored, [("market", asked, fresh)]
    for precision in ("EXACT", "SECOND", "MINUTE", "HOUR", "BUCKET(5m)", "BUCKET", "COLLECTION_ONLY", "BUCKET(1d)"):
        for at in (None, "2026-12-23T22:15:30.5Z"):
            for size in (None, 300):
                given = {**asked, "cutoff": at, "cutoff_prec": precision, "cutoff_bucket_size_s": size}
                yield f"market-{precision}-{at}-{size}", world(truths=[]), [("market", given, fresh)]
    for at in ("2026-12-23T22:15:30+02:00", "2026-12-23T22:15", "yesterday"):
        yield f"market-at-{at}", world(truths=[]), [("market", {**asked, "cutoff": at}, fresh)]
    yield "market-now", world(truths=[]), [("wait", 95), ("market", asked, fresh)]
    known = world(*TOKENS[:2], truths=[priced(TOKENS[0], band="HEAVY"), priced(TOKENS[1])])
    cheap = {TOKENS[0]: market(band="NEGATIVE"), TOKENS[1]: market(band="EARLY")}
    steps = [("market", {**asked, "cutoff": AHEAD}, cheap), decide(), ("market", {"token_ids": [TOKENS[1]]}, cheap)]
    yield "market-ahead", known, steps
    yield "market-outside", world(), [("market", {"token_ids": [TOKENS[1]]}, fresh)]
    yield "market-mentioned", world(map=None, truths=[]), [("market", pair, fresh), ("market", asked, fresh)]
    small = event(**{"class": "MATERIAL"})
    yield "market-of-material", world(event=small), [("market", asked, fresh)]
    yield "market-of-a-call", bought(event=small, map=None), [("market", asked, fresh)]
    yield "market-of-nothing", world(event=small), [("market", {"token_ids": []}, fresh)]
    yield "market-of-a-stranger", world(), [("market", {"token_ids": ["none:NONE"]}, fresh)]


def random_truth(rng):
    if rng.random() < 0.6:
        return strong_input(rng)["market_truth"]
    truth = card_inputs()[4]
    card_truth(rng, truth)
    if rng.random() < 0.5:
        truth.update(decision_truth(rng))
    return truth


def random_world(rng):
    tokens = rng.sample(TOKENS, rng.choice((1, 1, 2, 3)))
    roles = ("PRIMARY", "PRIMARY", "SECONDARY", "LOSER")
    start = world(*tokens)
    start["event"] = event(
        **{"class": rng.choice((*["MAJOR"] * 5, "STRUCTURAL_SHOCK", "MATERIAL"))},
        event_state=rng.choice(("ANNOUNCED", "APPROVED", "LIVE")),
        state_verified=rng.random() < 0.85,
        certainty=rng.choice((*["HIGH"] * 5, "MEDIUM", "LOW")),
        public_precision=rng.choice(("EXACT", "HOUR", "DAY", None)),
        horizon={"impact_start": rng.choice(("NOW", "DAYS", "WEEKS", "MONTHS", "UNKNOWN"))},
    )
    edges = [
        edge(
            token,
            rng.choice(roles),
            rng.choice((4, 6.5, 8, 10)),
            credible=rng.random() < 0.9,
            capture_class=rng.choice(("DIRECT", "REVENUE_CLAIM", "INDIRECT", "NARRATIVE_ONLY")),
        )
        for token in tokens
    ]
    start["map"] = mapped(*edges, least=rng.choice([None, edges[0]["edge_id"]]))
    start["truths"] = [random_priced(rng, token, 30) for token in tokens]
    if rng.random() < 0.5:
        start["calls"] = [call(tokens[0], entry_ref_price="10", invalidation_price=rng.choice(("9", "10.5")))]
    return start, tokens


def random_priced(rng, token, minute):
    truth = random_truth(rng)
    for name in ("token_id", "cutoff", "cutoff_prec", "mta_id"):
        truth.pop(name, None)
    truth["decisive_facts"] = rng.choice((list(FACTS), []))
    return {"token": token, "cutoff": CUTOFF.format(minute), "truth": without_negative_zero(truth)}


def without_negative_zero(value):
    if isinstance(value, dict):
        return {key: without_negative_zero(child) for key, child in value.items()}
    if isinstance(value, list):
        return [without_negative_zero(child) for child in value]
    return 0.0 if value == 0.0 and isinstance(value, float) else value


def random_steps(rng, tokens):
    steps = [decide(token) for token in tokens]
    steps.append(publish(rng.choice((FULL, FULL, FULL, PARTIAL, LEAD))))
    for number in range(2, rng.randint(4, 9)):
        token = rng.choice(tokens)
        clash = rng.choice(((), (), (fatal(),), (fatal(kind="UNRESOLVED", token=token),)))
        news = reading(
            number,
            fact(rng.choice(("APPROVED", "LIVE")), verified=rng.random() < 0.7),
            link=rng.choice(("STATE_UPDATE", "CORROBORATION", "CONTRADICTION")),
            freshness=rng.choice(("FRESH", "NORMAL", "STALE")),
            contradictions=clash,
        )
        steps.append(
            rng.choice(
                (
                    ("sent",),
                    ("sent",),
                    ("failed",),
                    ("wait", rng.choice((1, 100, 1000))),
                    ("reading", news),
                    ("event", {"event_state": "LIVE", "state_verified": rng.random() < 0.8}),
                    ("event", {"negative_marker": "PAUSED"}),
                    ("truth", random_priced(rng, token, 30 + number)),
                    ("fire", token, rng.choice(("UPGRADE", "DOWNGRADE"))),
                    ("expire", token),
                    ("confirm",),
                )
            )
        )
        steps.append(("wait", 1))
        if rng.random() < 0.6:
            steps += [decide(token, random_priced(rng, token, 0)["truth"])]
        if rng.random() < 0.6:
            steps.append(publish(rng.choice((UPDATE, UPDATE, UPDATE, FULL, LEAD))))
    return steps


def random_plays():
    rng = random.Random(20261225)
    for n in range(260):
        start, tokens = random_world(rng)
        yield f"random-{n}", start, random_steps(rng, tokens)


def plays(start, steps):
    try:
        asyncio.run(play(deepcopy(start), deepcopy(steps)))
    except (TypeError, AttributeError, KeyError, EarlierDecisionIsNewest):
        return False
    return True


def cases():
    for file, scenarios in (
        ("decisions", decisions),
        ("publications", publications),
        ("leads", leads),
        ("selections", selections),
        ("markets", markets),
    ):
        for name, start, steps in scenarios():
            yield GOLDEN + file + ".jsonl.gz", name, play, (start, steps)
    for name, start, steps in random_plays():
        if plays(start, steps):
            yield GOLDEN + "random.jsonl.gz", name, play, (start, steps)
