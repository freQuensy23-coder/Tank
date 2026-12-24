import itertools
import tempfile
from pathlib import Path

from cases_tools_contract_arguments import argument_and_result_cases
from cases_tools_contract_dispatch import dispatch_cases
from cases_tools_contract_schema import schema_cases

from tank.analysis.decisions import DecisionEngine
from tank.event_tools import EventToolService
from tank.market.capture import event_anchor
from tank.settings import Settings
from tank.storage import MemoryRepository

EVENTS = "internal/eventdom/testdata/golden/events.jsonl.gz"
NOW = "2026-12-24T00:00:00Z"
EVENT = "EVT-00000000000000000000000001"
ITEM = "ITM-00000000000000000000000001"
TOKEN = "world:WLD"
OTHER = "aave:AAVE"


def settings():
    return Settings(data_dir=Path(tempfile.gettempdir()) / "tools-contract-vectors")


class Tools(EventToolService):
    def __init__(self, claims=(), truths=None):
        configured = settings()
        super().__init__(MemoryRepository(), configured, None, DecisionEngine(configured))
        self.claims, self.truths, self.written = list(claims), truths, []

    async def validate_claims(self, *_):
        return self.claims, []

    async def contradiction(self, eid, kind, description, evidence, c, *, token_id=None):
        self.written.append(
            {"type": kind, "description": description, "evidence": evidence, "token_id": token_id}
        )
        return await super().contradiction(eid, kind, description, evidence, c, token_id=token_id)

    async def require(self, table, key):
        if table == "ops.jobs" and self.truths is not None:
            return {"status": "DONE", "result": self.truths[key]}
        return await super().require(table, key)


async def apply_reading(event, link, claims, known):
    tools = Tools([dict(row, claim_id=f"OBS-NEW.{n}", object="Vote") for n, row in enumerate(claims, 1)])
    stored = {
        "event_id": EVENT,
        "event_state": event["stage"],
        "state_verified": event["verified"],
        "lifecycle": {"OPEN": "SCORED"}.get(event["lifecycle"], event["lifecycle"]),
        "certainty": "HIGH",
    }
    await tools.repo.put("evt.events", EVENT, stored)
    await tools.repo.put(
        "ingest.source_items",
        ITEM,
        {"item_id": ITEM, "source_id": "S01", "observed_at": NOW, "observed_at_prec": "COLLECTION_ONLY"},
    )
    for row in known:
        await tools.repo.put("evt.claims", row["claim_id"], row)
    await tools.add_observation(
        {
            "event_id": EVENT,
            "item_id": ITEM,
            "link": link,
            "claims": [],
            "public_at": {"value": None, "precision": None, "basis": "unknown", "quote": None},
            "freshness": "UNKNOWN",
        },
        {},
    )
    after = await tools.repo.get("evt.events", EVENT)
    return {
        "stage": after["event_state"],
        "verified": after["state_verified"],
        "marker": after.get("negative_marker"),
        "lifecycle": {"SCORED": "OPEN"}.get(after["lifecycle"], after["lifecycle"]),
        "changed": after["event_state"] != event["stage"],
        "contradictions": tools.written,
    }


def claim(state=None, verified=True, dependency=None):
    row = {
        "type": "STATE",
        "verified": verified,
        "state_claim": state,
        "evidence": [{"item_id": ITEM, "quote": "quoted"}],
    }
    return row if dependency is None else dict(row, approval_dependency=dependency)


