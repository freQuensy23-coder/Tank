import argparse
import asyncio
import base64
import gzip
import json
from datetime import timedelta
from pathlib import Path

import market_rows
import python_world

BOOKKEEPING = (
    "_version",
    "code_version",
    "config_version",
    "content_hash",
    "discovery_code_version",
    "discovery_config_version",
    "filter_score",
    "item_id",
    "observed_feeds",
    "raw_ref",
    "raw_sha256",
    "relevance",
    "route",
    "route_event_id",
    "routing_message",
    "routing_scores",
    "status",
)
ENTRY_AGE = timedelta(hours=2)
LIFECYCLES = {"OPEN": "MONITORING"}


class Site:
    def __init__(self, case):
        self.round = 1
        self.pages = {
            page["url"]: (page["round"], gzip.decompress(base64.b64decode(page["gzip"])))
            for page in case["pages"]
        }

    async def answer(self, request):
        import httpx

        number, body = self.pages.get(str(request.url), (0, None))
        if body is None or number > self.round:
            return httpx.Response(404, request=request)
        return httpx.Response(200, content=body, request=request)


def chance(name, state):
    from tank.util import sha256

    return int(sha256({"question": name, "state": state})[:8], 16) / 2**32


async def classify(http, *, api_key, state, questions, pinned):
    del http, api_key
    name = next(iter(questions))
    score = chance(name, state)
    return {"answers": {name: {"noul": score}}, "model": next(iter(pinned.resolved_models)), "usage": {}}


class Budgets:
    async def acquire(self, *args, **options):
        del args, options


def install(http):
    from tank import sources
    from tank.agents import pipeline

    async def exchange(repo, method, url, *, headers=None, body=None, source_id=None):
        del repo, source_id
        return await http.request(method, url, headers=headers, json=body)

    sources.capture_fetch = exchange
    sources.shared_request_budgets = Budgets()
    pipeline.classify = classify


