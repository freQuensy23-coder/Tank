import asyncio
import base64
import functools
import importlib
import json
import os
import re
import secrets
import sys
import tempfile
import time
from copy import deepcopy
from datetime import UTC, datetime, timedelta
from pathlib import Path

import market_rows

NOWHERE = "The comparison has no network"
SESSION = "SES-compare"
SNAPSHOT = {
    "id": "analyst",
    "version": 1,
    "system": "",
    "skills": [],
    "tools": [],
    "model": {"id": "compare"},
}
UNKNOWN = "UNKNOWN-RESULT"
PRECISIONS = {"DAY": "BUCKET(1d)"}
FINISHED = ("DONE", "FAILED", "EXPIRED")
ALERTS, OPS = "-1001", "-1002"
TOKEN = "1:compare"
MINUTE, HOUR = timedelta(minutes=1), timedelta(hours=1)
TICK = 14
WHOLE_READ_S = 3600


class Clock:
    def __init__(self):
        self.now, self.count = datetime(2026, 1, 1, tzinfo=UTC), 0

    def entropy(self, bits):
        del bits
        self.count += 1
        return self.count


def freeze(reference):
    clock = Clock()
    sys.path[:0] = [str(reference / "src"), str(reference / "tests")]
    os.chdir(reference)
    time.time = lambda: clock.now.timestamp()
    secrets.randbits = clock.entropy
    importlib.import_module("tank.util").utcnow = lambda: clock.now
    return clock


def settings_of(case, folder):
    from tank.settings import Settings

    service = {"agent_id": "analyst", "environment_id": "sandbox", "prompt_version": "compare"}
    documents = {**case["config"], "registry": case["registry"], "openma": service}

    class CaseSettings(Settings):
        def load_config(self, name):
            key = name.removesuffix(".yaml")
            if key not in documents:
                raise FileNotFoundError(name)
            return deepcopy(documents[key])

    settings = CaseSettings(
        _env_file=None,
        data_dir=folder,
        config_dir=Path("config").resolve(),
        telegram_token=TOKEN,
        etherscan_api_key=None,
    )
    for name, value in (("telegram_alerts_chat", ALERTS), ("telegram_ops_chat", OPS)):
        object.__setattr__(settings, name, value)
    object.__setattr__(settings, "load_config", functools.cache(settings.load_config))
    return settings


class Transport:
    def __init__(self, pages=()):
        self.files, self.sent, self.accepted, self.session = {}, [], 0, SESSION
        self.pages = {page["url"]: page for page in pages}

    @staticmethod
    def remote(key):
        return {"id": key, "status": "idle", "agent": deepcopy(SNAPSHOT)}

    async def openma(self, method, path, **options):
        if path == "files":
            for name, content, _ in options["files"].values():
                self.files[name] = content.decode()
            return {"id": "file"}
        if method == "GET" and path.endswith("/resources"):
            return {"data": []}
        if path == "sessions":
            return self.remote(self.session) if method == "POST" else {"data": []}
        if method == "GET":
            return {"data": self.remote(path.split("/")[1])}
        self.accepted += 1
        return {"data": [{"id": f"accepted-{self.accepted}"}]}

    async def telegram(self, request):
        import httpx

        if request.url.host != "api.telegram.org":
            page = self.pages.get(str(request.url))
            if page is None:
                raise httpx.ConnectError(NOWHERE, request=request)
            body = base64.b64decode(page.get("body", ""))
            return httpx.Response(page.get("status", 200), headers=page.get("headers"), content=body)
        body = json.loads(request.content) if request.content.startswith(b"{") else None
        self.sent.append({"method": request.url.path.rpartition("/")[2], "body": body})
        return httpx.Response(200, json={"ok": True, "result": {"message_id": len(self.sent)}})


def recorded(engine, kept):
    from tank.util import canonical_json

    evaluate = engine.evaluate

    def evaluated(event, assessment, beneficiary, market_truth, *, open_call=None, conditions=None):
        given = {
            "event": event,
            "assessment": assessment,
            "beneficiary": beneficiary,
            "market_truth": market_truth,
            "open_call": open_call,
            "conditions": conditions,
        }
        text = canonical_json(given)
        answer = evaluate(
            event, assessment, beneficiary, market_truth, open_call=open_call, conditions=conditions
        )
        kept.append({"input": json.loads(text), "decision": json.loads(canonical_json(answer))})
        return answer

    engine.evaluate = evaluated
    return engine


