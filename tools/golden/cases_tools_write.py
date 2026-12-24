import copy
import itertools
import tempfile
from pathlib import Path

from tank.analysis.decisions import DecisionEngine
from tank.event_tools import INTEGRATION, LAYERS, STATES, EventToolService
from tank.settings import Settings
from tank.storage import MemoryRepository
from tank.util import iso

OUT = "internal/eventtools/write/testdata/golden/"
NOW = "2026-12-24T00:00:00Z"
EVENT = "EVT-00000000000000000000000001"
ITEM = "ITM-00000000000000000000000001"
UNI, AAVE, WLD = "uniswap:UNI", "aave:AAVE", "world:WLD"
STEPS = ["headline_activity", "eligible_activity", "effective_fees", "protocol_capture"]
HOSTED = {"provenance", "config_version", "code_version", "session_config_version", "session_code_version"}


class Tools(EventToolService):
    def __init__(self):
        configured = Settings(data_dir=Path(tempfile.gettempdir()) / "tools-write-vectors")
        super().__init__(MemoryRepository(), configured, None, DecisionEngine(configured))
        self.scheduled, self.raised, self.chains, self.edges = [], [], [], []
        self.hosted = set(self.provenance({})) | HOSTED
        put = self.repo.put

        async def kept(table, key, row, *args, **kwargs):
            if table == "evt.capture_chains":
                self.chains.append(copy.deepcopy(row))
            if table == "evt.beneficiary_edges":
                self.edges.append(copy.deepcopy(row))
            return await put(table, key, row, *args, **kwargs)

        self.repo.put = kept

    def shown(self, row, *names):
        hidden = self.hosted | set(names)
        return {
            key: value
            for key, value in row.items()
            if key not in hidden and not key.endswith(("_prec", "_prec_reason"))
        }

    async def schedule_milestone(self, a, c):
        self.scheduled.append(
            {"text": a["milestone"], "due_at": iso(a["due_at"]), "source_id": a["source_id"]}
        )

    async def escalate_source(self, sid, eid, reason, since, until, c):
        self.raised.append(sid)

    async def prepare(self, event=None, claims=(), chains=(), item=None):
        stored = {
            "event_id": EVENT,
            "statement": "Protocol launches",
            "entities": [],
            "tokens_mentioned": [],
            "event_state": "RUMOR",
            "state_verified": False,
            "certainty": "HIGH",
            "lifecycle": "DETECTED",
            "known_to_us_at": NOW,
            "known_to_us_at_prec": "COLLECTION_ONLY",
        }
        await self.repo.put("evt.events", EVENT, stored | (event or {}))
        for n, row in enumerate(claims, 1):
            key = f"OBS-OLD.{n}"
            await self.repo.put(
                "evt.claims", key, dict(row, claim_id=key, event_id=EVENT, obs_id="OBS-OLD", accepted=True)
            )
        for row in chains:
            await self.repo.put("evt.capture_chains", row["token_id"], dict(row, event_id=EVENT, version=1))
        self.chains, self.edges = [], []
        source = {
            "item_id": ITEM,
            "source_id": "S01",
            "source_class": "OFFICIAL",
            "observed_at": NOW,
            "observed_at_prec": "COLLECTION_ONLY",
        }
        await self.repo.put("ingest.source_items", ITEM, source | (item or {}))


async def record_event(args, item):
    tools = Tools()
    await tools.prepare(item=item)
    result = await tools.record_event(dict(args, item_id=ITEM), {})
    if not result.get("event_id"):
        return {
            "result": result,
            "reason": (await tools.require("ingest.source_items", ITEM))["extraction_reason"],
        }
    event = await tools.require("evt.events", result["event_id"])
    exact = event["event_time"]["precision"] == "EXACT" and event["event_time"]["value"]
    return {
        "entities": event["entities"],
        "tokens": event["tokens_mentioned"],
        "event_time": iso(exact) if exact else None,
        "public_at": event["public_at"],
        "timing_confidence": event["timing_confidence"],
        "stage": event["event_state"],
        "verified": event["state_verified"],
        "scheduled": tools.scheduled,
        "claims": [tools.shown(row, "claim_id", "obs_id", "event_id") for row in result["accepted_claims"]],
        "dropped": result["dropped_claims"],
    }