class Intake:
    def __init__(self, case, repo, settings, clock):
        import httpx

        from tank.agents.pipeline import Pipeline
        from tank.sources import SourceService

        self.case, self.repo, self.clock = case, repo, clock
        self.site = Site(case)
        self.http = httpx.AsyncClient(transport=httpx.MockTransport(self.site.answer))
        install(self.http)
        self.sources = SourceService(repo, settings, http=self.http)
        self.pipeline = Pipeline(repo, settings, http=self.http)
        self.merged, self.waiting, self.openers = [], set(), set()
        self.sources.ingest = self.watched(self.sources.ingest)

    def watched(self, ingest):
        async def ingested(source, item):
            stored = await ingest(source, item)
            if stored["item_id"] != item["item_id"]:
                self.merged.append((source["source_id"], str(item["external_id"]), stored))
            return stored

        return ingested

    @staticmethod
    def oldest_first(queue):
        async def queued(current, key, source, feed, rows, *rest):
            await queue(current, key, source, feed, list(reversed(rows)), *rest)

        return queued

    async def seed(self):
        from tank.util import iso, new_id

        for number, given in enumerate(self.case["events"]):
            known = given.get("known_at") or iso(self.clock.now - ENTRY_AGE)
            key = new_id("event", timestamp=known)
            entities = given.get("entities") or [{"entity_id": given["entity_id"], "role": "ACTOR"}]
            event = {
                "event_id": key,
                "statement": given["statement"],
                "entities": entities,
                "tokens_mentioned": given["tokens_mentioned"] if "entities" in given else [given["token_id"]],
                "event_state": given["stage"],
                "lifecycle": LIFECYCLES.get(given.get("lifecycle"), given.get("lifecycle") or "MONITORING"),
                "theme_tags": [],
                "timing_confidence": "HIGH",
                "best_source_class": "PRIMARY",
                "certainty": "LOW",
                "freshness": "FRESH",
                "state_verified": False,
                "public_at": known,
                "public_at_prec": "EXACT",
                "public_at_basis": "Seen",
                "known_to_us_at": known,
                "known_to_us_at_prec": "COLLECTION_ONLY",
            }
            await self.repo.put("evt.events", key, event)
            opener = await self.opener(number, known)
            session = {
                "session_id": f"SES-{number}",
                "event_id": key,
                "opened_by_item": opener,
                "agent_version": "1",
                "last_event_seq": 0,
                "status": {"CLOSED": "ENDED"}.get(given.get("session"), given.get("session", "OPEN")),
                "opened_at": known,
                "opened_at_prec": "COLLECTION_ONLY",
                "last_item_at": known,
                "last_item_at_prec": "COLLECTION_ONLY",
            }
            await self.repo.put("ops.agent_sessions", session["session_id"], session)

    async def opener(self, number, known):
        from tank.util import new_id

        key = new_id("item", timestamp=known)
        source = next(iter(self.sources.sources.values()))
        row = {"item_id": key, "external_id": f"opener {number}", "title": "Opener " + key}
        row |= {"observed_at": known, "text": "", "raw_ref": "compare", "raw_sha256": "0" * 64}
        await self.sources.ingest(source, row)
        self.openers.add(key)
        return key

    async def read(self):
        poller = self.sources.poller
        poller.details = asyncio.Semaphore(1)
        poller.queue_rows = self.oldest_first(poller.queue_rows)
        for feed in self.case["feeds"]:
            source = self.sources.sources[feed["source_id"]]
            await poller.acquire(source, feed["index"])
            await poller.drain(source, feed["index"], force=True)
        self.site.round = 2
        for feed in self.case["feeds"]:
            await poller.drain(self.sources.sources[feed["source_id"]], feed["index"], force=True)

    async def place(self):
        from tank.util import new_id

        for given in self.case.get("items", ()):
            source = self.sources.sources[given["source_id"]]
            row = {name: value for name, value in given.items() if name != "source_id"}
            row |= {"item_id": new_id("item", timestamp=given["observed_at"]), "source": source["name"]}
            await self.sources.ingest(source, row | {"raw_ref": "compare", "raw_sha256": "0" * 64})

    async def decide(self):
        from tank.agents.pipeline import RoutingDeferred

        stored = await self.repo.list("ingest.source_items", limit=100000)
        for item in sorted(stored, key=lambda row: (row["source_id"], row["external_id"])):
            if item["item_id"] in self.openers:
                continue
            for kind, work in (
                ("FILTER_ITEM", self.pipeline.filter_item),
                ("ROUTE_ITEM", self.pipeline.route_item),
            ):
                if not await self.repo.list(
                    "ops.jobs", filters={"type": kind, "idem_key": item["item_id"]}, limit=1
                ):
                    continue
                try:
                    await work({"item_id": item["item_id"]})
                except RoutingDeferred:
                    self.waiting.add(item["item_id"])

    async def document(self):
        stored = await self.repo.list("ingest.source_items", limit=100000)
        items = [row for row in stored if row["item_id"] not in self.openers]
        statements = {
            row["event_id"]: row["statement"] for row in await self.repo.list("evt.events", limit=100000)
        }
        placed = {(row["source_id"], str(row["external_id"])) for row in self.case.get("items", ())}
        parsed = [self.view(row) for row in items if (row["source_id"], row["external_id"]) not in placed]
        routing = [self.decision(row, statements) for row in items]
        for source, external, original in self.merged:
            row = {"source_id": source, "external_id": external, "duplicate": True}
            routing.append(row | {"original": [original["source_id"], original["external_id"]]})
        return {"parsed": parsed, "routing": routing}

    @staticmethod
    def view(row):
        shown = {name: value for name, value in row.items() if name not in BOOKKEEPING}
        if shown["source"] == shown["source_name"]:
            del shown["source"]
        return shown

    def decision(self, row, statements):
        relevance, route = row["relevance"], row.get("route") or {}
        scores = row.get("routing_scores") or {}
        state = "WAITING" if row["item_id"] in self.waiting else row.get("status")
        return {
            "source_id": row["source_id"],
            "external_id": row["external_id"],
            "duplicate": False,
            "score": relevance.get("p_relevant"),
            "filter": relevance["decision"],
            "state": state,
            "route": route.get("decision"),
            "basis": route.get("basis"),
            "event": statements.get(route.get("event_id")),
            "scores": {statements[key]: value for key, value in scores.items()},
        }


async def played(case, clock, reference):
    from postgres_helpers import PostgresTemplate

    from tank.settings import Settings

    template = PostgresTemplate()
    try:
        with python_world.data_folder() as folder:
            settings = Settings(_env_file=None, data_dir=Path(folder), config_dir=reference / "config")
            async with template.repository(python_world.admin_url()) as repo:
                intake = Intake(case, repo, settings, clock)
                await intake.seed()
                await intake.read()
                await intake.place()
                await intake.decide()
                await intake.http.aclose()
                return await intake.document()
    finally:
        await template.close()


def main():
    parser = argparse.ArgumentParser(
        description="Read the recorded source bodies with the Python service code."
    )
    parser.add_argument("case", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--reference", type=Path, default=Path(__file__).resolve().parents[2])
    options = parser.parse_args()
    case, output, reference = (
        json.loads(options.case.read_text()),
        options.output.resolve(),
        options.reference.resolve(),
    )
    clock = python_world.freeze(reference)
    clock.now = market_rows.moment(case["at"])
    document = asyncio.run(played(case, clock, reference))
    output.write_text(json.dumps(document, ensure_ascii=False, separators=(",", ":")))
    print({name: len(rows) for name, rows in document.items()})


if __name__ == "__main__":
    main()