def reading_cases():
    def event(stage="PROPOSED", verified=False, lifecycle="OPEN"):
        return {"stage": stage, "verified": verified, "lifecycle": lifecycle}

    relation = {
        "claim_id": "OBS-OLD.1",
        "event_id": EVENT,
        "accepted": True,
        "type": "RELATION",
        "evidence": [{"item_id": ITEM, "quote": "quoted"}],
    }
    stages = ["RUMOR", "PROPOSED", "APPROVED", "SIGNED", "DEPLOYED", "LIVE", "MONEY_FLOWING"]
    for before, after, known, proven in itertools.product(stages, stages, (True, False), (True, False)):
        name = f"stage-{before}-{after}-{known}-{proven}".lower()
        yield name, (event(before, known), "STATE_UPDATE", [claim(after, proven)], [])
    links = ("CORROBORATION", "STATE_UPDATE", "CONTRADICTION", "DENIAL")
    contents = {
        "none": [],
        "plain": [claim()],
        "unproven": [claim(verified=False)],
        "mixed": [claim(verified=False), claim("LIVE"), claim("APPROVED", False)],
        "paused": [claim("PAUSED")],
        "cancelled": [claim("CANCELLED", False), claim("REVERSED")],
        "rejected": [claim("REJECTED")],
    }
    for link, lifecycle, (label, claims) in itertools.product(
        links, ("OPEN", "CLOSED", "INVALIDATED"), contents.items()
    ):
        yield f"link-{link}-{lifecycle}-{label}".lower(), (event(lifecycle=lifecycle), link, claims, [])
    dependencies = {
        "event": {"scope": "EVENT", "token_ids": [], "claim_ids": ["OBS-OLD.1"]},
        "token": {"scope": "TOKEN", "token_ids": [TOKEN, OTHER], "claim_ids": ["OBS-OLD.1"]},
        "event-with-token": {"scope": "EVENT", "token_ids": [TOKEN], "claim_ids": ["OBS-OLD.1"]},
        "token-without-target": {"scope": "TOKEN", "token_ids": [], "claim_ids": ["OBS-OLD.1"]},
        "no-claims": {"scope": "EVENT", "token_ids": [], "claim_ids": []},
        "no-scope": {"scope": None, "token_ids": [], "claim_ids": ["OBS-OLD.1"]},
        "unregistered": {"scope": "TOKEN", "token_ids": ["nobody:NONE"], "claim_ids": ["OBS-OLD.1"]},
    }
    for label, dependency in dependencies.items():
        rejected = [claim("APPROVED"), claim("REJECTED", dependency=dependency)]
        yield f"approval-{label}", (event(), "STATE_UPDATE", rejected, [relation])
    whole = [claim("REJECTED", dependency=dependencies["event"])]
    for label, change in {
        "not-a-relation": {"type": "STATE"},
        "without-evidence": {"evidence": []},
    }.items():
        yield f"approval-{label}", (event(), "STATE_UPDATE", whole, [dict(relation, **change)])
    yield "approval-contradiction-order", (event(), "CONTRADICTION", whole, [relation])


async def least_repriced(edges, truths):
    tools = Tools(truths={token: dict(row, token_id=token) for token, row in truths.items()})
    await tools.repo.put(
        "evt.events", EVENT, {"event_id": EVENT, "current_ems_id": "ems", "tokens_mentioned": []}
    )
    await tools.repo.put("evt.ems_assessments", "ems", {"class": "MAJOR"})
    mapping = {"event_id": EVENT, "map_version": 1, "analysis_set": sorted(truths)}
    await tools.repo.put("evt.beneficiary_maps", f"{EVENT}:1", mapping)
    for edge in edges:
        await tools.repo.put(
            "evt.beneficiary_edges", edge["edge_id"], dict(edge, event_id=EVENT, map_version=1)
        )

    async def enqueue(kind, payload, *_, **__):
        return {"job_id": payload["token_id"]}

    tools.repo.enqueue = enqueue
    await tools.get_market_truth({"event_id": EVENT, "token_ids": sorted(truths)}, {})
    stored = await tools.repo.get("evt.beneficiary_maps", f"{EVENT}:1")
    return {"edge_id": stored["least_repriced_edge"], "reason": stored["least_repriced_reason"]}


def truth(band="EARLY", percentile=50.0, liquidity="NORMAL"):
    return {
        "liquidity": {"liquidity_state": liquidity},
        "relative": {"repricing_band": band, "windows": {"EVENT": {"pctile": percentile}}},
    }