def patient(module):
    for name in ("EVAL_CONDITIONS_BUDGET_S", "EVAL_CONDITION_BUDGET_S"):
        if not hasattr(module, name):
            raise AttributeError(name)
        setattr(module, name, WHOLE_READ_S)


class World:
    def __init__(self, case, clock, repo, folder):
        import httpx

        from tank.agents.sessions import SessionService
        from tank.analysis.decisions import DecisionEngine
        from tank.analysis.truth import MarketTruthService
        from tank.delivery import DeliveryService
        from tank.event_tools import EventToolService
        from tank.market.service import MarketService
        from tank.scheduler import Scheduler
        from tank.sources import SourceService

        self.case, self.clock, self.repo = case, clock, repo
        self.settings = settings_of(case, folder)
        self.transport = Transport(case.get("pages", ()))
        self.http = httpx.AsyncClient(transport=httpx.MockTransport(self.transport.telegram))
        market = MarketService(repo, self.settings, http=self.http)
        self.market = market
        self.truth = MarketTruthService(repo, self.settings, market)
        self.evaluations = []
        engine = recorded(DecisionEngine(self.settings), self.evaluations)
        self.tools = EventToolService(repo, self.settings, self.truth, engine, http=self.http)
        self.sessions = SessionService(repo, self.settings, self.tools.dispatch, http=self.http)
        self.sessions.request = self.transport.openma
        self.sessions.start_stream = lambda session: None
        self.delivery = DeliveryService(repo, self.settings, http=self.http)
        patient(importlib.import_module("tank.scheduler"))
        self.scheduler = Scheduler(repo, self.settings, market, self.truth)
        self.scheduler.launch = lambda name, operation: None
        self.sources = SourceService(repo, self.settings, http=self.http)
        self.supply = sorted(case["supply"], key=lambda entry: entry["known_at"])
        self.items = sorted(case["items"], key=lambda entry: entry["known_at"])
        self.refs, self.inputs, self.calls = {}, [], []
        self.session = SESSION

    def switch(self, name):
        self.session = self.transport.session = SESSION if name == "1" else f"{SESSION}-{name}"

    async def prepare(self):
        from tank.models import MARKET_COLUMNS

        for source in self.case["config"]["sources"]["sources"]:
            await self.repo.put("reg.sources", source["source_id"], source)
        for table, rows in market_rows.old_rows(self.case["market"], self.case["registry"]).items():
            unknown = {name for row in rows for name in row} - MARKET_COLUMNS[table].keys()
            unknown -= {"storage_key", "_version"}
            if unknown:
                raise ValueError(f"{table} has no columns {sorted(unknown)}")
            for start in range(0, len(rows), 20000):
                await self.repo.clickhouse.insert(table, rows[start : start + 20000])

    async def start(self):
        await self.market._record_started_tiers()

    async def escalate(self, payload):
        tokens = payload.get("tokens") or [payload["token_id"]]
        await self.market.escalate(payload["event_id"], tokens, anchor=payload.get("anchor"))
        for row in await self.repo.list("mkt.backfill_runs", filters={"status": "PENDING"}, limit=1000):
            ended = {"status": "COMPLETE", "reason": None, "finished_at": market_rows.shown(self.clock.now)}
            await self.repo.put("mkt.backfill_runs", row["backfill_id"], row | ended)

    async def reach(self, moment):
        if moment < self.clock.now:
            raise ValueError("The steps of a case go forward in time")
        self.clock.now = moment
        known = market_rows.moment
        while self.supply and known(self.supply[0]["known_at"]) <= moment:
            await self.add_supply(self.supply.pop(0))
        while self.items and known(self.items[0]["known_at"]) <= moment:
            await self.add_item(self.items.pop(0))

    async def add_supply(self, entry):
        row = market_rows.supply_row(entry)
        key = ":".join(str(row.get(name)) for name in ("token_id", "kind", "chain", "ts"))
        await self.repo.put_market_batch("mkt.supply_obs", [row], keys=[key])
        for name, unlock in market_rows.unlock_rows(entry):
            await self.repo.put("mkt.unlocks", name, unlock)

    async def add_item(self, entry):
        from tank.util import new_id

        key = new_id("ITM", timestamp=entry["known_at"])
        self.refs[entry["ref"]] = key
        published = {
            "published_at": entry["published_at"],
            "published_at_precision": PRECISIONS.get(
                entry["published_precision"], entry["published_precision"]
            ),
        }
        source = self.sources.sources[entry["source_id"]]
        row = {name: entry[name] for name in ("external_id", "feed", "url", "title", "observed_at")}
        row |= {name: value for name, value in entry["meta"].items() if value is not None}
        row |= {
            "item_id": key,
            "text": entry["body"],
            "raw_ref": "compare",
            "raw_sha256": "0" * 64,
            **published,
        }
        await self.sources.ingest(source, row)
        stored = await self.repo.get("ingest.source_items", key)
        for name in ("author_organization", "author_role", "original_author_role"):
            if stored.get(name):
                entry["meta"][name] = stored[name]

    async def finish_turn(self, key):
        from tank.ops_progress import session_progress

        session = await self.repo.get("ops.agent_sessions", key)
        if session:
            for entry in session["message_log"]:
                entry["turn_status"] = "DONE"
            session.update(active_message_id=None, runtime_status="IDLE")
            await self.repo.put("ops.agent_sessions", key, session)
            await self.finish_items(session)
            await session_progress(self.repo, self.settings, session)

    async def finish_items(self, session):
        given = {(entry.get("payload") or {}).get("item_id") for entry in session["message_log"]}
        for key in sorted(given - {None}) if session.get("event_id") else ():
            item = await self.repo.get("ingest.source_items", key)
            if item["extraction_status"] not in ("SKIPPED", "DONE"):
                await self.repo.put("ingest.source_items", key, item | {"extraction_status": "DONE"})

    async def message(self, payload):
        await self.finish_turn(self.session)
        await self.sessions.send_message(payload)
        entry = {"at": market_rows.shown(self.clock.now), "kind": payload["kind"]}
        self.inputs.append(entry | ({"item": payload["item_id"]} if payload.get("item_id") else {}))

    async def incoming(self, kind, item):
        payload = {"kind": kind, "item_id": item}
        session = await self.repo.get("ops.agent_sessions", self.session)
        if session and session.get("event_id"):
            payload["event_id"] = session["event_id"]
        return payload

    async def call(self, number, tool, arguments):
        from tank.util import iso

        session = await self.repo.get("ops.agent_sessions", self.session)
        key = f"call-{number}"
        worker = asyncio.create_task(self.work())
        try:
            await self.sessions.tool(
                session, {"id": key, "name": tool, "input": deepcopy(arguments), "processed_at": iso()}
            )
        finally:
            worker.cancel()
            ended = await asyncio.gather(worker, return_exceptions=True)
        if isinstance(ended[0], Exception):
            raise ended[0]
        stored = await self.repo.get("ops.tool_calls", f"{self.session}:{key}")
        shown = json.loads(stored["native_result_body"]["content"][0]["text"])
        return stored["status"], shown, stored["result"]

    async def work(self):
        while True:
            await self.settle(("ESCALATE_TOKENS", "RUN_MARKET_TRUTH"))
            await asyncio.sleep(0.02)

    async def settle(self, kinds):
        from tank.util import parse_time

        for job in await self.repo.list("ops.jobs", filters={"status": "QUEUED"}, limit=100000):
            if job["type"] not in kinds:
                continue
            if job.get("run_after") and parse_time(job["run_after"]) > self.clock.now:
                continue
            waits = [await self.repo.get("ops.jobs", key) for key in job["payload"].get("_depends_on", [])]
            if all(row["status"] == "DONE" for row in waits):
                await self.perform(job)

    async def perform(self, job):
        from tank.delivery import DeliveryDeferred

        kind, payload, result = job["type"], job["payload"], None
        if job.get("expires_at") and market_rows.moment(job["expires_at"]) <= self.clock.now:
            await self.repo.put("ops.jobs", job["job_id"], {**job, "status": "EXPIRED"})
            return
        try:
            if kind == "RUN_MARKET_TRUTH":
                result = await self.truth.assess(
                    payload["event_id"], payload["token_id"], self.boundary(payload)
                )
                await self.scheduler.refresh_truth_after_assessment(result)
            elif kind == "ESCALATE_TOKENS":
                await self.escalate(payload)
            elif kind == "DELIVER":
                await self.delivery.deliver(payload)
            elif kind == "AGENT_MESSAGE":
                await self.message(payload)
            elif kind == "EVAL_CONDITIONS":
                await self.scheduler.eval_conditions(payload)
            elif kind == "MILESTONE_CHECK":
                await self.scheduler.milestone_check(payload)
        except DeliveryDeferred as deferred:
            await self.repo.put("ops.jobs", job["job_id"], {**job, **deferred.not_before.fields("run_after")})
            return
        await self.repo.put("ops.jobs", job["job_id"], {**job, "result": result, "status": "DONE"})

    @staticmethod
    def boundary(payload):
        from tank.time_precision import propagate_timestamp

        return propagate_timestamp(payload, "cutoff")

    async def tick(self):
        await self.scheduler.tick(self.clock.now)
        for kinds in (("EVAL_CONDITIONS", "MILESTONE_CHECK"), ("AGENT_MESSAGE",), ("DELIVER",)):
            await self.settle(kinds)

    async def close(self):
        await self.scheduler.close()
        await self.http.aclose()


