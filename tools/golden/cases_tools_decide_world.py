import functools
import sys
import tempfile
from copy import deepcopy
from datetime import timedelta
from pathlib import Path
from types import SimpleNamespace

from tank.agents.context import ModelContext, clean_value
from tank.agents.sessions import SessionService
from tank.analysis.decisions import DecisionEngine
from tank.delivery import DeliveryService
from tank.event_tools import EventToolService
from tank.settings import Settings
from tank.storage import MemoryRepository
from tank.time_precision import collection_clock, propagate_timestamp
from tank.util import canonical_json, iso, new_id, utcnow

EVENT = "EVT-00000000000000000000000001"
SESSION = "SES-1"
ALERTS = "telegram:alerts"
CONDITION = ("token_id", "role", "human_text", "expr", "status", "created_at", "expires_at", "fired_at")
SOURCES = ("S01", "S14")
RECORDER = sys.modules["__main__"]


@functools.cache
def configured():
    settings = Settings(data_dir=Path(tempfile.mkdtemp(prefix="tools-decide-")))
    object.__setattr__(settings, "load_config", functools.cache(settings.load_config))
    return settings


class EarlierDecisionIsNewest(Exception):
    pass


class Upload:
    async def mounted_paths(self, session):
        return set()

    async def request(self, method, path, **options):
        for name, content, _ in options.get("files", {}).values():
            self.files[name] = content.decode("utf-8")
        return {"id": "file"}

    def __init__(self):
        self.files = {}