async def add_observation(args, claims, item, event):
    tools = Tools()
    await tools.prepare(event, claims, item=item)
    result = await tools.add_observation(dict(args, event_id=EVENT, item_id=ITEM), {})
    after = await tools.require("evt.events", EVENT)
    ids = {row["claim_id"]: n for n, row in enumerate(result["accepted_claims"], 1)}
    return {
        "stage": after["event_state"],
        "certainty": after["certainty"],
        "certainty_reason": after.get("certainty_reason"),
        "claims": [tools.shown(row, "claim_id", "obs_id", "event_id") for row in result["accepted_claims"]],
        "contradictions": [
            dict(
                tools.shown(row, "contradiction_id", "event_id", "token_id"),
                evidence=[ids[ref] for ref in row["evidence"]],
            )
            for row in result["contradictions"]
        ],
        "resolutions": [
            {"kind": row["kind"], "outcome": row["outcome"], "quotes": row["quotes"]}
            for row in after.get("milestone_resolutions", [])
        ],
    }


async def set_assessment(stage, claims, assessment, tokens, entities, statement):
    tools = Tools()
    await tools.prepare(
        {
            "event_state": stage,
            "tokens_mentioned": tokens,
            "statement": statement,
            "entities": [{"entity_id": entity, "role": "ACTOR"} for entity in entities],
        },
        claims,
    )
    result = await tools.set_assessment({"event_id": EVENT, "assessment": assessment}, {})
    return {
        "result": tools.shown(result, "ems_id", "version"),
        "chains": [tools.shown(row, "event_id", "version") for row in tools.chains],
        "raised": sorted(tools.raised),
    }


async def set_beneficiaries(stage, claims, chains, tokens, entities, args):
    tools = Tools()
    await tools.prepare(
        {
            "event_state": stage,
            "tokens_mentioned": tokens,
            "entities": [{"entity_id": entity, "role": "ACTOR"} for entity in entities],
        },
        claims,
        chains,
    )
    result = await tools.set_beneficiaries(dict(args, event_id=EVENT), {})
    ids = {row["edge_id"]: n for n, row in enumerate(tools.edges, 1)}
    shown = tools.shown(result, "map_version")
    for layer in shown["layers"].values():
        layer["edges"] = [ids[edge] for edge in layer["edges"]]
    hidden = ("edge_id", "event_id", "map_version", "capture_ref", "dependency_ref")
    return {"result": shown, "edges": [tools.shown(row, *hidden) for row in tools.edges]}


def claim(kind="FACT", state=None, verified=True, **changes):
    return {
        "type": kind,
        "subject": "Protocol",
        "predicate": "launches",
        "object": "product",
        "state_claim": state,
        "directionality": "NONE",
        "evidence_class": "PRIMARY_FACT",
        "quote": "Protocol launches product.",
        "verified": verified,
    } | changes


def moment(value="2026-12-23T10:00:00Z", precision="EXACT", **changes):
    return {"value": value, "precision": precision, "quote": None} | changes


def extraction(**changes):
    return {
        "is_event": True,
        "statement": "Protocol launches",
        "certainty": "HIGH",
        "certainty_reason": "Official post",
        "entities": [],
        "token_ids": [],
        "event_time": moment(),
        "public_at": moment(basis="Post"),
        "freshness": "FRESH",
        "claims": [],
        "next_milestone": None,
        "checked_sources": ["https://example.org/post"],
    } | changes


def cited(item="ITM-00000000000000000000000002", quote="Another quote"):
    return [{"item_id": item, "quote": quote}]