def accepted(name, most, results):
    claims = (results.get(name) or {}).get("accepted_claims") or []
    return [claim["claim_id"] for claim in claims[:most]] or [UNKNOWN]


def as_sent(value):
    if isinstance(value, dict):
        return {key: as_sent(item) for key, item in value.items()}
    if isinstance(value, list):
        return [as_sent(item) for item in value]
    return int(value) if isinstance(value, float) and value.is_integer() else value


def resolved(value, results, lenient=False):
    if isinstance(value, dict):
        if set(value) == {"$claims"}:
            return accepted(*value["$claims"], results)
        if set(value) == {"$from"}:
            name, *path = value["$from"]
            try:
                found = results[name]
                for part in path:
                    found = found[part]
            except (KeyError, IndexError, TypeError):
                if not lenient:
                    raise
                return UNKNOWN
            return found
        return {key: resolved(item, results, lenient) for key, item in value.items()}
    if isinstance(value, list):
        return [resolved(item, results, lenient) for item in value]
    return value


async def play(case, clock, repo, folder):
    world = World(case, clock, repo, folder)
    try:
        return world, await steps(world, case)
    finally:
        await world.close()


def ticks(first, last, quiet=None):
    minute = first.replace(second=TICK, microsecond=0) + MINUTE
    while minute <= last:
        yield minute
        minute += MINUTE if quiet is None or minute < quiet else HOUR