class World:
    def __init__(self, start):
        self.settings = configured()
        self.repo = MemoryRepository()
        self.boundary = ModelContext(self.repo, self.settings, {"session_id": SESSION, "event_id": EVENT})
        self.tools = EventToolService(self.repo, self.settings, None, DecisionEngine())
        self.start = deepcopy(start)
        self.truths, self.fresh, self.captures = 0, {}, []
        self.settled, self.maps = set(), 0
        self.enqueue, self.repo.enqueue = self.repo.enqueue, self.queue

    async def build(self):
        for source in self.settings.load_config("sources")["sources"]:
            if source["source_id"] in SOURCES:
                await self.repo.put("reg.sources", source["source_id"], source)
        await self.event(self.start["event"])
        await self.map(self.start.get("map"))
        for reading in self.start.get("readings", []):
            await self.reading(reading)
        for truth in self.start.get("truths", []):
            await self.truth(truth)
        for call in self.start.get("calls", []):
            await self.call(call)

    async def event(self, given):
        stored = await self.repo.get("evt.events", EVENT) or {"event_id": EVENT, "entities": []}
        given = dict(given)
        assessment = {key: given.pop(key) for key in ("class", "dims", "horizon") if key in given}
        if at := given.pop("event_time", None):
            given["event_time"] = {"value": at, "precision": "EXACT"}
        if at := given.get("public_at"):
            public = {"value": at, "precision": given.pop("public_precision")}
            given.update(propagate_timestamp({"public_at": public}, "public_at").fields("public_at"))
        if given.get("known_to_us_at"):
            given["known_to_us_at_prec"] = "COLLECTION_ONLY"
        stored = {"event_time": {"value": None, "precision": None}, **stored, **given}
        if assessment:
            current = await self.repo.get("evt.ems_assessments", "EMS-1") or {"class_reasons": []}
            current.update(ems_id="EMS-1", event_id=EVENT, version=1, **collection_clock().fields("cutoff"))
            if "horizon" in assessment:
                current["impact_horizon"] = assessment.pop("horizon")
            await self.repo.put("evt.ems_assessments", "EMS-1", {**current, **assessment})
            stored["current_ems_id"] = "EMS-1"
        await self.repo.put("evt.events", EVENT, stored)

    async def map(self, given):
        if not given:
            return
        self.maps += 2
        for n, edge in enumerate(given["edges"]):
            row = {key: value for key, value in edge.items() if key != "current"}
            row.update(event_id=EVENT, map_version=self.maps - (not edge["current"]))
            await self.repo.put("evt.beneficiary_edges", f"{self.maps:02}:{n:02}", row)
        row = {key: value for key, value in given.items() if key != "edges"}
        row.update(event_id=EVENT, map_version=self.maps, **collection_clock().fields("cutoff"))
        await self.repo.put("evt.beneficiary_maps", f"{EVENT}:{self.maps}", row)

    async def reading(self, given):
        key, stamp = given["id"], collection_clock().fields("observed_at")
        await self.repo.put(
            "ingest.source_items",
            given["item"],
            {"item_id": given["item"], "source_id": given["source"], "text": "x", **stamp},
        )
        observation = {"obs_id": key, "event_id": EVENT, "item_id": given["item"], "link_type": given["link"]}
        await self.repo.put(
            "evt.event_observations", key, {**observation, "freshness": given["freshness"], **stamp}
        )
        for n, fact in enumerate(given["facts"], 1):
            claim = {"claim_id": f"{key}.{n}", "obs_id": key, "event_id": EVENT, "accepted": True, **fact}
            claim["evidence"] = [{"item_id": given["item"], "quote": fact["quote"]}]
            await self.repo.put("evt.claims", claim["claim_id"], claim)
        for found in given.get("contradictions", []):
            row = {"contradiction_id": "CTR-" + new_id("obs").partition("-")[2], "event_id": EVENT, "evidence": [], **found}
            await self.repo.put("ana.contradictions", row["contradiction_id"], row)

    async def truth(self, given):
        self.truths += 1
        key = f"MTA-{self.truths}"
        row = {**given["truth"], "mta_id": key, "event_id": EVENT, "token_id": given["token"]}
        row["cutoff"] = given["cutoff"]
        row.setdefault("cutoff_prec", "BUCKET(1m)")
        await self.repo.put("ana.market_truth", key, row)
        if decision := given.get("decision"):
            name = f"DEC-{self.truths}"
            links = {"dec_id": name, "market_truth_id": key, "event_id": EVENT, "token_id": given["token"]}
            await self.repo.put("ana.decisions", name, {**decision, **links, "cutoff": given["cutoff"]})
        return row

    async def call(self, given):
        row = {"event_id": EVENT, "status": "OPEN", "opened_at_prec": "COLLECTION_ONLY", **given}
        await self.repo.put("ana.calls", given["call_id"], row)

    async def queue(self, kind, payload, *args, **options):
        if kind == "ESCALATE_TOKENS":
            self.captures.append(payload["token_id"])
        if kind != "RUN_MARKET_TRUTH":
            return await self.enqueue(kind, payload, *args, **options)
        given = {"token": payload["token_id"], "cutoff": payload["cutoff"]}
        row = await self.truth({**given, "truth": self.fresh.get(payload["token_id"], {})})
        key = new_id("job")
        job = {"job_id": key, "type": kind, "idem_key": key, "status": "DONE", "result": row}
        await self.repo.put("ops.jobs", job["job_id"], job)
        return job

    async def ask(self, tool, arguments, **context):
        fields = {"session_id": SESSION, "event_id": EVENT, "call_processed_at": iso(), **context}
        try:
            bound = await self.boundary.arguments(tool, arguments)
            result = await self.tools.dispatch(tool, bound, fields)
        except ValueError as error:
            reason = {"type": "ValueError", "reason": str(error), "category": "VALIDATION"}
            answer = await self.boundary.result(tool, {"ok": False, "error": reason})
            return None, {"refused": canonical_json(clean_value(answer))}
        return result, await self.boundary.result(tool, result)

    async def decide(self, token, fresh=None):
        self.fresh, self.captures = {token: fresh} if fresh else {}, []
        result, shown = await self.ask("get_decision", {"token_id": token})
        if result is not None:
            shown = {"text": canonical_json(clean_value(shown))}
            newest = await self.tools.latest_record("ana.decisions", EVENT, token)
            if newest["dec_id"] != result["dec_id"]:
                raise EarlierDecisionIsNewest(result["dec_id"])
        rows = await self.repo.list("ana.watch_conditions")
        conditions = [{name: row.get(name) for name in CONDITION} for row in rows]
        return {**shown, "conditions": sorted(map(canonical_json, conditions)), "captured": self.captures}

    async def market(self, arguments, fresh):
        self.fresh, self.captures = fresh, []
        result, shown = await self.ask("get_market_truth", arguments)
        if result is None:
            return {**shown, "captured": self.captures}
        upload = Upload()
        shown = await SessionService.market_truth_files(upload, SESSION, result, shown)
        return {
            "text": canonical_json(clean_value(shown)),
            "captured": self.captures,
            "files": upload.files,
        }

    async def cards(self):
        return sorted(await self.repo.list("out.alerts"), key=lambda row: row["version"])

    async def publish(self, arguments, trigger=None, item=None):
        before = len(await self.cards())
        result, shown = await self.ask("publish_card", arguments, trigger_kind=trigger, trigger_item_id=item)
        if result is not None:
            shown = {"text": canonical_json(clean_value(shown))}
        cards = await self.cards()
        if len(cards) == before:
            return shown
        card = cards[-1]
        return {
            **shown,
            "card": {
                "version": card["version"],
                "kind": card["kind"],
                "text": card["card_text"],
                "rich": card["rich_message"],
                "shown": card["shown_tokens"],
                "immediate": card["delivery_immediate"],
                "terminal": card["terminal_correction"],
                "due": card["delivery_not_before"],
            },
        }

    async def deliver(self, status):
        cards = await self.cards()
        if not cards or cards[-1]["version"] in self.settled:
            return
        card = cards[-1]
        self.settled.add(card["version"])
        row = {"alert_id": card["alert_id"], "version": card["version"], "channel": ALERTS, "status": status}
        row.update(collection_clock().fields("at"), terminal=status == "FAILED")
        await self.repo.put("out.deliveries", new_id("delivery"), row)
        if status == "FAILED":
            return
        event = await self.repo.get("evt.events", EVENT)
        if card["milestone_resolution_id"]:
            event["milestone_resolved"] = False
        if card["expired_call_ids"]:
            event.update(call_expired=False, call_expired_ids=[])
        await self.repo.put("evt.events", EVENT, event)
        delivery = SimpleNamespace(repo=self.repo, _all=self.all)
        for decision in card["decisions"]:
            stored = await self.repo.get("ana.decisions", decision)
            if stored["action"] == "START" and stored.get("invalidation_price") is None:
                continue
            await DeliveryService._activate_calls(delivery, {**card, "decisions": [decision]})

    async def all(self, table, filters):
        return await self.repo.list(table, filters=filters)

    async def expire(self, token):
        event = await self.repo.get("evt.events", EVENT)
        for call in await self.repo.list("ana.calls", filters={"token_id": token, "status": "OPEN"}):
            pending = sorted({*event.get("call_expired_ids", []), call["call_id"]})
            event.update(call_expired=True, call_expired_ids=pending)
            call.update(status="CLOSED", closed_by="EXPIRED", **collection_clock().fields("closed_at"))
            await self.repo.put("ana.calls", call["call_id"], call)
        await self.repo.put("evt.events", EVENT, event)

    async def fire(self, token, role):
        wanted = {"token_id": token, "role": role, "status": "ARMED"}
        for row in await self.repo.list("ana.watch_conditions", filters=wanted):
            row.update(status="FIRED", **collection_clock().fields("fired_at"))
            await self.repo.put("ana.watch_conditions", row["cond_id"], row)

    async def confirm(self):
        await self.event({"milestone_resolved": True, "milestone_resolution_id": new_id("milestone")})

    async def wait(self, seconds):
        RECORDER.NOW += timedelta(seconds=seconds)

    async def sent(self):
        await self.deliver("SENT")

    async def failed(self):
        await self.deliver("FAILED")


async def play(start, steps):
    began, world = utcnow(), World(start)
    try:
        await world.build()
        return [await getattr(world, name)(*deepcopy(given)) for name, *given in steps]
    finally:
        RECORDER.NOW = began