def claim_cases():
    yield "plain", [claim()]
    yield "cited", [claim(evidence=cited())]
    yield "empty-evidence", [claim(evidence=[])]
    yield "no-quote", [claim(quote="")]
    yield "several", [claim("STATE", "APPROVED"), claim("STATE", "LIVE", False), claim("NUMBER")]
    yield "missing-confirmation", [claim(verified=False, verification_missing="no official post")]
    yield "wrong-type", [claim("OPINION")]
    yield "wrong-verified", [claim(verified="yes")]
    yield "supersedes-text", [claim(supersedes_claim_ids="OBS-OLD.1")]
    yield "supersedes-number", [claim(supersedes_claim_ids=[1])]
    yield "supersedes-twice", [claim(supersedes_claim_ids=["OBS-OLD.1", "OBS-OLD.1"])]
    yield "supersedes-unknown", [claim(supersedes_claim_ids=["OBS-NONE.1"])]
    yield "supersedes-none", [claim(supersedes_claim_ids=[])]
    yield "order-of-checks", [claim("OPINION", verified="yes", supersedes_claim_ids=["OBS-NONE.1"])]


def record_cases():
    for name, claims in claim_cases():
        yield f"claims-{name}", extraction(claims=claims), {}
    for field in ("statement", "claims", "public_at"):
        yield f"missing-{field}", {k: v for k, v in extraction().items() if k != field}, {}
    yield "missing-two", {k: v for k, v in extraction().items() if k not in {"token_ids", "certainty"}}, {}
    yield "certainty", extraction(certainty="SURE"), {}
    yield "certainty-reason", extraction(certainty_reason=""), {}
    yield "no-event", extraction(is_event=False, no_event_reason="A recap"), {}
    yield "no-event-bad-time", extraction(is_event=False, public_at=moment("soon", basis="Post")), {}
    yield "public-time", extraction(public_at=moment("yesterday", basis="Post")), {}
    for precision in ("EXACT", "HOUR", "DAY"):
        yield (
            f"public-{precision}".lower(),
            extraction(public_at=moment(precision=precision, basis="Post")),
            {},
        )
    yield "timing-given", extraction(timing_confidence="LOW"), {}
    for precision in ("EXACT", "BUCKET_1H", "BUCKET_1D", "UNKNOWN"):
        for label, value in (("time", "2026-12-23T10:00:00+03:00"), ("null", None)):
            yield f"happened-{precision}-{label}".lower(), extraction(event_time=moment(value, precision)), {}
    yield "happened-bad", extraction(event_time=moment("someday")), {}
    named = {"role": "ACTOR"}
    entities = {
        "registered": [dict(named, entity_id="uniswap")],
        "unknown": [dict(named, name=" Acme Labs ")],
        "both": [dict(named, entity_id="uniswap", name="Anything")],
        "resolvable": [dict(named, name="Uniswap")],
        "blank": [dict(named, name=" ")],
        "nameless": [named],
    }
    for name, given in entities.items():
        yield f"entity-{name}", extraction(entities=given), {}
    tokens = {
        "registered": {"token_ids": [UNI, AAVE, UNI]},
        "unknown": {"token_ids": [UNI], "token_names": ["ZZZQ", " ZZZQ "]},
        "resolvable": {"token_names": ["$UNI"]},
        "blank": {"token_names": [" "]},
    }
    for name, given in tokens.items():
        yield f"token-{name}", extraction(**given), {}
    step = {"kind": "Vote", "due_at": "2026-12-30", "source_id": "S15"}
    vote = {"source_id": "S24", "end": "2026-12-28T12:00:00Z", "end_prec": "EXACT"}
    yield "milestone", extraction(next_milestone=step), {}
    yield "milestone-undated", extraction(next_milestone=dict(step, due_at=None)), {}
    yield "milestone-nameless", extraction(next_milestone=dict(step, kind="")), {}
    yield "milestone-source", extraction(next_milestone=dict(step, source_id="S999")), {}
    yield "vote", extraction(claims=[claim()], next_milestone=step), vote
    yield "vote-without-claims", extraction(next_milestone=step), vote
    yield "vote-without-end", extraction(claims=[claim()], next_milestone=step), {"source_id": "S24"}


def observation(link="STATE_UPDATE", claims=(), **changes):
    given = {"link": link, "claims": list(claims), "public_at": moment(basis="Post"), "freshness": "FRESH"}
    return given | changes