def edge(number, token, exposure=5, credible=True):
    return {"edge_id": f"EDG-{number}", "token_id": token, "exposure_score": exposure, "credible": credible}


def repriced_cases():
    both = [edge(1, TOKEN), edge(2, OTHER)]
    yield "nothing", ([], {})
    for left, right in itertools.product(
        ["NEGATIVE", "UNPRICED", "EARLY", "SUBSTANTIAL", "HEAVY", "UNKNOWN"], repeat=2
    ):
        yield f"band-{left}-{right}".lower(), (both, {TOKEN: truth(left), OTHER: truth(right)})
    for label, second in {
        "lower-percentile": truth(percentile=12),
        "zero-percentile": truth(percentile=0),
        "no-percentile": truth("NEGATIVE", None),
        "thin": truth("NEGATIVE", 1, "THIN"),
        "empty": {},
    }.items():
        yield label, (both, {TOKEN: truth(), OTHER: second})
    yield "exposure", ([edge(1, TOKEN, 3), edge(2, OTHER, 8)], {TOKEN: truth(), OTHER: truth()})
    yield "edge-order", ([edge(9, TOKEN), edge(2, OTHER)], {TOKEN: truth(), OTHER: truth()})
    yield (
        "not-credible",
        ([edge(1, TOKEN, credible=False), edge(2, OTHER)], {TOKEN: truth("NEGATIVE"), OTHER: truth()}),
    )
    yield "no-token", ([edge(1, None), edge(2, OTHER)], {OTHER: truth()})


async def reconcile(asked, existing):
    tools = Tools()
    names = {row["cond_id"] for row in existing}
    armed = {row["cond_id"] for row in existing if row["status"] == "ARMED"}
    result = {"dec_id": "DEC-1", "event_id": EVENT, "token_id": TOKEN, "conditions": asked}
    await tools.reconcile_conditions(result, existing, [], {})
    shown = result["conditions"]
    return {
        "keep": [row["cond_id"] for row in shown if row["cond_id"] in names],
        "cancel": sorted(
            row["cond_id"] for row in existing if row["status"] == "CANCELLED" and row["cond_id"] in armed
        ),
        "add": [
            {
                "role": row["role"],
                "expr": row["expr"],
                "text": row["human_text"],
                "needs_clear": "rearmed_from" in row,
            }
            for row in shown
            if row["cond_id"] not in names
        ],
    }


def reconcile_cases():
    def leaf(value, metric="relative.pctile"):
        return {"metric": metric, "op": ">=", "value": value, "window": "W1H"}

    def want(role="UPGRADE", expr=None, text="Asked"):
        return {"role": role, "expr": expr or leaf(80), "human_text": text}

    def have(number, status="ARMED", expires="2026-12-26T00:00:00Z", agent=False, **changes):
        row = dict(
            want(text="Stored"),
            cond_id=f"CND-{number}",
            status=status,
            created_at=f"2026-12-2{number}T00:00:00Z",
        )
        row.update(expires_at=expires, **changes)
        return dict(row, agent_defined=True, role="AGENT") if agent else row

    yield "first", ([want()], [])
    yield "none-asked", ([], [have(1), have(2, "FIRED"), have(3, agent=True)])
    yield "same", ([want()], [have(1)])
    yield "same-twice", ([want()], [have(1), have(2)])
    yield "expired", ([want()], [have(1, expires="2026-12-23T00:00:00Z")])
    yield "expires-now", ([want()], [have(1, expires=NOW)])
    yield "fired", ([want()], [have(1, "FIRED")])
    yield "fired-and-armed", ([want()], [have(1, "FIRED"), have(2)])
    yield "cancelled", ([want()], [have(1, "CANCELLED")])
    yield "other-role", ([want("DOWNGRADE")], [have(1)])
    yield "other-expression", ([want(expr=leaf(81))], [have(1)])
    yield "analyst", ([want()], [have(1, agent=True)])
    tree = {"all": [leaf(80), {"any": [leaf(1, "a"), leaf(2, "b")]}]}
    yield "tree", ([want(expr=tree), want("INVALIDATION")], [have(1, expr=tree), have(2)])