async def steps(world, case):
    known = market_rows.moment
    plan = [(known(step["at"]), 1, number, step) for number, step in enumerate(case["steps"])]
    first, last = plan[0][0], known(case["cutoff"])
    quiet = known(case["quiet_after"]) if case.get("quiet_after") else None
    plan += [(minute, 0, 0, {"tick": True}) for minute in ticks(first, last, quiet)]
    plan.sort(key=lambda entry: entry[:3])
    await world.prepare()
    world.clock.now = first
    await world.start()
    results, calls, done = {}, [], set()
    for moment, _, _, step in plan:
        await world.reach(moment)
        if "message" in step:
            item = world.refs[case["items"][step["item"]]["ref"]]
            await world.message(await world.incoming(step["message"], item))
            entry = {"n": len(calls) + 1, "at": market_rows.shown(moment), "status": "OK", "result": None}
            calls.append({**entry, "tool": "@item", "arguments": {"item_id": item}})
            continue
        entry = {"n": len(calls) + 1, "at": market_rows.shown(moment)}
        if step.get("again") and step["name"] in done:
            continue
        if "session" in step:
            world.switch(step["session"])
            arguments = {"name": step["session"]}
            calls.append(
                {**entry, "tool": "@session", "arguments": arguments, "result": None, "status": "OK"}
            )
            continue
        if "tick" in step:
            await world.tick()
            calls.append({**entry, "tool": "@tick", "arguments": {}, "result": None, "status": "OK"})
            continue
        try:
            arguments = as_sent(resolved(step["arguments"], results, case.get("lenient", False)))
        except (KeyError, IndexError, TypeError) as error:
            refusals = [call["result"] for call in calls if call["status"] in ("REFUSED", "ERROR")]
            raise ValueError(f"{step['name']}: an earlier result has no {error}; {refusals}") from error
        status, shown, stored = await world.call(entry["n"], step["tool"], arguments)
        results[step["name"]] = stored
        done |= {step["name"]} if status == "DONE" else set()
        entry |= {"tool": step["tool"], "arguments": arguments, "result": stored, "status": status}
        calls.append({**entry, "name": step["name"], "shown": shown})
    for row in await world.repo.list("ops.agent_sessions", limit=1000):
        await world.finish_turn(row["session_id"])
    return calls


def data_folder():
    return tempfile.TemporaryDirectory(prefix="compare-")


def admin_url():
    return re.sub(r"\s", "", os.environ["TANK_TEST_DATABASE_URL"])