def observation_cases():
    for name, claims in claim_cases():
        yield f"claims-{name}", observation(claims=claims), {}, {}
    links = ("CORROBORATION", "STATE_UPDATE", "CONTRADICTION", "DENIAL")
    for link, (label, claims) in itertools.product(
        (*links, "ORIGIN"),
        {"none": [], "proven": [claim("STATE", "LIVE")], "unproven": [claim("STATE", "LIVE", False)]}.items(),
    ):
        yield f"link-{link}-{label}".lower(), observation(link, claims), {}, {}
    for field in ("public_at", "freshness"):
        yield f"missing-{field}", {k: v for k, v in observation().items() if k != field}, {}, {}
    yield "certainty", observation(certainty="LOW"), {}, {}
    yield "certainty-reason", observation(certainty="LOW", certainty_reason="Doubt"), {}, {}
    yield "reason-alone", observation(certainty_reason="Doubt"), {}, {}
    yield "certainty-wrong", observation(certainty="SURE"), {}, {}

    due = {"kind": "Vote", "due_at": "2026-12-24T00:05:00Z", "source_id": "S15"}
    waiting = {"next_milestone": due}
    official = {"source_id": "S15"}
    moved, still = [claim("STATE", "LIVE")], [claim()]
    explicit = {"outcome": "Passed", "quote": "The vote passed."}
    settled = {
        "moved": (observation(claims=moved), official, waiting),
        "still": (observation(claims=still), official, waiting),
        "explicit": (observation(claims=still, milestone_outcome=explicit), official, waiting),
        "denied": (observation("DENIAL", still), official, waiting),
        "denied-explicit": (observation("DENIAL", still, milestone_outcome=explicit), official, waiting),
        "unverified": (observation(claims=[claim("STATE", "LIVE", False)]), official, waiting),
        "other-source": (observation(claims=moved), {"source_id": "S01"}, waiting),
        "early": (
            observation(claims=moved),
            official,
            {"next_milestone": dict(due, due_at="2026-12-24T00:05:00.000001Z")},
        ),
        "quotes": (
            observation(claims=[*moved, claim(evidence=cited()), claim(verified=False)]),
            official,
            waiting,
        ),
        "without": (observation(claims=moved), official, {}),
    }
    for name, given in settled.items():
        yield f"milestone-{name}", *given
    pages = {
        "sec": "https://www.sec.gov/news/x",
        "upper": "https://BLOG.Uniswap.org:443/x",
        "parent": "https://uniswap.org/x",
        "snapshot": "https://snapshot.org/#/x",
        "percent": "https://blog.uniswap.org/100%-live",
        "port": "https://blog.uniswap.org:main/x",
        "login": "https://a:b@blog.uniswap.org/x",
        "tab": "https://blog.\tuniswap.org/x",
        "bare": "blog.uniswap.org/x",
    }
    for (name, url), kind in itertools.product(pages.items(), ("FETCHED_PAGE", "SEARCH_RESULT")):
        for source in ("S01", "S14", "S15", "S24"):
            page = {"source_id": "WEB", "url": url, "evidence_kind": kind}
            wanted = {"next_milestone": dict(due, source_id=source)}
            yield f"page-{name}-{kind}-{source}".lower(), observation(claims=moved), page, wanted


def dimension(value=None, evidence=(), **changes):
    reason = "NOT_SUPPORTED" if value is None else None
    return {"value": value, "reason": reason, "rationale": "Why", "evidence": list(evidence)} | changes


NAMES = [
    "economic_directness",
    "magnitude",
    "permanence",
    "distribution_expansion",
    "mechanical_flows",
    "surprise",
    "implementation",
]


def horizon(start="WEEKS", ramp="GRADUAL", dependencies=(), **changes):
    return {
        "impact_start": start,
        "ramp_shape": ramp,
        "dependencies": list(dependencies),
        "time_to_materiality": "Unknown",
        "timing_confidence": "LOW",
    } | changes


def assessment(dims=None, **changes):
    return {
        "dims": {name: dimension() for name in NAMES} | (dims or {}),
        "class": "MATERIAL",
        "impact_horizon": horizon(),
    } | changes