def own_time(event):
    anchor = event_anchor(event)
    return {"kind": anchor["type"], "at": anchor["ts"]}


def time_cases():
    start = {"value": "2026-12-23T10:00:00Z", "precision": "EXACT"}
    known = {"known_to_us_at": "2026-12-23T12:00:00.123456Z", "known_to_us_at_prec": "COLLECTION_ONLY"}
    public = {"public_at": "2026-12-23T11:00:00Z", "public_at_prec": "EXACT"}
    for verified, (label, clock) in itertools.product(
        (True, False), {"start": {"event_time": start}, "none": {}}.items()
    ):
        for shown in (public, {}):
            name = f"{label}-{'verified' if verified else 'claimed'}-{'public' if shown else 'known'}"
            yield name, ({"state_verified": verified, **clock, **shown, **known},)


async def recorded_event(arguments):
    tools = EventToolService(MemoryRepository(), settings(), None, None)
    await tools.repo.put(
        "ingest.source_items",
        ITEM,
        {
            "item_id": ITEM,
            "source_id": "S01",
            "source_class": "PRIMARY",
            "observed_at": "2026-12-23T12:00:00Z",
            "observed_at_prec": "COLLECTION_ONLY",
        },
    )
    recorded = await tools.record_event(dict(arguments, item_id=ITEM), {})
    event = await tools.repo.get("evt.events", recorded["event_id"])
    claims = recorded["accepted_claims"]
    shown = {
        key: event.get(key)
        for key in (
            "statement",
            "entities",
            "tokens_mentioned",
            "theme_tags",
            "public_at",
            "public_at_basis",
            "known_to_us_at",
            "freshness",
            "event_state",
            "state_verified",
            "certainty",
            "certainty_reason",
            "next_milestone",
            "negative_marker",
        )
    }
    if shown["next_milestone"]:
        shown["next_milestone"] = {
            key: event["next_milestone"][key] for key in ("kind", "due_at", "source_id")
        }
    shown["event_time"] = {key: event["event_time"][key] for key in ("value", "precision")}
    shown["certainty_evidence"] = [
        n for n, row in enumerate(claims, 1) if row["claim_id"] in event["certainty_evidence_claims"]
    ]
    return shown


def recorded_cases():
    start = {"value": "2026-12-23T10:00:00Z", "precision": "EXACT", "quote": None}
    plain = {
        "is_event": True,
        "statement": "Protocol fee goes live",
        "certainty": "HIGH",
        "certainty_reason": "Official text",
        "entities": [{"entity_id": "world", "role": "ACTOR"}],
        "token_ids": [TOKEN],
        "event_time": start,
        "public_at": dict(start, basis="Article timestamp"),
        "freshness": "FRESH",
        "claims": [claim("LIVE"), claim("PAUSED", False), claim("APPROVED", False)],
        "next_milestone": None,
        "checked_sources": ["S01"],
    }
    yield "plain", (plain,)
    vote = {"kind": "Vote ends", "due_at": "2026-12-26T10:00:00Z", "source_id": "S01"}
    unknown = {"value": None, "precision": None, "quote": None}
    yield "milestone", (dict(plain, next_milestone=vote, claims=[], entities=[], event_time=unknown),)


def cases():
    for function, group in (
        (apply_reading, reading_cases),
        (least_repriced, repriced_cases),
        (reconcile, reconcile_cases),
        (own_time, time_cases),
        (recorded_event, recorded_cases),
    ):
        for name, args in group():
            yield EVENTS, f"{function.__name__}-{name}", function, args
    yield from schema_cases()
    yield from argument_and_result_cases()
    yield from dispatch_cases()