def chain(token=UNI, score=9, measured=(), active=True, evidence=()):
    empty = {
        "unit": "USD",
        "window": None,
        "observed_at": None,
        "precision": None,
        "coverage": None,
        "reason": "NOT_SUPPORTED",
    }
    steps = [*STEPS, "token_flow_annual_usd", "token_flow_pct_mcap"]
    return {name: dict(empty, value=5 if name in measured else None) for name in steps} | {
        "token_id": token,
        "token_mechanism": {"type": "BUYBACK", "active": active, "evidence": list(evidence)},
        "capture_score": score,
    }


def assessment_cases():
    base = [claim("STATE", "PROPOSED"), claim("TIMESTAMP"), claim("FACT", verified=False)]
    first, dated, weak = "OBS-OLD.1", "OBS-OLD.2", "OBS-OLD.3"

    def case(given, stage="PROPOSED", tokens=(), entities=(), statement="Protocol launches"):
        return stage, base, given, list(tokens), list(entities), statement

    for stage in STATES:
        yield f"stage-{stage}".lower(), case(assessment(), stage)
    for label in ("LOW", "MATERIAL", "MAJOR", "STRUCTURAL_SHOCK", "HUGE"):
        yield (
            f"class-{label}".lower(),
            case(assessment(**{"class": label}), tokens=[UNI], entities=["ripple"]),
        )
    yield (
        "sources-resolved",
        case(assessment(**{"class": "MAJOR"}), tokens=["AAVE", "UNRESOLVED:QQ"], entities=["sec", "nobody"]),
    )
    yield "reasons", case(assessment(class_reasons=["New flow"], magnitude_basis={"kind": "USAGE_REVENUE"}))
    wrong = {
        "absent": None,
        "too-high": dimension(10.5, [first]),
        "negative": dimension(-1, [first]),
        "text": dimension("5", [first]),
        "no-rationale": dimension(5, [first], rationale=""),
        "unknown-claim": dimension(5, ["OBS-NONE.1"]),
        "uncited": dimension(5),
        "uncited-zero": dimension(0),
        "no-reason": dimension(reason=None),
        "good": dimension(7.5, [first, weak]),
        "zero": dimension(0, [first]),
    }
    for (label, given), name in itertools.product(wrong.items(), ("magnitude", "implementation")):
        yield f"dimension-{name}-{label}", case(assessment({name: given}))
    in_days, later = "2026-12-30T23:59:59Z", "2026-12-31T00:00:00Z"
    for stage, start in itertools.product(STATES, ("NOW", "DAYS", "WEEKS")):
        yield f"horizon-{stage}-{start}".lower(), case(assessment(impact_horizon=horizon(start)), stage)
    for label, due, cited_claim, needs in (
        ("soon", in_days, dated, ["Vote"]),
        ("soon-alone", in_days, dated, []),
        ("now", NOW, dated, ["Vote"]),
        ("past", "2026-12-23T23:59:59Z", dated, ["Vote"]),
        ("week", later, dated, ["Vote"]),
        ("bad", "soon", dated, ["Vote"]),
        ("not-dated", in_days, first, ["Vote"]),
        ("unknown", in_days, "OBS-NONE.1", ["Vote"]),
    ):
        proof = [{"claim_id": cited_claim, "due_at": due, "quote": "On that day"}]
        for start in ("DAYS", "NOW"):
            given = horizon(start, dependencies=needs, timing_evidence=proof)
            yield f"timing-{label}-{start}".lower(), case(assessment(impact_horizon=given))
    for label, at, ref in (
        ("effective", NOW, first),
        ("future", "2026-12-24T00:00:01Z", first),
        ("unverified", NOW, weak),
        ("not-a-state", NOW, dated),
        ("bad", "now", first),
    ):
        access = {"claim_id": ref, "instrument_id": "x", "quote": "Now", "effective_at": at}
        given = horizon("NOW", immediate_market_access=access)
        yield f"access-{label}", case(assessment(impact_horizon=given), "SIGNED")
    yield "conditional", case(assessment(impact_horizon=horizon(ramp="CONDITIONAL")))
    yield (
        "conditional-named",
        case(assessment(impact_horizon=horizon(ramp="CONDITIONAL", dependencies=["Vote"]))),
    )
    for score, measured, active, evidence in itertools.product(
        (None, 0, 3, 4.5, 7, 10),
        ((), ("eligible_activity",), ("effective_fees",)),
        (True, False),
        ((), (first,), (weak,), ("OBS-NONE.1",)),
    ):
        name = f"chain-{score}-{'-'.join(measured)}-{active}-{'-'.join(evidence)}".lower()
        given = chain(score=score, measured=measured, active=active, evidence=evidence)
        yield name, case(assessment(capture_chains=[given]))
    yield "chains", case(assessment(capture_chains=[chain(UNI), chain(AAVE, 2)]))


REASONS = dict.fromkeys(LAYERS, "None found")


def edge(token=UNI, role="PRIMARY", evidence=("OBS-OLD.1",), exposure=6, **changes):
    entity = token.split(":")[0] if token else None
    return {
        "entity_id": entity,
        "token_id": token,
        "role": role,
        "layer": "VENUE_DEX",
        "direction": "POSITIVE",
        "causal_chain": "More fees",
        "directionality": "BOTH",
        "exposure_score": exposure,
        "edge_certainty": "HIGH",
        "evidence": list(evidence),
    } | changes


def mapped(edges, **changes):
    return {"edges": edges, "layer_reasons": REASONS} | changes


def beneficiary_cases():
    base = [claim("RELATION"), claim("STATE", "LIVE", directionality="BOTH"), claim("STATE", "BUILT")]
    cause, live, built = "OBS-OLD.1", "OBS-OLD.2", "OBS-OLD.3"
    captured = [
        dict(chain(token, evidence=["OBS-OLD.1"]), capture_score=score, capture_class="INDIRECT")
        for token, score in ((UNI, 6), (AAVE, 4), (WLD, 3), ("curve:CRV", 5), ("chainlink:LINK", 7))
    ]

    def case(args, stage="APPROVED", claims=base, chains=captured, tokens=(), entities=()):
        return stage, claims, chains, list(tokens), list(entities), args

    yield "one", case(mapped([edge()]))
    yield "empty", case(mapped([]))
    yield "no-chain", case(mapped([edge()]), chains=[])
    for stage, exposure in itertools.product(STATES, (0, 5.9, 6, 7.9, 8, 9.9, 10)):
        yield f"primary-{stage}-{exposure}".lower(), case(mapped([edge(exposure=exposure)]), stage)
    for role, state, side, exposure in itertools.product(
        ("SECONDARY", "COMPETITOR", "LOSER"),
        [*INTEGRATION, None],
        ("BOTH", "SOURCE_SIDE_SUPPORT"),
        (4, 6, 8, 10),
    ):
        claims = [claim("STATE", state, directionality=side)]
        name = f"{role}-{state}-{side}-{exposure}".lower()
        yield name, case(mapped([edge(AAVE, role, exposure=exposure)]), claims=claims)
    for side, exposure in itertools.product(("COUNTERPARTY_ADOPTION", "BOTH", "NONE"), (6, 8, 10)):
        claims = [claim("STATE", "MATERIAL_USAGE", directionality=side, evidence=cited())]
        for role in ("PRIMARY", "SECONDARY"):
            name = f"counterparty-{role}-{side}-{exposure}".lower()
            yield name, case(mapped([edge(AAVE, role, exposure=exposure)]), "LIVE", claims=claims)
    wrong = {
        "exposure-text": edge(exposure="6"),
        "exposure-bool": edge(exposure=True),
        "exposure-high": edge(exposure=11),
        "exposure-negative": edge(exposure=-1),
        "layer": edge(layer="NOWHERE"),
        "role": edge(role="FRIEND"),
        "no-evidence": edge(evidence=()),
        "unknown-evidence": edge(evidence=("OBS-NONE.1",)),
        "no-cause": edge(causal_chain=""),
        "no-name": edge(entity_id=None),
        "resolvable-entity": edge(entity_id=None, entity_name="Uniswap"),
        "unknown-entity": edge(None, entity_id=None, entity_name="Acme"),
        "unknown-token": edge(None, entity_id=None, entity_name="Acme", token_name="ACMQ"),
        "resolvable-token": edge(None, entity_id="uniswap", token_name="UNI"),
        "two-tokens": edge(token_name="ACMQ"),
        "certainty-low": edge(edge_certainty="LOW"),
        "certainty-medium": edge(edge_certainty="MEDIUM"),
    }
    for label, given in wrong.items():
        yield f"edge-{label}", case(mapped([given]))
    thesis = {"mechanism": "Loses share", "quote": "Moves volume away", "claim_ids": [cause]}
    loser = {"role": "LOSER", "direction": "NEGATIVE", "evidence": [cause, built]}
    theses = {
        "proven": edge(**loser, negative_thesis=thesis),
        "weak": edge(**loser, exposure=4, negative_thesis=thesis),
        "absent": edge(**loser),
        "positive": edge(**dict(loser, direction="POSITIVE"), negative_thesis=thesis),
        "secondary": edge(**dict(loser, role="SECONDARY"), negative_thesis=thesis),
        "no-mechanism": edge(**loser, negative_thesis=dict(thesis, mechanism="")),
        "no-quote": edge(**loser, negative_thesis=dict(thesis, quote="")),
        "no-claims": edge(**loser, negative_thesis=dict(thesis, claim_ids=[])),
        "not-a-relation": edge(**loser, negative_thesis=dict(thesis, claim_ids=[built])),
        "other-evidence": edge(**loser, negative_thesis=dict(thesis, claim_ids=[cause, live])),
        "unknown-claim": edge(**loser, negative_thesis=dict(thesis, claim_ids=["OBS-NONE.1"])),
    }
    for label, given in theses.items():
        yield f"thesis-{label}", case(mapped([given]))
    helped = [live, cause]
    names = [UNI, AAVE, "curve:CRV", "chainlink:LINK", WLD]
    many = [edge(token, "SECONDARY", helped, 6 + n % 3) for n, token in enumerate([*names, UNI])]
    losers = [edge(token, "LOSER", helped, 6 + n) for n, token in enumerate(names[:3])]
    yield "ranking", case(mapped([edge(WLD), *many, *losers]))
    yield "ranking-tie", case(mapped([edge(AAVE, "SECONDARY", helped), edge(UNI, "SECONDARY", helped, 4)]))
    yield "compatible-entity", case(mapped([]), entities=["uniswap", "aave"])
    yield "compatible-token", case(mapped([]), tokens=[UNI, "UNRESOLVED:QQ"])
    yield "compatible-covered", case(mapped([edge(exposure=4)]), entities=["uniswap"])
    yield (
        "compatible-order",
        case(mapped([edge(AAVE)]), entities=["aave", "curve"], tokens=["chainlink:LINK"]),
    )
    yield "notes-absent", case({"edges": [edge()]})
    yield "notes-blank", case(mapped([edge()], layer_reasons=dict(REASONS, ORACLE_DATA=" ")))
    yield "notes-null", case(mapped([edge()], layer_reasons=dict(REASONS, VENUE_DEX=None)))
    covered = {name: note for name, note in REASONS.items() if name != "VENUE_DEX"}
    yield "notes-covered", case(mapped([edge(AAVE, "SECONDARY", helped)], layer_reasons=covered))
    statuses = {"VENUE_DEX": "NONE", "ORACLE_DATA": "NONE"}
    yield "statuses", case(mapped([edge()], layer_statuses=statuses))
    yield "secondary-reason", case(mapped([edge()], no_credible_secondary_reason="Too early"))
    yield (
        "secondary-reason-unused",
        case(mapped([edge(AAVE, "SECONDARY", helped)], no_credible_secondary_reason="Too early")),
    )


def cases():
    for name, args, item in record_cases():
        yield OUT + "record_event.jsonl.gz", name, record_event, [args, item]
    prior = [claim("RELATION")]
    for name, args, item, event in observation_cases():
        yield OUT + "add_observation.jsonl.gz", name, add_observation, [args, prior, item, event]
    for name, args in assessment_cases():
        yield OUT + "set_assessment.jsonl.gz", name, set_assessment, list(args)
    for name, args in beneficiary_cases():
        yield OUT + "set_beneficiaries.jsonl.gz", name, set_beneficiaries, list(args)
